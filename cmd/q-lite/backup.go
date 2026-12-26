package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"qlite/internal/engine"
)

// Each RPC must also fit the GL UI's 32,000-byte action limit.
const (
	backupLimit  = 4 << 20
	backupChunk  = 18432
	backupFormat = "qlite/1"
)

var (
	errBackup        = errors.New("backupInvalid")
	errBackupSize    = errors.New("backupSize")
	errBackupRunning = errors.New("backupRunning")
)

type snapshot struct {
	Format string `json:"format"`
	State  State  `json:"state"`
}

// Export a stable snapshot without leaving a second copy on disk. Each page
// names its complete snapshot so an intervening edit aborts the transfer.
func exportBackup(s State, req Request) (M, error) {
	s.Geo = "" // slots and downloaded databases belong to the source router
	raw, err := json.Marshal(snapshot{Format: backupFormat, State: s})
	if err != nil || len(raw) > backupLimit {
		return nil, errBackupSize
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])
	offset := 0
	if req.ID != "" && req.ID != "0" {
		var valid bool
		offset, valid = backupOffset(req.ID, hash)
		if !valid || offset >= len(raw) {
			return nil, errBackup
		}
	}
	end := min(offset+backupChunk/4*3, len(raw))
	next := ""
	if end < len(raw) {
		next = hash + ":" + strconv.Itoa(end)
	}
	return M{"source": base64.StdEncoding.EncodeToString(raw[offset:end]), "id": next, "hash": hash}, nil
}

func backupOffset(token, hash string) (int, bool) {
	h, from, ok := strings.Cut(token, ":")
	offset, err := strconv.Atoi(from)
	return offset, ok && h == hash && err == nil && offset > 0 && offset%(backupChunk/4*3) == 0
}

// Only one partial upload exists. A second transfer invalidates the earlier
// token. Chunks are deposited in root-only tmpfs, never in flash or event logs.
func cleanupRestore() {
	path := runtimeDir + "/restore.part"
	if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) > 10*time.Minute {
		_ = os.Remove(path)
	}
}

func restoreBackup(req Request) (M, error) {
	if active() || switchPending() {
		return nil, errBackupRunning
	}
	if req.Name != "more" && req.Name != "confirm" || len(req.Source) == 0 || len(req.Source) > backupChunk ||
		strings.ContainsAny(req.Source, "\r\n") || (req.Name == "more" && strings.Contains(req.Source, "=")) {
		return nil, errBackup
	}
	b, err := base64.StdEncoding.Strict().DecodeString(req.Source)
	if err != nil {
		return nil, errBackup
	}
	path := runtimeDir + "/restore.part"
	// The first 16 bytes of a partial upload are an opaque, single-use ticket.
	// The control lock serializes reads and writes even across separate RPCs.
	var ticket [16]byte
	if req.ID == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return nil, errDisk
		}
	}
	if req.ID != "" || req.Name == "more" {
		flags := os.O_RDWR
		if req.ID == "" {
			flags |= os.O_CREATE | os.O_EXCL
		}
		f, e := os.OpenFile(path, flags, 0600)
		if e != nil {
			if os.IsNotExist(e) {
				return nil, errBackup
			}
			return nil, errDisk
		}
		defer f.Close()
		if req.ID != "" {
			if _, err = io.ReadFull(f, ticket[:]); err != nil || req.ID != hex.EncodeToString(ticket[:]) {
				return nil, errBackup
			}
		}
		keep := false
		defer func() {
			if !keep {
				_ = os.Remove(path)
			}
		}()
		size, e := f.Seek(0, io.SeekEnd)
		if e != nil {
			return nil, errDisk
		}
		if max(size-int64(len(ticket)), 0)+int64(len(b)) > backupLimit {
			return nil, errBackupSize
		}
		if req.Name == "more" {
			if _, err = rand.Read(ticket[:]); err != nil {
				return nil, errDisk
			}
			if _, err = f.WriteAt(ticket[:], 0); err != nil {
				return nil, errDisk
			}
			if _, err = f.WriteAt(b, max(size, int64(len(ticket)))); err != nil {
				return nil, errDisk
			}
			keep = true
			return M{"id": hex.EncodeToString(ticket[:])}, nil
		}
		before := int(size) - len(ticket)
		raw := make([]byte, before+len(b))
		if _, e = f.ReadAt(raw[:before], int64(len(ticket))); e != nil {
			return nil, errDisk
		}
		copy(raw[before:], b)
		b = raw
	}
	return installBackup(b)
}

