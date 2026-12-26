package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"qlite/internal/engine"
)

func TestServers(t *testing.T) { bothSizes(t, testServers) }

// bothSizes runs a test as on the E750 and as on the other routers.
func bothSizes(t *testing.T, fn func(t *testing.T)) {
	defer func(full bool) { engine.Full = full }(engine.Full)
	for _, full := range []bool{false, true} {
		engine.Full = full
		t.Run(map[bool]string{false: "E750", true: "full"}[full], fn)
	}
}

func testServers(t *testing.T) {
	s := testState(t)
	rules := "../../rules/geosite.dat"
	if engine.Full {
		rules = "../../rules/geosite-full.dat"
	}
	if b, err := os.ReadFile(rules); err != nil || os.WriteFile(bundle+"/geosite.dat", b, 0600) != nil {
		t.Fatal("rules")
	}
	base := s.Profile.Node
	node := func(id, host string, port int) engine.Node {
		n := base
		n.ID, n.Host, n.Port = id, host, port
		return n
	}
	s.Manual = []engine.Node{node("a", "203.0.113.5", 8443), node("b", "two.airport.jp", 443), node("c", "two.airport.jp", 8443), node("d", "gone.airport.xyz", 443), node("e", "2001:db8::1", 443), node("f", "relay.airport.cn", 443)}
	// Entries that only show a text, as many subscriptions have them.
	for i, host := range []string{"1.1.1.1", "8.8.8.8", "127.0.0.1", "0.0.0.0", "192.168.8.1", s.Profile.Settings.Remote, s.Profile.Settings.Local, "www.google.com", "google.com", "www.youtube.com", "github.com"} {
		s.Manual = append(s.Manual, node(strconv.Itoa(i), host, 443))
	}
	// Many sites share the address of a CDN. With REALITY, it is the server itself.
	cdn, own := node("cdn", "cdn.airport.jp", 443), node("own", "203.0.113.6", 8443)
	cdn.Extra = engine.Extra{Security: "tls", Flow: "none", Transport: "ws", Path: "/"}
	own.Extra = engine.Extra{Flow: "none", Transport: "xhttp", Path: "/"}
	s.Manual = append(s.Manual, cdn, own)
	var guard sync.Mutex
	var asked []string
	old := lookupHost
	defer func() { lookupHost = old }()
	answers := map[string][]string{"two.airport.jp": {"198.51.100.1", "198.51.100.2"}, "relay.airport.cn": {"198.51.100.3", "10.0.0.1"}, "node.example.org": {"198.51.100.9"}, "www.google.com": {"198.51.100.66"}}
	lookupHost = func(_ context.Context, host string) []string {
		guard.Lock()
		defer guard.Unlock()
		asked = append(asked, host)
		return answers[host]
	}
	now := time.Unix(1800000000, 0)
	check := func(when time.Time, ask string, want map[int][]string) {
		t.Helper()
		asked = nil
		got := s.servers(when)
		slices.Sort(asked)
		if strings.Join(asked, " ") != ask || !reflect.DeepEqual(got.Ports, want) || slices.Contains(got.Names, "www.google.com") || !slices.Contains(got.Names, "two.airport.jp") {
			t.Fatal(asked, got)
		}
	}
	want := map[int][]string{8443: {"203.0.113.5", "198.51.100.1", "198.51.100.2", "203.0.113.6"}, 443: {"198.51.100.9", "198.51.100.1", "198.51.100.2", "198.51.100.3"}}
	check(now, "gone.airport.xyz node.example.org relay.airport.cn two.airport.jp", want)
	// Once is enough while the service runs. Only a name that failed is asked for again.
	answers["two.airport.jp"], answers["gone.airport.xyz"] = nil, []string{"198.51.100.4"}
	check(now.Add(30*time.Second), "", want)
	want[443] = []string{"198.51.100.9", "198.51.100.1", "198.51.100.2", "198.51.100.4", "198.51.100.3"}
	check(now.Add(90*time.Second), "gone.airport.xyz", want)
	// No name may bring a flood of addresses.
	for i := range 40 {
		answers["many.airport.xyz"] = append(answers["many.airport.xyz"], "203.0.113."+strconv.Itoa(i+1))
	}
	s.Manual = []engine.Node{node("m", "many.airport.xyz", 443)}
	if got := s.servers(now); len(got.Ports[443]) != maxAddresses+1 {
		t.Fatal(got)
	}
}

