package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"qlite/internal/engine"
)

func testState(t *testing.T) State {
	t.Helper()
	oldHome, oldRun, oldBundle, oldInit := home, runtimeDir, bundle, initAction
	home = t.TempDir()
	runtimeDir = t.TempDir()
	bundle = t.TempDir()
	initAction = func(...string) error { return nil }
	t.Cleanup(func() { home, runtimeDir, bundle, initAction = oldHome, oldRun, oldBundle, oldInit })
	n, ok := engine.ManualNode(engine.Node{Host: "node.example.org", Port: 443, Name: "Fixture", UUID: "00000000-0000-4000-8000-000000000002", Key: base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)), SNI: "sni.example.org", ShortID: "aabb"})
	if !ok {
		t.Fatal("fixture")
	}
	o := engine.Defaults()
	o.Selected = n.ID
	o.UDP = false
	o.QUIC = true
	s := State{Profile: engine.Profile{Settings: o, Node: n}}
	s.migrate("https://example.org/private-token", []engine.Node{n}, 0)
	if save(s) != nil {
		t.Fatal("store")
	}
	return s
}

func TestManualAndSubscription(t *testing.T) {
	s := testState(t)
	old := s.Groups[0].Nodes[0]
	manual := old
	manual.Port = 8443
	manual.Name = "local"
	m, e := change(Request{Action: "saveNode", Node: manual, ID: old.ID})
	if e != nil {
		t.Fatal(e)
	}
	key := m["focus"].(string)
	if key == old.ID {
		t.Fatal("wrong ID")
	}
	s, _ = read()
	if len(s.Manual) != 1 || s.Manual[0].Port != 8443 || s.Groups[0].Nodes[0] != old || s.Profile.Node != old {
		t.Fatal("edited subscription in place")
	}
	if _, e = change(Request{Action: "saveNode", Node: manual}); !errors.Is(e, errDuplicate) {
		t.Fatal("duplicates")
	}
	manual.SNI = "bad host"
	if _, e = change(Request{Action: "saveNode", Node: manual, ID: key}); !errors.Is(e, errNode) {
		t.Fatal("invalid fields")
	}
	v, e := change(Request{Action: "detail", ID: key})
	if e != nil || !v["manual"].(bool) || v["node"].(engine.Node).UUID != old.UUID {
		t.Fatal("admin detail")
	}
	if _, e = change(Request{Action: "deleteNode", ID: key}); e != nil {
		t.Fatal(e)
	}
	s, _ = read()
	if len(s.Manual) != 0 || s.Groups[0].URL == "" {
		t.Fatal("preserve subscription")
	}
	uri := "vless://" + old.UUID + "@node.example.org:9443?security=reality&flow=xtls-rprx-vision&sni=" + old.SNI + "&pbk=" + old.Key
	if _, e = s.importSource(Request{Source: uri}); e != nil || len(s.Manual) != 1 || len(s.Groups[0].Nodes) != 1 || s.Groups[0].URL == "" {
		t.Fatal("pasting replaced subscription")
	}
	legacy, _ := json.Marshal(M{"Nodes": []engine.Node{old}})
	if atomic(home+"/state.json", legacy) != nil {
		t.Fatal("write legacy")
	}
	s, _ = read()
	if len(s.Manual) != 1 || s.Manual[0] != old || len(s.Groups) != 0 {
		t.Fatal("legacy import")
	}
}

