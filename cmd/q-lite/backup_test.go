package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBackupRoundTrip(t *testing.T) {
	s := testState(t)
	s.Geo = "b"
	s.Profile.Settings.Boot = true
	for i := range 160 {
		n := s.Profile.Node
		n.Port = 8000 + i
		s.Manual = append(s.Manual, n.Renamed(fmt.Sprintf("本地 %d", i)))
	}
	var pages []string
	var hash string
	for id := "0"; id != ""; {
		page, err := exportBackup(s, Request{ID: id})
		if err != nil || (hash != "" && hash != page["hash"]) {
			t.Fatal("export", err)
		}
		hash, id = page["hash"].(string), page["id"].(string)
		data := page["source"].(string)
		if len(data) > backupChunk || (id != "" && len(data) != backupChunk) {
			t.Fatal("bad page length")
		}
		pages = append(pages, data)
		if len(pages) == 1 {
			changed := s
			changed.Profile.Settings.Boot = false
			if _, err := exportBackup(changed, Request{ID: id}); err != errBackup {
				t.Fatal("mixed two snapshots")
			}
		}
	}
	if len(pages) < 3 {
		t.Fatal("missing pages")
	}
	var action string
	initAction = func(args ...string) error { action = args[0]; return nil }
	var id string
	for i, data := range pages {
		name := "more"
		if i+1 == len(pages) {
			name = "confirm"
		}
		req := Request{ID: id, Name: name, Source: data}
		reply, err := restoreBackup(req)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if name == "confirm" {
			if reply["restored"] != true || action != "enable" {
				t.Fatal("boot policy lost")
			}
			break
		}
		if action != "" || id == reply["id"] {
			t.Fatal("premature restore or reused ticket")
		}
		st, err := os.Stat(runtimeDir + "/restore.part")
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("partial upload exposed")
		}
		if id != "" {
			if _, err = restoreBackup(req); err != errBackup {
				t.Fatal("accepted stale ticket")
			}
		}
		id = reply["id"].(string)
	}
	if _, err := os.Stat(runtimeDir + "/restore.part"); !os.IsNotExist(err) {
		t.Fatal("partial upload left behind")
	}
	s.Geo = ""
	if got, err := read(); err != nil || !reflect.DeepEqual(got, s) {
		t.Fatal("round trip changed settings, subscription or manual nodes")
	}
}

func TestRestoreValidation(t *testing.T) {
	s := testState(t)
	raw, _ := json.Marshal(snapshot{Format: backupFormat, State: s})
	req := Request{Source: base64.StdEncoding.EncodeToString(raw)}
	if _, err := restoreBackup(req); err != errBackup {
		t.Fatal("no explicit confirmation")
	}
	req.Name = "confirm"
	if atomic(runtimeDir+"/status", []byte("starting")) != nil {
		t.Fatal("store")
	}
	if _, err := restoreBackup(req); err != errBackupRunning {
		t.Fatal("allowed restore during startup")
	}
	os.Remove(runtimeDir + "/status")
	for _, mutate := range []func(*State){
		func(v *State) { v.Profile.Settings.LANs = "lan;reboot" },
		func(v *State) { v.Profile.Settings.FailoverGroup = "missing" },
		func(v *State) { v.Profile.Settings.Selected = "bad" },
		func(v *State) { v.Groups[0].URL = "http://example.org/path" },
		func(v *State) { v.Groups[0].Nodes[0].Options = "{}" },
		func(v *State) { v.Groups = append(v.Groups, v.Groups[0]) },
		func(v *State) { v.Geo = "a" },
	} {
		var v snapshot
		if json.Unmarshal(raw, &v) != nil {
			t.Fatal("fixture")
		}
		mutate(&v.State)
		data, _ := json.Marshal(v)
		if _, err := installBackup(data); err != errBackup {
			t.Fatal("accepted invalid state")
		}
	}
	for _, data := range []string{"{}", string(raw) + "{}", `{"other":true,` + string(raw[1:]), `{"state":{"Manual":[` + strings.Repeat("null,", 1024) + "null]}}"} {
		if _, err := installBackup([]byte(data)); err != errBackup {
			t.Fatal("accepted invalid backup")
		}
	}
	if _, err := installBackup(make([]byte, backupLimit+1)); err != errBackupSize {
		t.Fatal("accepted oversized backup")
	}
	changed := s
	changed.Profile.Settings.Boot = true
	data, _ := json.Marshal(snapshot{Format: backupFormat, State: changed})
	initAction = func(cmd ...string) error { return errors.New("boot") }
	if _, err := installBackup(data); err != errDisk {
		t.Fatal("did not report enable failure", err)
	}
	if got, err := read(); err != nil || !reflect.DeepEqual(got, s) {
		t.Fatal("failed restore changed saved state")
	}
}

func TestRestoreExpiry(t *testing.T) {
	testState(t)
	if _, err := restoreBackup(Request{Name: "more", Source: "QUJD"}); err != nil {
		t.Fatal(err)
	}
	path := runtimeDir + "/restore.part"
	before := time.Now().Add(-11 * time.Minute)
	if err := os.Chtimes(path, before, before); err != nil {
		t.Fatal(err)
	}
	cleanupRestore()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left expired backup on router")
	}
}