func TestDue(t *testing.T) {
	at := func(v string) time.Time {
		r, err := time.Parse(time.RFC3339, v)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for _, c := range []struct {
		updated, now string
		days, hour   int
		zone         string
		want         bool
	}{
		{"2026-12-20T04:02:00+08:00", "2026-12-21T03:59:00+08:00", 1, 4, "+0800", false},
		{"2026-12-20T04:02:00+08:00", "2026-12-21T04:01:00+08:00", 1, 4, "+0800", true},
		{"2026-12-21T04:01:30+08:00", "2026-12-21T23:59:00+08:00", 1, 4, "+0800", false},
		// Switched off at four, so it comes later.
		{"2026-12-20T04:02:00+08:00", "2026-12-21T19:00:00+08:00", 1, 4, "+0800", true},
		{"2026-12-14T04:02:00-05:00", "2026-12-20T12:00:00-05:00", 7, 4, "-0500", false},
		{"2026-12-14T04:02:00-05:00", "2026-12-21T04:03:00-05:00", 7, 4, "-0500", true},
		{"2026-12-18T04:02:00-05:00", "2026-12-20T12:00:00-05:00", 3, 4, "-0500", false},
		{"2026-12-18T04:02:00-05:00", "2026-12-21T04:03:00-05:00", 3, 4, "-0500", true},
		{"2026-12-20T04:02:00+08:00", "2026-12-25T04:01:00+08:00", 0, 4, "+0800", false},
		{"2026-12-20T23:59:00+05:30", "2026-12-21T00:01:00+05:30", 1, 0, "+0530", true},
		{"1970-01-01T00:00:00Z", "2026-12-25T04:01:00Z", 7, 4, "junk", true},
	} {
		if got := due(at(c.updated).Unix(), c.days, c.hour, zoneOffset(c.zone), at(c.now)); got != c.want {
			t.Fatal(c, got)
		}
	}
	for zone, want := range map[string]int{"+0800": 28800, "-0330": -12600, "+0545": 20700, "": 0, "UTC": 0, "+08:00": 0} {
		if got := zoneOffset(zone); got != want {
			t.Fatal(zone, got)
		}
	}
}

// link builds a VLESS link. The key of the node decides whether it is another one.
func link(host, name string) string {
	return "vless://00000000-0000-4000-8000-000000000001@" + host + ":443?security=reality&flow=xtls-rprx-vision&encryption=none&type=tcp&sni=www.example.org&fp=chrome&pbk=ERERERERERERERERERERERERERERERERERERERERERE&sid=ab#" + name
}

// subscribed starts with one subscription whose first node is in use.
func subscribed(t *testing.T, links ...string) (*fixture, *[]string) {
	t.Helper()
	f := failoverState(t, 0)
	old := fetchSubscription
	t.Cleanup(func() { fetchSubscription = old })
	answer := links
	fetchSubscription = func(engine.Route, string, int64) ([]byte, error) {
		if answer == nil {
			return nil, engine.ErrFetch
		}
		return []byte(strings.Join(answer, "\n")), nil
	}
	f.Groups, f.Manual = nil, nil
	f.Profile.Node = engine.Node{}
	save(f.State)
	if _, err := change(Request{Action: "import", Source: "https://example.org/sub"}); err != nil {
		t.Fatal(err)
	}
	s, _ := read()
	s.Profile.Node = s.Groups[0].Nodes[0]
	s.Profile.Settings.Selected, s.Profile.Settings.UDP = s.Profile.Node.ID, false
	save(s)
	f.State, f.calls = s, nil
	return f, &answer
}

func trojan(host, name string) string {
	return "trojan://password@" + host + ":443?security=tls&sni=www.example.org#" + name
}

func TestFollow(t *testing.T) {
	for name, c := range map[string]struct {
		links []string
		full  bool
		host  string // of the node in use afterwards
	}{
		"moved":      {[]string{link("new.example.org", "HK"), link("two.example.org", "JP")}, true, "new.example.org"},
		"same":       {[]string{link("one.example.org", "HK"), link("new.example.org", "HK")}, true, "one.example.org"},
		"renamed":    {[]string{link("one.example.org", "HK 2"), link("new.example.org", "HK")}, true, "one.example.org"},
		"two of one": {[]string{link("new.example.org", "HK"), link("old.example.org", "HK")}, true, "one.example.org"},
		"gone":       {[]string{link("two.example.org", "JP")}, true, "one.example.org"},
		"E750":       {[]string{link("new.example.org", "HK")}, false, "one.example.org"},
		// A node with the same name but another protocol neither takes over nor is in the way.
		"other protocol": {[]string{trojan("new.example.org", "HK"), link("two.example.org", "JP")}, true, "one.example.org"},
		"other security": {[]string{strings.Replace(link("new.example.org", "HK"), "security=reality", "security=tls", 1)}, true, "one.example.org"},
		"both protocols": {[]string{trojan("old.example.org", "HK"), link("new.example.org", "HK")}, true, "new.example.org"},
		// The service would stop with it, and nobody is there to see that.
		"refused": {[]string{link("new.example.org", "HK")}, true, "one.example.org"},
	} {
		f, answer := subscribed(t, link("one.example.org", "HK"), link("two.example.org", "JP"))
		engine.Full = c.full
		if *answer = c.links; name == "refused" {
			f.bad = "HK"
		}
		m, err := change(Request{Action: "import", Group: f.Groups[0].ID})
		if err != nil {
			t.Fatal(name, err)
		}
		s, _ := read()
		moved := c.host != "one.example.org"
		want := []string(nil)
		if moved {
			want = []string{"relaunch"}
		}
		if s.Profile.Node.Host != c.host || s.Profile.Settings.Selected != s.Profile.Node.ID || m["moved"] != moved || m["restarting"] != moved || !slices.Equal(f.calls, want) {
			t.Fatal(name, s.Profile.Node.Host, m["moved"], f.calls)
		}
		if name == "renamed" && s.Profile.Node.Name != "HK 2" {
			t.Fatal(s.Profile.Node.Name)
		}
	}
	// On a standby node nothing starts again. The new server begins with a clean record.
	for _, by := range []string{"page", "auto"} {
		f, answer := subscribed(t, link("one.example.org", "HK"), link("two.example.org", "JP"))
		now := time.Now()
		f.Profile.Settings.NodesEvery = 1
		f.Groups[0].Updated = now.Add(-48 * time.Hour).Unix()
		save(f.State)
		standby := f.Groups[0].Nodes[1]
		(Standby{Node: standby, Count: 5, Steady: 3}).save()
		*answer = []string{link("new.example.org", "HK"), link("two.example.org", "JP")}
		if by == "auto" {
			if err := auto("+0000", now); err != nil {
				t.Fatal(err)
			}
		} else if m, err := change(Request{Action: "import", Group: f.Groups[0].ID}); err != nil || m["restarting"] != false || m["moved"] != true {
			t.Fatal(err, m["restarting"], m["moved"])
		}
		s, _ := read()
		if s.Profile.Node.Host != "new.example.org" || s.inUse().Node != standby || f.calls != nil || readStandby() != (Standby{Node: standby, Count: 1}) {
			t.Fatal(by, s.Profile.Node.Host, f.calls, readStandby())
		}
	}
	// While the service is off only the choice changes.
	f, answer := subscribed(t, link("one.example.org", "HK"))
	atomic(runtimeDir+"/status", []byte("off"))
	*answer = []string{link("new.example.org", "HK")}
	if m, err := change(Request{Action: "import", Group: f.Groups[0].ID}); err != nil || m["restarting"] != false || m["moved"] != true || f.calls != nil {
		t.Fatal(m, err, f.calls)
	}
}

func TestAuto(t *testing.T) {
	now := time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC)
	oldGeo := downloadGeo
	defer func() { downloadGeo = oldGeo }()
	geos := 0
	files := map[string][]byte{"geosite.dat": geosite("CN"), "geoip.dat": geosite("CN", "PRIVATE")}
	downloadGeo = func(engine.Route, string, string) (map[string][]byte, error) { geos++; return maps.Clone(files), nil }
	prepare := func(nodesEvery, geoEvery int) (*fixture, *[]string) {
		f, answer := subscribed(t, link("one.example.org", "HK"))
		f.Profile.Settings.NodesEvery, f.Profile.Settings.GeoEvery = nodesEvery, geoEvery
		f.Groups[0].Updated = now.Add(-48 * time.Hour).Unix()
		save(f.State)
		geos = 0
		return f, answer
	}
	updated := func() int64 { s, _ := read(); return s.Groups[0].Updated }

	f, answer := prepare(0, 0)
	before := updated()
	if auto("+0000", now) != nil || updated() != before || geos != 0 {
		t.Fatal("updates although it is off")
	}
	f, answer = prepare(1, 0)
	if auto("+0000", now) != nil || updated() == before || f.calls != nil || geos != 0 {
		t.Fatal("no update, or a restart without need", f.calls)
	}
	// The node moved. The core starts again with the new one.
	f, answer = prepare(1, 0)
	*answer = []string{link("new.example.org", "HK")}
	if err := auto("+0000", now); err != nil || !slices.Equal(f.calls, []string{"relaunch"}) {
		t.Fatal(err, f.calls)
	}
	// After a failure the next try comes an hour later.
	f, answer = prepare(1, 0)
	*answer = nil
	if auto("+0000", now) != nil || updated() != before {
		t.Fatal("failed update")
	}
	*answer = []string{link("one.example.org", "HK")}
	if auto("+0000", now.Add(50*time.Minute)) != nil || updated() != before {
		t.Fatal("too early")
	}
	if auto("+0000", now.Add(61*time.Minute)) != nil || updated() == before {
		t.Fatal("no second try")
	}
	// New rules need the core to load them, unchanged ones do not.
	f, _ = prepare(0, 1)
	backup := f.Profile.Node
	backup.ID, backup.Host = "standby", "standby.example.org"
	live := Standby{Node: backup, Count: 2, Steady: 4}
	if live.save() != nil {
		t.Fatal("standby")
	}
	if err := auto("+0000", now); err != nil || geos != 1 || !slices.Equal(f.calls, []string{"relaunch"}) {
		t.Fatal(err, geos, f.calls)
	}
	s, _ := read()
	if readStandby() != live || s.inUse().Node != backup {
		t.Fatal("scheduled rules update forced failback")
	}
	// The same applies to a pending manual rule update with no node change.
	f.calls = nil
	if _, err := change(Request{Action: "apply", Options: s.Profile.Settings}); err != nil ||
		readStandby() != live || !slices.Equal(f.calls, []string{"disable", "relaunch"}) {
		t.Fatal("manual rules update forced failback", err, f.calls)
	}
	info := geoInfo(s)
	if s.Geo != "a" || info.Sites != 1 || info.IPs != 2 {
		t.Fatal(s.Geo, info)
	}
	info.Updated = now.Add(-48 * time.Hour).Unix()
	info.save(s.rules())
	os.Remove(runtimeDir + "/tried")
	f.calls = nil
	if err := auto("+0000", now); err != nil || geos != 2 || f.calls != nil {
		t.Fatal(err, geos, f.calls)
	}
	if s, _ = read(); s.Geo != "a" || geoInfo(s).Updated <= info.Updated {
		t.Fatal("unchanged rules", s.Geo)
	}
	// Nothing happens while the service is off, on the E750 or during another change.
	for name, act := range map[string]func(){
		"off": func() { atomic(runtimeDir+"/status", []byte("off")) }, "E750": func() { engine.Full = false },
	} {
		prepare(1, 1)
		act()
		if auto("+0000", now) != nil || updated() != before || geos != 0 {
			t.Fatal(name)
		}
	}
	// Useless rules are not fetched again before the next day.
	f, _ = prepare(0, 1)
	good := files["geosite.dat"]
	f.Profile.Settings.Direct = "geosite:gone"
	save(f.State)
	for i, want := range []int{1, 1, 2} {
		if err := auto("+0000", now.Add([]time.Duration{0, 23, 25}[i]*time.Hour)); err != nil || geos != want || f.calls != nil {
			t.Fatal(i, err, geos, f.calls)
		}
		files["geosite.dat"], files["geoip.dat"] = good, geosite("CN", "PRIVATE")
	}
	// The page can act during a download. What it changes stays, and its removal of the
	// subscription or a restart wins.
	oldFetch, oldPause := fetchSubscription, lockPause
	defer func() { lockPause = oldPause }()
	lockPause = time.Millisecond
	for name, act := range map[string]func(){
		"settings": func() { s, _ := read(); s.Profile.Settings.Remote = "9.9.9.9"; save(s) },
		"deleted":  func() { s, _ := read(); s.Groups = nil; save(s) },
		"restart":  func() { atomic(runtimeDir+"/pid", []byte("78")) },
	} {
		prepare(1, 0)
		inner := fetchSubscription
		fetchSubscription = func(r engine.Route, uri string, limit int64) ([]byte, error) {
			unlock, err := lock("control")
			if err != nil {
				t.Fatal("the download holds the lock")
			}
			act()
			time.AfterFunc(20*time.Millisecond, unlock)
			return inner(r, uri, limit)
		}
		err := auto("+0000", now)
		fetchSubscription = oldFetch
		s, _ := read()
		switch name {
		case "settings":
			if err != nil || s.Profile.Settings.Remote != "9.9.9.9" || s.Groups[0].Updated == before {
				t.Fatal(name, err, s.Profile.Settings.Remote)
			}
		case "deleted":
			if len(s.Groups) != 0 {
				t.Fatal(name)
			}
		case "restart":
			if err == nil || s.Groups[0].Updated != before {
				t.Fatal(name, err)
			}
		}
	}
}

