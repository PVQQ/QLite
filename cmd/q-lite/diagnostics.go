package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"qlite/internal/engine"
	"strconv"
	"strings"
	syncatomic "sync/atomic"
	"time"
)

var version = "dev"
var coreVersion = "unknown"
var bundle = "/usr/lib/q-lite"

type geoMetadata struct {
	GeoIP   string `json:"ip"`
	Geosite string `json:"site"`
	Updated int64  `json:"updated"`
	// How many categories there are, and where files come from that the user chose.
	IPs   int    `json:"ips"`
	Sites int    `json:"sites"`
	From  string `json:"from"`
}

// Slot names repeat after two updates. Compare both loaded files as well.
func (g geoMetadata) marker(slot string) string {
	if slot == "" {
		return ""
	}
	return slot + ":" + g.GeoIP + ":" + g.Geosite
}

func newGeoInfo(files map[string][]byte) geoMetadata {
	id := func(key string) string { return fmt.Sprintf("%x", sha256.Sum256(files[key]))[:12] }
	return geoMetadata{GeoIP: id("geoip.dat"), Geosite: id("geosite.dat"), Updated: time.Now().Unix(),
		IPs: engine.Count(files["geoip.dat"]), Sites: engine.Count(files["geosite.dat"])}
}
func (g geoMetadata) save(dir string) error {
	b, _ := json.Marshal(g)
	return atomic(dir+"/geo.json", b)
}
func geoInfo(s State) geoMetadata {
	dir := s.rules()
	var meta geoMetadata
	b, _ := os.ReadFile(dir + "/geo.json")
	if json.Unmarshal(b, &meta) != nil && dir != bundle {
		// Upgrade a v0.1.0 manual download once, outside the status polling loop.
		files := map[string][]byte{}
		for _, name := range []string{"geoip.dat", "geosite.dat"} {
			path := dir + "/" + name
			info, err := os.Stat(path)
			if err != nil || info.Size() > 1<<20 {
				return meta
			}
			files[name], err = os.ReadFile(path)
			if err != nil {
				return meta
			}
			if info.ModTime().Unix() > meta.Updated {
				meta.Updated = info.ModTime().Unix()
			}
		}
		meta.GeoIP = fmt.Sprintf("%x", sha256.Sum256(files["geoip.dat"]))[:12]
		meta.Geosite = fmt.Sprintf("%x", sha256.Sum256(files["geosite.dat"]))[:12]
		raw, _ := json.Marshal(meta)
		_ = atomic(dir+"/geo.json", raw)
	}
	if dir == bundle {
		meta.Updated, _ = strconv.ParseInt(text(dir+"/installed-at"), 10, 64)
	}
	return meta
}

func boot(on bool) error {
	if on {
		return initAction("enable")
	}
	return initAction("disable")
}
func active() bool {
	switch text(runtimeDir + "/status") {
	case "running", "waiting", "starting":
		return true
	}
	return false
}
func needsRestart(old State, p engine.Profile) bool {
	prior := old.Profile
	prior.Settings = prior.Settings.Without(p.Settings)
	prior.Node.Name = p.Node.Name
	return prior != p || text(runtimeDir+"/geo") != geoInfo(old).marker(old.Geo)
}

// onlyCore is true when p differs in nothing that the firewall depends on. Then a
// new start of the core is enough, and the rules can stay. That includes new rule
// files, for which the service loads the mainland ranges again.
func onlyCore(old, p engine.Settings) bool {
	p.Selected = old.Selected
	return p == old.Without(p)
}

// takesOver is true once the rules are in place, also while the core starts again.
func takesOver() bool {
	status := text(runtimeDir + "/status")
	return status == "running" || (status == "starting" && text(runtimeDir+"/lan") != "")
}

// applyProfile saves the profile and brings the service in line with it. Restart
// is what the caller found out about a service that is running.
func applyProfile(old State, p engine.Profile, action string, restart bool) error {
	next := old
	next.Profile = p
	wasActive := active()
	wasBoot := old.Profile.Settings.Boot
	if err := save(next); err != nil {
		return err
	}
	if err := boot(p.Settings.Boot); err != nil {
		_ = save(old)
		return err
	}
	var err error
	switch {
	case !wasActive && action == "start":
		err = initAction("start")
	case wasActive && restart:
		if !engine.Full || !takesOver() || !onlyCore(old.Profile.Settings, p.Settings) {
			err = initAction("restart")
		} else if action == "use" || old.Profile.Node.ID != p.Node.ID {
			// If both launch paths fail, the old core may still be
			// serving the standby. Restore its health counters as well.
			previous := readStandby()
			if (Standby{}).save() != nil || relaunch() != nil {
				err = initAction("restart")
				if err != nil && active() {
					_ = previous.save()
				}
			}
		} else {
			// Applying new GEO files alone must not force a failback.
			err = reload()
		}
	}
	if err != nil {
		_ = save(old)
		_ = boot(wasBoot)
	}
	return err
}