func TestSeparatePowerAndAutostart(t *testing.T) {
	s := testState(t)
	var calls []string
	initAction = func(a ...string) error { calls = append(calls, a[0]); return nil }
	call := func(action, want string) {
		t.Helper()
		calls = nil
		if _, e := change(Request{Action: action, Options: s.Profile.Settings}); e != nil {
			t.Fatal(e)
		}
		if got := strings.Join(calls, ","); got != want {
			t.Fatalf("%s: %s want %s", action, got, want)
		}
	}
	s.Profile.Settings.Boot = true
	call("apply", "enable")
	call("start", "enable,start")
	if atomic(runtimeDir+"/status", []byte("running")) != nil {
		t.Fatal("status")
	}
	s.Profile.Settings.Delay = 30
	call("apply", "enable")
	s.Profile.Settings.QUIC = false
	call("apply", "enable,restart")
	call("stop", "stop")
	saved, _ := read()
	if !saved.Profile.Settings.Boot {
		t.Fatal("stop changed boot preference")
	}
	initAction = func(a ...string) error {
		if a[0] == "restart" {
			return errors.New("service")
		}
		return nil
	}
	s.Profile.Settings.QUIC = true
	if _, e := change(Request{Action: "apply", Options: s.Profile.Settings}); e == nil {
		t.Fatal("failed restart")
	}
	saved, _ = read()
	if saved.Profile.Settings.QUIC {
		t.Fatal("failed restart changed saved config")
	}
}

func TestReportAndGeo(t *testing.T) {
	s := testState(t)
	for i := 0; i < 22; i++ {
		record("check", errors.New(s.Groups[0].URL))
	}
	record(s.Groups[0].URL, nil)
	_ = atomic(runtimeDir+"/service-events", []byte("2026-12-10T01:02:03Z running ok\n"+s.Groups[0].URL+"\n"))
	log := report(s)
	if strings.Count(log, "check failed") != 20 || !strings.Contains(log, "running ok") {
		t.Fatal("event limit")
	}
	b, _ := json.Marshal(summary(s))
	n := s.Groups[0].Nodes[0]
	for _, private := range []string{s.Groups[0].URL, n.Host, n.UUID, n.Key, n.SNI} {
		if strings.Contains(string(b), private) || strings.Contains(log, private) {
			t.Fatal("private field")
		}
	}
	if e := storeGeo(&s, map[string][]byte{"geoip.dat": []byte("a"), "geosite.dat": []byte("b")}); e != nil {
		t.Fatal(e)
	}
	v := geoInfo(s)
	if v.GeoIP != "ca978112ca1b" || v.Geosite != "3e23e8160039" || v.Updated == 0 {
		t.Fatal("metadata")
	}
	if os.Remove(home+"/geo-a/geo.json") != nil || geoInfo(s).GeoIP != v.GeoIP {
		t.Fatal("legacy metadata")
	}
}

func TestBypassFile(t *testing.T) {
	s := testState(t)
	path := runtimeDir + "/cn.nft"
	bundle = "../../rules"
	for _, mode := range []string{"split", "global", "split", "custom"} {
		s.Profile.Settings.Mode = mode
		if err := save(s); err != nil {
			t.Fatal(err)
		}
		if err := render("192.168.37.1", false); err != nil {
			t.Fatal(err)
		}
		if set := text(path); strings.HasPrefix(set, "add set ip q_lite cn ") != (mode == "split") {
			t.Fatal("mainland set", mode, len(set))
		}
	}
	// Damaged rules must not stop the service. Xray reports those itself.
	bundle = t.TempDir()
	if err := atomic(bundle+"/geoip.dat", []byte("not a rule file")); err != nil {
		t.Fatal(err)
	}
	s.Profile.Settings.Mode = "split"
	if save(s) != nil || render("192.168.37.1", false) != nil || text(path) != "" {
		t.Fatal("broken geoip.dat")
	}
}

func TestStopWithBrokenState(t *testing.T) {
	testState(t)
	if err := atomic(home+"/state.json", []byte("{")); err != nil {
		t.Fatal(err)
	}
	if err := atomic(runtimeDir+"/status", []byte("running")); err != nil {
		t.Fatal(err)
	}
	var calls []string
	initAction = func(a ...string) error {
		calls = append(calls, a[0])
		return atomic(runtimeDir+"/status", []byte("off"))
	}
	for _, action := range []string{"state", "stop"} {
		m, e := change(Request{Action: action})
		if e != nil || m["stateError"] != true {
			t.Fatal("missing broken-state warning", action, e)
		}
		if action == "state" && m["status"] != "running" {
			t.Fatal("could not stop via UI")
		}
	}
	if strings.Join(calls, ",") != "stop" || text(home+"/state.json") != "{" {
		t.Fatal("must stop without overwriting the damaged configuration")
	}
	if _, err := change(Request{Action: "start"}); err == nil {
		t.Fatal("should not start")
	}
}