func TestOwnRules(t *testing.T) {
	f := failoverState(t, 0)
	f.Profile.Settings.UDP = false
	save(f.State)
	oldGeo, oldLoads := downloadGeo, loads
	defer func() { downloadGeo, loads = oldGeo, oldLoads }()
	files := map[string][]byte{"geosite.dat": geosite("CN", "MINE"), "geoip.dat": geosite("CN", "PRIVATE")}
	var urls []string
	downloadGeo = func(_ engine.Route, ip, site string) (map[string][]byte, error) {
		urls = []string{ip, site}
		return files, nil
	}
	good := false
	loads = func(string, engine.Settings) bool { return good }
	o := engine.Settings{GeositeURL: "https://rules.example.org/geosite.dat"}
	// The core refuses the file, so neither it nor its address is kept.
	if _, err := change(Request{Action: "geo", Options: o}); err == nil || err.Error() != "geo" {
		t.Fatal(err)
	}
	if s, _ := read(); s.Geo != "" || s.Profile.Settings.GeositeURL != "" {
		t.Fatal("kept", s.Geo)
	}
	good = true
	m, err := change(Request{Action: "geo", Options: o})
	if err != nil || !slices.Equal(urls, []string{"", o.GeositeURL}) {
		t.Fatal(err, urls)
	}
	s, _ := read()
	b, _ := json.Marshal(m["geo"])
	if s.Geo != "a" || s.Profile.Settings.GeositeURL != o.GeositeURL || !strings.Contains(string(b), `"from":"rules.example.org"`) || m["geoPending"] != true {
		t.Fatal(s.Geo, string(b))
	}
	for _, bad := range []string{"http://example.org/a.dat", "file:///etc/passwd", "https://user:pw@example.org/a", "x"} {
		if _, err := change(Request{Action: "geo", Options: engine.Settings{GeoIPURL: bad}}); err != engine.ErrURL {
			t.Fatal(bad, err)
		}
	}
	if _, err := change(Request{Action: "resetGeo"}); err != nil {
		t.Fatal(err)
	}
	if s, _ = read(); s.Geo != "" || s.Profile.Settings.GeositeURL != "" {
		t.Fatal("reset", s.Profile.Settings)
	}
	// The E750 takes no other source.
	engine.Full = false
	if _, err := change(Request{Action: "geo", Options: o}); err != nil || !slices.Equal(urls, []string{"", ""}) {
		t.Fatal(err, urls)
	}
}