// The event ring is kept on tmpfs. Never store raw errors, URLs or node fields.
func record(action string, err error) {
	switch action {
	case "dnsCheck", "check", "apply", "start", "stop", "import", "geo", "resetGeo", "saveNode", "deleteNode", "renameGroup", "deleteGroup", "use", "failover", "failback", "recover", "uplink", "noCandidate", "autoNodes", "autoGeo":
	default:
		return
	}
	result := "ok"
	if err != nil {
		result = "failed"
	}
	path := runtimeDir + "/events"
	lines := strings.FieldsFunc(text(path), func(c rune) bool { return c == '\n' })
	if len(lines) > 19 {
		lines = lines[len(lines)-19:]
	}
	lines = append(lines, time.Now().UTC().Format(time.RFC3339)+" "+action+" "+result)
	_ = atomic(path, []byte(strings.Join(lines, "\n")+"\n"))
}

func report(s State) string {
	var b strings.Builder
	o := s.Profile.Settings
	status := text(runtimeDir + "/status")
	switch status {
	case "running", "off", "waiting", "starting", "core", "config", "firewall", "tproxy", "bridge", "timeout", "lan", "policy", "ipv6Unavailable":
	default:
		status = "unknown"
	}
	mode := o.Mode
	if mode != "global" && mode != "split" && mode != "custom" {
		mode = "unknown"
	}
	fmt.Fprintf(&b, "Q Lite %s / Xray-core %s\n%s\nstate=%s mode=%s udp=%t quic=%t boot=%t\n", version, coreVersion, time.Now().UTC().Format(time.RFC3339), status, mode, o.UDP, o.AllowsQUIC(), o.Boot)
	_, udp := os.Stat(runtimeDir + "/udp")
	_, table := os.Stat(runtimeDir + "/table")
	var features []string
	for _, feature := range strings.Fields(text(runtimeDir + "/cn")) {
		switch feature {
		case "tcp", "udp", "quic":
			features = append(features, feature)
		}
	}
	bypass := strings.Join(features, "+")
	if bypass == "" {
		bypass = "none"
	}
	fmt.Fprintf(&b, "firewall_marker=%t udp_marker=%t cn_bypass=%s\n", table == nil, udp == nil, bypass)
	six := ipv6State()
	if six == "" {
		six = "none"
	}
	ipv6 := o.IPv6
	switch ipv6 {
	case "auto", "direct", "proxy", "block":
	default:
		ipv6 = "unknown"
	}
	fmt.Fprintf(&b, "ipv6=%s ipv6_rules=%s\n", ipv6, six)
	for _, name := range []string{"tcp_rmem", "tcp_wmem"} {
		if f := strings.Fields(text("/proc/sys/net/ipv4/" + name)); len(f) == 3 {
			if v, e := strconv.Atoi(f[2]); e == nil {
				fmt.Fprintf(&b, "%s_max=%d\n", name, v)
			}
		}
	}
	fetch := o.Fetch
	switch fetch {
	case "auto", "direct", "proxy":
	default:
		fetch = "unknown"
	}
	fmt.Fprintf(&b, "fetch=%s nodes_every=%d geo_every=%d hour=%d own_rules=%t\n", fetch, o.NodesEvery, o.GeoEvery, o.Hour, o.GeositeURL+o.GeoIPURL != "")
	if standby := readStandby(); engine.Full && o.Failover {
		fmt.Fprintf(&b, "failover=on standby_in_use=%t failures=%d\n", standby.Node.ID != "", standby.Count)
	}
	switch dns := text(runtimeDir + "/dns"); dns {
	case "udp", "tcp", "off", "tcp-after-probe":
		fmt.Fprintf(&b, "proxy_dns=%s\n", dns)
	}
	for _, line := range strings.Split(text("/proc/meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) > 1 && f[0] == "MemAvailable:" {
			if v, e := strconv.Atoi(f[1]); e == nil {
				fmt.Fprintf(&b, "MemAvailable=%d KiB\n", v)
			}
		}
	}
	if status == "running" {
		b.WriteString("Current UDP sockets (since start)\n")
		if capacity, err := strconv.Atoi(text(runtimeDir + "/udp-capacity")); err == nil && capacity > 0 {
			fmt.Fprintf(&b, "udp_proxy probe_capacity_bytes=%d\n", capacity)
		}
		b.WriteString(udpCounters())
	}
	b.WriteString("Since boot (router totals)\n")
	var keys []string
	for _, line := range strings.Split(text("/proc/net/snmp"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != "Udp:" && f[0] != "Tcp:") {
			continue
		}
		if _, err := strconv.ParseUint(f[1], 10, 64); err != nil {
			keys = f
			continue
		}
		for i, key := range keys {
			if i >= len(f) {
				break
			}
			switch key {
			case "OutSegs", "RetransSegs", "InErrors", "RcvbufErrors", "SndbufErrors", "InDatagrams", "OutDatagrams":
				if n, e := strconv.ParseUint(f[i], 10, 64); e == nil {
					fmt.Fprintf(&b, "%s %s=%d\n", f[0], key, n)
				}
			}
		}
	}
	b.WriteString("Recent events (UTC)\n")
	for _, file := range []string{"events", "service-events"} {
		for _, line := range strings.Split(text(runtimeDir+"/"+file), "\n") {
			f := strings.Fields(line)
			if len(f) != 3 {
				continue
			}
			if _, err := time.Parse(time.RFC3339, f[0]); err != nil {
				continue
			}
			if f[2] != "ok" && f[2] != "failed" {
				continue
			}
			switch f[1] {
			case "dnsCheck", "check", "apply", "start", "stop", "import", "geo", "resetGeo", "saveNode", "deleteNode", "renameGroup", "deleteGroup", "use", "failover", "failback", "recover", "uplink", "noCandidate", "autoNodes", "autoGeo", "waiting", "starting", "off", "running", "core", "config", "timeout", "tproxy", "bridge", "firewall", "lan", "policy", "ipv6Unavailable":
				fmt.Fprintln(&b, f[0], f[1], f[2])
			}
		}
	}
	return b.String()
}