// Bound the number of typed entries before json.Unmarshal allocates slices of
// Nodes for them. A compact malformed array can otherwise exhaust a small router.
func compactBackup(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	var stack [8]json.Delim
	depth, objects := 0, 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			return depth == 0
		}
		if err != nil {
			return false
		}
		// The schema has just two kinds of arrays: groups and nodes.
		// Every entry must be an object. This also rejects null entries.
		delim, _ := t.(json.Delim)
		if depth != 0 && stack[depth-1] == '[' && delim != '{' && delim != ']' {
			return false
		}
		switch delim {
		case '{', '[':
			if depth >= len(stack) {
				return false
			}
			if delim == '{' {
				objects++
				if objects > maxGroups+maxNodes+16 {
					return false
				}
			}
			stack[depth] = delim
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				_, err := d.Token()
				return err == io.EOF
			}
		}
	}
}

func installBackup(raw []byte) (M, error) {
	if len(raw) > backupLimit {
		return nil, errBackupSize
	}
	var data snapshot
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || !compactBackup(raw) || d.Decode(&data) != nil ||
		data.Format != backupFormat || !validSnapshot(data.State) {
		return nil, errBackup
	}
	old, err := read()
	if err != nil {
		return nil, errDisk
	}
	if active() || switchPending() {
		return nil, errBackupRunning
	}
	if err = save(data.State); err != nil {
		return nil, errDisk
	}
	if err = boot(data.State.Profile.Settings.Boot); err != nil {
		_ = save(old)
		_ = boot(old.Profile.Settings.Boot)
		return nil, errDisk
	}
	return M{"restored": true}, nil
}

func validSnapshot(s State) bool {
	o, node := s.Profile.Settings, s.Profile.Node
	if s.Geo != "" || !o.Valid() || s.badEntry(o) != "" || len(s.Groups) > maxGroups || len(s.Manual) > 256 || s.total() > maxNodes {
		return false
	}
	if !engine.Full && (o.Failover || o.NodesEvery != 0 || o.GeoEvery != 0 || o.GeositeURL != "" || o.GeoIPURL != "") {
		return false
	}
	if o.FailoverGroup != "" && o.FailoverGroup != "manual" && s.group(o.FailoverGroup) == nil {
		return false
	}
	groups, urls, nodes := map[string]bool{}, map[string]bool{}, map[string]bool{}
	check := func(n engine.Node, group string) bool {
		if nodes[n.ID] || !engine.ValidBackupNode(n, group) {
			return false
		}
		nodes[n.ID] = true
		return true
	}
	for _, g := range s.Groups {
		if _, e := hex.DecodeString(g.ID); (g.ID != "legacy" && (len(g.ID) != 16 || e != nil)) ||
			groups[g.ID] || urls[g.URL] || !engine.ValidSubscriptionURL(g.URL) ||
			s.checkName(g.Name, g.ID) != nil || len(g.Nodes) > 256 || g.Updated < 0 {
			return false
		}
		groups[g.ID], urls[g.URL] = true, true
		for _, n := range g.Nodes {
			if !check(n, g.ID) {
				return false
			}
		}
	}
	for _, n := range s.Manual {
		if !check(n, "") {
			return false
		}
	}
	if node.ID != o.Selected {
		return false
	}
	if node.ID == "" {
		return !o.Boot && node == (engine.Node{})
	}
	if found, _ := s.node(node.ID); nodes[node.ID] {
		found.Name = node.Name // a subscription may have renamed its saved node
		if found != node {
			return false
		}
	}
	group, _, named := strings.Cut(node.ID, ":")
	if !named {
		group = ""
	} else if !groups[group] {
		return false
	}
	return engine.ValidBackupNode(node, group)
}
