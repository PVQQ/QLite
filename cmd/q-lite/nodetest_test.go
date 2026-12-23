package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// secondCore must wait for every socket, whatever their order, and leave nothing.
func TestSecondCore(t *testing.T) {
	testState(t)
	script := func(body string) {
		t.Helper()
		if err := os.WriteFile(bundle+"/xray", []byte("#!/bin/sh\ncd \"${3%/*}\"\n"+body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	empty := func() {
		t.Helper()
		left, _ := os.ReadDir(runtimeDir)
		for _, f := range left {
			if strings.HasPrefix(f.Name(), "test-") {
				t.Fatal("left", f.Name())
			}
		}
	}
	build := func(dir string) M { return M{"dir": dir} }
	script("touch b\nsleep 0.3\ntouch a\nexec sleep 60\n")
	start := time.Now()
	used := ""
	err := secondCore([]string{"a", "b"}, build, func(dir string) {
		used = dir
		if _, err := os.Stat(dir + "/a"); err != nil {
			t.Fatal("too early")
		}
		var c M
		if json.Unmarshal([]byte(text(dir+"/config.json")), &c) != nil || c["dir"] != dir {
			t.Fatal("config", c)
		}
	})
	if err != nil || used == "" || time.Since(start) > 5*time.Second {
		t.Fatal(err, time.Since(start))
	}
	empty()
	// What a killed test left goes with the next action, but not a test under way.
	for name, age := range map[string]time.Duration{"test-old": 2 * time.Minute, "test-new": 0} {
		dir := runtimeDir + "/" + name
		when := time.Now().Add(-age)
		if os.Mkdir(dir, 0700) != nil || os.WriteFile(dir+"/config.json", nil, 0600) != nil || os.Chtimes(dir, when, when) != nil {
			t.Fatal("fixture")
		}
	}
	sweep()
	if _, err := os.Stat(runtimeDir + "/test-old"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Stat(runtimeDir + "/test-new/config.json"); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(runtimeDir + "/test-new")
	// A core that ends at once is reported at once.
	script("exit 23\n")
	start = time.Now()
	if err := secondCore([]string{"a"}, build, func(string) { t.Fatal("used") }); err != errCore || time.Since(start) > 5*time.Second {
		t.Fatal(err)
	}
	empty()
}