// None of the new settings disturbs a running service.
func TestQuietSettings(t *testing.T) {
	f := failoverState(t, 0)
	f.Profile.Settings.UDP = false
	save(f.State)
	o := f.Profile.Settings
	o.Fetch, o.NodesEvery, o.GeoEvery, o.Hour, o.GeositeURL = "proxy", 7, 1, 23, "https://example.org/a"
	m, err := change(Request{Action: "apply", Options: o})
	if err != nil || m["restarting"] != false || !slices.Equal(f.calls, []string{"disable"}) {
		t.Fatal(err, f.calls)
	}
	// A state file from before has none of them.
	s, _ := read()
	b, _ := json.Marshal(s)
	var raw map[string]any
	json.Unmarshal(b, &raw)
	options := raw["Profile"].(map[string]any)["Settings"].(map[string]any)
	for _, k := range []string{"fetch", "nodesEvery", "geoEvery", "hour", "geositeURL", "geoipURL"} {
		delete(options, k)
	}
	b, _ = json.Marshal(raw)
	atomic(home+"/state.json", b)
	if s, err = read(); err != nil || s.Profile.Settings.Fetch != "auto" || s.Profile.Settings.Hour != 4 || !s.Profile.Settings.Valid() {
		t.Fatal(err, s.Profile.Settings)
	}
}