// Run only on request. The resolver is the same listener as redirected LAN DNS.
type dnsResult struct {
	MS      int64  `json:"ms"`
	Address string `json:"address"`
	Count   int    `json:"count"`
}

func testDNS() (dnsResult, error) {
	addr := net.ParseIP(text(runtimeDir + "/lan"))
	if addr.To4() == nil || !addr.IsGlobalUnicast() {
		return dnsResult{}, errors.New("dnsFail")
	}
	return checkResolver(net.JoinHostPort(addr.String(), "19532"), "www.google.com.")
}

var dnsQuery = []byte("\x51\x4c\x01\x00\x00\x01\x00\x00\x00\x00\x00\x00\x03www\x06google\x03com\x00\x00\x01\x00\x01")

func isReply(b []byte) bool {
	return len(b) >= 12 && b[0] == dnsQuery[0] && b[1] == dnsQuery[1] && b[2]&0x80 != 0
}

// udpDNSAnswers reports whether any reply, whatever it says, comes back in time.
func udpDNSAnswers(endpoint string, tries int, wait time.Duration) bool {
	conn, err := net.Dial("udp4", endpoint)
	if err != nil {
		return false
	}
	defer conn.Close()
	reply := make([]byte, 1500)
	for range tries {
		conn.SetDeadline(time.Now().Add(wait))
		if _, err = conn.Write(dnsQuery); err != nil {
			continue
		}
		if n, err := conn.Read(reply); err == nil && isReply(reply[:n]) {
			return true
		}
	}
	return false
}

func checkResolver(endpoint, name string) (dnsResult, error) {
	// Even a Go resolver with a custom Dial checks /etc/hosts first.
	var dialed syncatomic.Bool
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		dialed.Store(true)
		return (&net.Dialer{}).DialContext(ctx, network, endpoint)
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	start := time.Now()
	ips, err := resolver.LookupIP(ctx, "ip4", name)
	if err != nil || len(ips) == 0 {
		return dnsResult{}, errors.New("dnsFail")
	}
	if !dialed.Load() {
		return dnsResult{}, errors.New("dnsLocal")
	}
	result := dnsResult{MS: time.Since(start).Milliseconds()}
	for _, ip := range ips {
		if ip.IsGlobalUnicast() && !ip.IsPrivate() {
			if result.Count == 0 {
				result.Address = ip.String()
			}
			result.Count++
		}
	}
	if result.Count > 0 {
		return result, nil
	}
	return dnsResult{}, errors.New("dnsFail")
}
