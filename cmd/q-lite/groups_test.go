package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"qlite/internal/engine"
	"strings"
	"testing"
	"time"
)

func groupFixture(t *testing.T) (State, engine.Node, string) {
	s := testState(t)
	node, ok := engine.ManualNode(s.Profile.Node)
	if !ok {
		t.Fatal("legacy node")
	}
	link := fmt.Sprintf("vless://%s@%s:%d?security=reality&flow=xtls-rprx-vision&sni=%s&pbk=%s&sid=%s#Fixture", node.UUID, node.Host, node.Port, node.SNI, node.Key, node.ShortID)
	prev := fetchSubscription
	t.Cleanup(func() { fetchSubscription = prev })
	fetchSubscription = func(_ engine.Route, uri string, limit int64) ([]byte, error) {
		if strings.HasSuffix(uri, "/bad") {
			return nil, engine.ErrFetch
		}
		if strings.HasSuffix(uri, "/empty") {
			return []byte(""), nil
		}
		if strings.HasSuffix(uri, "/changed") {
			return []byte(strings.Replace(link, ":443?", ":8443?", 1)), nil
		}
		return []byte(link), nil
	}
	return s, node, link
}

func TestLegacyGroupMigration(t *testing.T) {
	s, n, _ := groupFixture(t)
	s.Profile.Node = n
	s.Profile.Settings.Selected = n.ID
	s.Profile.Settings.Boot = true
	raw, _ := json.Marshal(M{"URL": "https://EXAMPLE.org:444/token", "Nodes": []engine.Node{n}, "Updated": 123, "Profile": s.Profile, "Geo": "a"})
	if err := atomic(home+"/state.json", raw); err != nil {
		t.Fatal(err)
	}
	s, e := read()
	if e != nil || len(s.Groups) != 1 || s.Groups[0].Name != "example.org" || s.Groups[0].Updated != 123 || s.Geo != "a" || !s.Profile.Settings.Boot {
		t.Fatal("migration failed")
	}
	if s.Profile.Node.ID != s.Profile.Settings.Selected || s.Profile.Node != s.Groups[0].Nodes[0] {
		t.Fatal("profile mismatch")
	}
	if err := render("192.168.37.1", false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(home + "/state.json"); string(b) != string(raw) {
		t.Fatal("reading old settings should not write to flash")
	}
	if _, e := change(Request{Action: "renameGroup", Group: s.Groups[0].ID, Name: "Work"}); e != nil {
		t.Fatal(e)
	}
	next, err := read()
	if err != nil || next.Profile != s.Profile || next.Groups[0].Name != "Work" || next.Groups[0].Nodes[0] != s.Profile.Node {
		t.Fatal("second read")
	}
	if _, e := change(Request{Action: "deleteGroup", Group: s.Groups[0].ID}); e == nil {
		t.Fatal("deleted boot node")
	}
}

func TestIndependentSubscriptions(t *testing.T) {
	// Other routers follow a node that changes, see TestFollow.
	defer func(full bool) { engine.Full = full }(engine.Full)
	engine.Full = false
	s, n, link := groupFixture(t)
	call := func(req Request) M {
		t.Helper()
		m, err := change(req)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	before := s.Profile
	uri := "https://example.org/new-token"
	m := call(Request{Action: "import", Source: uri})
	id := m["group"].(string)
	call(Request{Action: "import", Source: "https://EXAMPLE.ORG:444/third"})
	call(Request{Action: "import", Source: link, Group: "manual"})
	s, _ = read()
	if len(s.Groups) != 3 || s.Groups[1].Name != "example.org (2)" || s.Groups[2].Name != "example.org (3)" || len(s.Manual) != 1 || s.Manual[0] != n {
		t.Fatal("group split")
	}
	seen := map[string]bool{}
	for _, r := range summary(s)["nodes"].([]M) {
		key := r["id"].(string)
		if seen[key] {
			t.Fatal("same credentials collapsed across groups")
		}
		seen[key] = true
		if nn, _ := s.node(key); nn.ID != key {
			t.Fatal("bad lookup")
		}
	}
	if len(seen) != 4 || s.Profile != before {
		t.Fatal("wrong focus")
	}
	call(Request{Action: "renameGroup", Group: id, Name: " 家庭 "})
	call(Request{Action: "import", Group: id})
	s, _ = read()
	if s.group(id).Name != "家庭" || call(Request{Action: "subscription", Group: id})["source"] != uri {
		t.Fatal("rename lost")
	}
	for _, req := range []Request{
		{Action: "import", Source: uri},
		{Action: "renameGroup", Group: id, Name: "MANUAL"},
		{Action: "renameGroup", Group: id, Name: "example.ORG"},
		{Action: "renameGroup", Group: id, Name: " "},
		{Action: "renameGroup", Group: id, Name: "bad\nname"},
		{Action: "renameGroup", Group: id, Name: strings.Repeat("文", 65)},
		{Action: "import", Group: id, Source: "https://example.org/bad"},
		{Action: "import", Group: id, Source: "https://example.org/empty"},
		{Action: "import", Group: id, Source: link},
		{Action: "import", Group: "missing", Source: uri},
		{Action: "deleteGroup", Group: "manual"},
		{Action: "subscription", Group: "missing"},
	} {
		beforeData := text(home + "/state.json")
		if _, err := change(req); err == nil || text(home+"/state.json") != beforeData {
			t.Fatalf("unsafe %s", req.Action)
		}
	}
	b, _ := json.Marshal(summary(s))
	for _, private := range []string{uri, s.Groups[0].URL, n.Key, n.UUID, n.Host} {
		if strings.Contains(string(b), private) || strings.Contains(report(s), private) {
			t.Fatal("credentials disclosed")
		}
	}
	opts := s.Profile.Settings
	opts.Selected = s.group(id).Nodes[0].ID
	call(Request{Action: "apply", Options: opts})
	if err := atomic(runtimeDir+"/status", []byte("running")); err != nil {
		t.Fatal(err)
	}
	m = call(Request{Action: "import", Group: id, Source: "https://example.org/changed"})
	if _, err := change(Request{Action: "deleteGroup", Group: id}); err == nil {
		t.Fatal("deleted running subscription")
	}
	ns := m["nodes"].([]M)
	if ns[len(ns)-1]["snapshot"] != true || ns[len(ns)-1]["id"] != opts.Selected {
		t.Fatal("lost applied copy")
	}
	call(Request{Action: "apply", Options: before.Settings})
	call(Request{Action: "deleteGroup", Group: id})
	s, _ = read()
	if s.Profile != before || s.group(id) != nil || len(s.Groups) != 2 || len(s.Manual) != 1 {
		t.Fatal("unrelated changes")
	}
}

func TestLongSubscriptionNames(t *testing.T) {
	var s State
	for i := 1; i <= maxGroups; i++ {
		uri := fmt.Sprintf("https://%s.example.org/%d", strings.Repeat("a", 55), i)
		name := s.defaultName(uri)
		if err := s.checkName(name, ""); err != nil {
			t.Fatalf("group %d: %v", i, err)
		}
		s.Groups = append(s.Groups, Subscription{ID: fmt.Sprint(i), Name: name})
	}
}

func TestGroupLimits(t *testing.T) {
	s, _, _ := groupFixture(t)
	s.Groups = make([]Subscription, maxGroups)
	if _, e := s.importSource(Request{Source: "https://example.org/more"}); !errors.Is(e, errLimit) {
		t.Fatal(e)
	}
	s.Groups = []Subscription{{ID: "a", Nodes: make([]engine.Node, 256)}, {ID: "b", Nodes: make([]engine.Node, 256)}}
	if _, e := s.importSource(Request{Source: "https://example.org/more"}); !errors.Is(e, errLimit) {
		t.Fatal(e)
	}
}

func TestDNSAnswerDetails(t *testing.T) {
	server, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	server.SetDeadline(time.Now().Add(3 * time.Second))
	go func() {
		b := make([]byte, 1500)
		size, a, e := server.ReadFrom(b)
		if e != nil || size < 12 {
			return
		}
		end := 12
		for end < size && b[end] != 0 {
			end += int(b[end]) + 1
		}
		if end+5 > size {
			return
		}
		b[2], b[3], b[7], b[11] = 0x81, 0x80, 2, 0
		answer := b[:end+5]
		for _, v := range []byte{1, 2} {
			answer = append(answer, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 10, 0, 4, 1, 1, 1, v)
		}
		server.WriteTo(answer, a)
	}()
	result, err := checkResolver(server.LocalAddr().String(), "test.example.org.")
	if err != nil || result.Count != 2 || !strings.HasPrefix(result.Address, "1.1.1.") {
		t.Fatalf("got %+v %v", result, err)
	}
}