func TestRoute(t *testing.T) {
	s := testState(t)
	s.Profile.Settings.Fetch = "proxy"
	atomic(runtimeDir+"/relay", nil)
	if r := s.route(time.Second); r.Socket != "" {
		t.Fatal("uses the node while the service is off")
	} else if _, err := r.Get("https://example.org/a", 9); !errors.Is(err, engine.ErrProxy) {
		t.Fatal(err)
	}
	atomic(runtimeDir+"/status", []byte("running"))
	if r := s.route(time.Second); r.Socket != runtimeDir+"/relay" || r.Mode != "proxy" {
		t.Fatal(r)
	}
}

func TestFollowNodeType(t *testing.T) {
	for _, pair := range [][2]engine.Extra{
		{{}, {Flow: "none"}},
		{{Security: "tls", Flow: "none", Transport: "ws"}, {Security: "tls", Flow: "none", Transport: "xhttp"}},
		{{Kind: "shadowsocks", Cipher: "aes-128-gcm"}, {Kind: "shadowsocks", Cipher: "aes-256-gcm"}},
		{{}, {Encryption: "enabled"}},
	} {
		a, b := engine.Node{Extra: pair[0]}, engine.Node{Extra: pair[1]}
		if sameNodeType(a, b) || sameNodeType(b, a) || !sameNodeType(a, a) {
			t.Fatal(pair)
		}
	}
}

