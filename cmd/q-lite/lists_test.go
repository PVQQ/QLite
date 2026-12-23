package main

import (
	"errors"
	"maps"
	"os"
	"strings"
	"testing"

	"qlite/internal/engine"
)

// geosite builds a rule file with the given categories. A geoip file starts alike.
func geosite(names ...string) (b []byte) {
	for _, n := range names {
		b = append(append(b, 1<<3|2, byte(len(n)+2), 1<<3|2, byte(len(n))), n...)
	}
	return b
}

func TestLists(t *testing.T) {
	defer func(full bool, get func(engine.Route, string, string) (map[string][]byte, error)) {
		engine.Full, downloadGeo = full, get
	}(engine.Full, downloadGeo)
	engine.Full = true
	s := testState(t)
	if os.WriteFile(bundle+"/geosite.dat", geosite("CN", "NETFLIX"), 0600) != nil || os.WriteFile(bundle+"/geoip.dat", geosite("CN", "TELEGRAM"), 0600) != nil {
		t.Fatal("rules")
	}
	apply := func(proxy, want, value string) {
		t.Helper()
		o := s.Profile.Settings
		o.Proxy = proxy
		_, err := change(Request{Action: "apply", Options: o})
		bad, _ := err.(entryError)
		if (err == nil) != (want == "") || (err != nil && err.Error() != want) || bad.value != value {
			t.Fatal(proxy, err)
		}
		// What cannot be used is not saved either.
		if now, _ := read(); (now.Profile.Settings.Proxy == proxy) != (want == "") {
			t.Fatal("saved", now.Profile.Settings.Proxy)
		}
	}
	apply("geosite:steam", "entry", "geosite:steam")
	apply("a.test x", "entry", "x")
	apply(strings.Repeat("a.test ", 600), "listSize", "")
	apply("a.test geosite:netflix geoip:telegram", "", "")

	// Rules without a category that is in use would keep Xray from starting.
	files := map[string][]byte{"geosite.dat": geosite("CN"), "geoip.dat": geosite("CN", "TELEGRAM")}
	socket := "none"
	downloadGeo = func(r engine.Route, _, _ string) (map[string][]byte, error) {
		socket = r.Socket
		return maps.Clone(files), nil
	}
	if _, err := change(Request{Action: "geo"}); err != (entryError{"geoEntry", "geosite:netflix"}) || socket != "" {
		t.Fatal(err, socket)
	}
	if now, _ := read(); now.Geo != "" {
		t.Fatal("kept the wrong rules")
	}
	files["geosite.dat"] = geosite("CN", "NETFLIX", "STEAM")
	if _, err := change(Request{Action: "geo"}); err != nil {
		t.Fatal(err)
	}
	apply("geosite:steam", "", "")
	if _, err := change(Request{Action: "resetGeo"}); err != (entryError{"geoEntry", "geosite:steam"}) {
		t.Fatal(err)
	}
	if now, _ := read(); now.Geo != "a" {
		t.Fatal("went back to rules without the category")
	}
	apply("", "", "")
	if _, err := change(Request{Action: "resetGeo"}); err != nil {
		t.Fatal(err)
	}
	downloadGeo = func(engine.Route, string, string) (map[string][]byte, error) { return nil, errors.New("fetch") }
	if _, err := change(Request{Action: "geo"}); err == nil || err.Error() != "fetch" {
		t.Fatal(err)
	}

	// The E750 reads no rule files for this and keeps its own message.
	engine.Full = false
	apply("geosite:netflix", "settings", "")
	apply("a.test", "", "")
}

func TestBypassWithLists(t *testing.T) {
	defer func(full bool) { engine.Full = full }(engine.Full)
	engine.Full = true
	s := testState(t)
	bundle = "../../rules"
	for proxy, want := range map[string]string{"": " 1.0.1.0-1.0.3.255,", "1.0.2.0/24": " 1.0.1.0-1.0.1.255, 1.0.3.0-1.0.3.255,", "a.test": "", "geosite:netflix": "", "geoip:telegram": " 1.0.1.0-1.0.3.255,"} {
		s.Profile.Settings.Proxy = proxy
		save(s)
		rendered(t)
		if got := text(runtimeDir + "/cn.nft"); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Fatalf("%q: %.120s", proxy, got)
		}
	}
}