func TestGeoSlotReuseAndReset(t *testing.T) {
	for _, reset := range []bool{false, true} {
		s := testState(t)
		write := func(body string) {
			t.Helper()
			if err := storeGeo(&s, map[string][]byte{"geoip.dat": []byte("ip"), "geosite.dat": []byte(body)}); err != nil {
				t.Fatal(err)
			}
		}
		write("first")
		if err := render("192.168.37.1", false); err != nil {
			t.Fatal(err)
		}
		if err := atomic(runtimeDir+"/status", []byte("running")); err != nil {
			t.Fatal(err)
		}
		if summary(s)["geoPending"] != false {
			t.Fatal("freshly loaded rules marked stale")
		}
		initial := s.Geo
		if reset {
			s.Geo = ""
		} else {
			write("second")
		}
		write("third")
		if s.Geo != initial || summary(s)["geoPending"] != true {
			t.Fatal("missed updated content in reused slot")
		}
		var calls []string
		initAction = func(a ...string) error { calls = append(calls, a[0]); return nil }
		m, err := change(Request{Action: "apply", Options: s.Profile.Settings})
		if err != nil || m["restarting"] != true || strings.Join(calls, ",") != "disable,restart" {
			t.Fatal(calls, err)
		}
	}
}

func TestAppliedNodeSurvivesDraftDeletion(t *testing.T) {
	s := testState(t)
	manual, _ := engine.ManualNode(s.Groups[0].Nodes[0])
	s.Manual, s.Groups = []engine.Node{manual}, nil
	s.Profile.Node, s.Profile.Settings.Selected = manual, manual.ID
	s.Profile.Settings.Boot = true
	if err := save(s); err != nil {
		t.Fatal(err)
	}
	original := s.Profile.Node
	edit := original
	edit.Port++
	m, err := change(Request{Action: "saveNode", ID: original.ID, Node: edit})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = change(Request{Action: "deleteNode", ID: m["focus"].(string)}); err != nil {
		t.Fatal(err)
	}
	now, err := read()
	if err != nil || len(now.Manual) != 1 || now.Manual[0] != original || !now.Profile.Settings.Boot {
		t.Fatal("orphaned applied node")
	}
	if now.deleteNode(original.ID) == nil {
		t.Fatal("deleted node used at boot")
	}
	now.Profile.Settings.Boot = false
	if now.deleteNode(original.ID) != nil || now.Profile.Node.ID != "" || now.Profile.Settings.Selected != "" {
		t.Fatal("failed to clear stopped node")
	}
}

func TestSubscriptionRefreshAppliedNode(t *testing.T) {
	s := testState(t)
	original := s.Profile.Node
	s.Groups[0].Nodes[0].Name = "new label"
	if err := save(s); err != nil {
		t.Fatal(err)
	}
	if err := atomic(runtimeDir+"/status", []byte("running")); err != nil {
		t.Fatal(err)
	}
	o := s.Profile.Settings
	o.Delay++
	m, err := change(Request{Action: "apply", Options: o})
	if err != nil || m["restarting"] != false {
		t.Fatal("label alone caused restart", err)
	}
	s.Groups[0].Nodes = nil
	nodes := summary(s)["nodes"].([]M)
	snapshot, _ := s.node(original.ID)
	if len(nodes) != 1 || nodes[0]["snapshot"] != true || snapshot != original {
		t.Fatal("hidden applied node")
	}
}