func TestUpgradeFrom040(t *testing.T) {
	oldHome := home
	home = t.TempDir()
	defer func() { home = oldHome }()
	// State layout from v0.4.0, before the IPv6 setting and protocol extensions.
	const saved = `{"Groups":[{"ID":"g","Name":"Home","URL":"https://example.org/sub","Updated":100,"Nodes":[{"ID":"g:one","Host":"one.example.org","Port":443}]}],"Manual":[{"ID":"two","Host":"two.example.org","Port":8443}],"Profile":{"Node":{"ID":"g:one","Host":"one.example.org","Port":443},"Settings":{"selected":"g:one","mode":"custom","direct":"example.cn","proxy":"example.org","fallback":"direct","local":"223.5.5.5","remote":"1.1.1.1","udp":true,"boot":true,"fetch":"auto","hour":4}}}`
	if err := os.WriteFile(home+"/state.json", []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	var want State
	if err := json.Unmarshal([]byte(saved), &want); err != nil {
		t.Fatal(err)
	}
	want.Profile.Settings.IPv6 = "block"
	for i := 0; i < 2; i++ {
		got, err := read()
		if err != nil || !reflect.DeepEqual(got, want) || !got.Profile.Node.Classic() {
			t.Fatalf("upgrade pass %d: %v, %+v", i, err, got)
		}
		if err := save(got); err != nil {
			t.Fatal(err)
		}
	}
}
