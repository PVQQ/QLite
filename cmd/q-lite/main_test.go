package main

import (
	"encoding/json"
	"qlite/internal/engine"
	"strings"
	"testing"
)

func TestRedactionAndRollback(t *testing.T) {
	before := home
	home = t.TempDir()
	defer func() { home = before }()
	s := Subscription{URL: "https://example.org/secret", Nodes: []engine.Node{{Name: "Node", ID: "1", Key: "secret", UUID: "secret"}}}
	b, _ := json.Marshal(s)
	if atomic(home+"/state.json", b) != nil {
		t.Fatal("store")
	}
	if _, e := change(Request{Action: "import", Source: "not-a-node"}); e == nil {
		t.Fatal("bad import")
	}
	stored, e := read()
	if e != nil || len(stored.Groups) != 1 || stored.Groups[0].URL != s.URL || len(stored.Groups[0].Nodes) != 1 {
		t.Fatal("lost data")
	}
	b, _ = json.Marshal(summary(stored))
	if strings.Contains(string(b), "secret") {
		t.Fatal("credential in reply")
	}
}
