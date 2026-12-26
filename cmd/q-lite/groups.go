package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"qlite/internal/engine"
)

type Subscription struct {
	ID, Name, URL string
	Updated       int64
	Nodes         []engine.Node
}

const maxGroups = 16
const maxNodes = 512

var (
	errGroup          = errors.New("invalidGroup")
	errName           = errors.New("invalidName")
	errExists         = errors.New("groupExists")
	errLimit          = errors.New("groupLimit")
	fetchSubscription = engine.Route.Get
)

// A node's engine ID identifies its connection parameters. Scope the saved
// ID to its subscription so an identical server can belong to two providers.
func (g *Subscription) scope() {
	for i := range g.Nodes {
		g.Nodes[i].ID = g.ID + ":" + g.Nodes[i].ID
	}
}

func (s *State) migrate(uri string, nodes []engine.Node, updated int64) {
	if uri == "" {
		for _, n := range nodes {
			if !s.hasManual(n.ID) {
				s.Manual = append(s.Manual, n)
			}
		}
		return
	}
	g := Subscription{ID: "legacy", Name: s.defaultName(uri), URL: uri, Nodes: nodes, Updated: updated}
	if id := s.Profile.Node.ID; id != "" && !s.hasManual(id) {
		s.Profile.Node.ID = g.ID + ":" + id
		s.Profile.Settings.Selected = s.Profile.Node.ID
	}
	g.scope()
	s.Groups = []Subscription{g}
}

func (s State) hasManual(id string) bool {
	for _, n := range s.Manual {
		if n.ID == id {
			return true
		}
	}
	return false
}

func (s State) group(id string) *Subscription {
	for i := range s.Groups {
		if s.Groups[i].ID == id {
			return &s.Groups[i]
		}
	}
	return nil
}

func (s State) nameTaken(name, except string) bool {
	for _, r := range []string{"Manual", "手动", "手動", "Applied copy", "已应用副本", "已套用副本"} {
		if strings.EqualFold(name, r) {
			return true
		}
	}
	for _, g := range s.Groups {
		if g.ID != except && strings.EqualFold(g.Name, name) {
			return true
		}
	}
	return false
}

func (s State) defaultName(uri string) string {
	base := "Subscription"
	if u, err := url.Parse(uri); err == nil && u.Hostname() != "" {
		base = strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		// Leave room for a two-digit suffix such as " (16)".
		if r := []rune(base); len(r) > 59 {
			base = string(r[:58]) + "…"
		}
	}
	name := base
	for i := 2; s.nameTaken(name, ""); i++ {
		name = base + " (" + strconv.Itoa(i) + ")"
	}
	return name
}

func (s State) checkName(name, except string) error {
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.Contains(name, "://") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return errName
	}
	if s.nameTaken(name, except) {
		return errExists
	}
	return nil
}

func (s State) total() int {
	count := len(s.Manual)
	for _, g := range s.Groups {
		count += len(g.Nodes)
	}
	return count
}

func (s *State) manageGroup(req Request) (M, error) {
	g := s.group(req.Group)
	if g == nil {
		return nil, errGroup
	}
	switch req.Action {
	case "subscription":
		return M{"source": g.URL}, nil
	case "renameGroup":
		name := strings.TrimSpace(req.Name)
		if err := s.checkName(name, g.ID); err != nil {
			return nil, err
		}
		g.Name = name
	case "deleteGroup":
		if s.Profile.Settings.FailoverGroup == g.ID {
			return nil, errors.New("fallbackInUse")
		}
		if active() && strings.HasPrefix(s.inUse().Node.ID, g.ID+":") {
			return nil, errors.New("inUse")
		}
		if strings.HasPrefix(s.Profile.Node.ID, g.ID+":") {
			if active() || s.Profile.Settings.Boot {
				return nil, errors.New("inUse")
			}
			s.Profile.Node = engine.Node{}
			s.Profile.Settings.Selected = ""
		}
		for i, group := range s.Groups {
			if group.ID == g.ID {
				s.Groups = append(s.Groups[:i], s.Groups[i+1:]...)
				break
			}
		}
	default:
		return nil, errGroup
	}
	if err := save(*s); err != nil {
		return nil, err
	}
	return summary(*s), nil
}

func (s *State) importSource(req Request) (M, error) {
	source := strings.TrimSpace(req.Source)
	var group Subscription
	var existing *Subscription
	if req.Group != "" && req.Group != "manual" {
		existing = s.group(req.Group)
		if existing == nil {
			return nil, errGroup
		}
		group = *existing
		if source == "" {
			source = group.URL
		}
	}
	if source == "" {
		return nil, engine.ErrURL
	}
	if !strings.HasPrefix(source, "https://") {
		if existing != nil || strings.HasPrefix(source, "http://") {
			return nil, engine.ErrURL
		}
		nodes, skipped, err := engine.ParseNodes([]byte(source), false, maxNodes)
		if err != nil {
			return nil, err
		}
		before := len(s.Manual)
		count, err := s.addNodes(nodes)
		if err != nil {
			return nil, err
		}
		if err = save(*s); err != nil {
			return nil, err
		}
		m := summary(*s)
		if twice := len(nodes) - count; twice > 0 {
			skipped[engine.Duplicate] += twice
		}
		m["focus"], m["group"], m["added"], m["skipped"] = s.Manual[before].ID, "manual", count, skipped
		return m, nil
	}
	if req.Group == "manual" || strings.ContainsAny(source, "\r\n") {
		return nil, engine.ErrURL
	}
	for _, g := range s.Groups {
		if source == g.URL && g.ID != group.ID {
			return nil, errExists
		}
	}
	if existing == nil {
		if len(s.Groups) >= maxGroups {
			return nil, errLimit
		}
		var id [8]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, errDisk
		}
		group.ID = hex.EncodeToString(id[:])
		group.Name = s.defaultName(source)
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		if err := s.checkName(name, group.ID); err != nil {
			return nil, err
		}
		group.Name = name
	}
	group.URL = source
	if existing != nil {
		*existing = group
	} else {
		s.Groups = append(s.Groups, group)
	}
	data, err := fetchSubscription(s.route(pageLimit), source, engine.MaxBytes)
	if err != nil {
		return nil, err
	}
	moved, added, skipped, err := s.storeGroup(group.ID, data)
	if err != nil {
		return nil, err
	}
	// While a standby node is in use there is nothing to start again.
	restarting := moved && active() && !s.onStandby()
	if restarting {
		if err := reload(); err != nil {
			return nil, err
		}
	}
	m := summary(*s)
	m["group"], m["added"], m["skipped"], m["moved"], m["restarting"] = group.ID, added, skipped, moved, restarting
	return m, nil
}

// storeGroup saves what a subscription returned. On failure the caller must drop s,
// which may then differ from what is saved. Moved is true if the chosen node changed.
func (s *State) storeGroup(id string, data []byte) (moved bool, added int, skipped engine.Skipped, err error) {
	g := s.group(id)
	if g == nil {
		return false, 0, nil, errGroup
	}
	room := maxNodes - (s.total() - len(g.Nodes))
	nodes, skipped, err := engine.ParseNodes(data, true, room)
	if err != nil {
		return false, 0, nil, err
	}
	if len(nodes) > room {
		return false, 0, nil, errLimit
	}
	g.Nodes, g.Updated = nodes, time.Now().Unix()
	g.scope()
	moved = s.follow(*g)
	err = save(*s)
	if err == nil && moved && s.onStandby() {
		// What the old server did wrong does not count against the new one.
		err = Standby{Node: readStandby().Node, Count: 1}.save()
	}
	return moved, len(nodes), skipped, err
}
