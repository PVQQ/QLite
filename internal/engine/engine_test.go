package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func example() string {
	return "vless://00000000-0000-4000-8000-000000000001@edge.example.org:443?mode=multi&security=reality&encryption=none&type=tcp&flow=xtls-rprx-vision&pbk=" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)) + "&sid=abcd&sni=example.org&spx=%2F#%E6%B5%8B%E8%AF%95"
}
func TestSubscription(t *testing.T) {
	raw := "vmess://ignored\r\n" + example() + "\n" + example()
	for _, data := range []string{raw, base64.StdEncoding.EncodeToString([]byte(raw)), base64.RawURLEncoding.EncodeToString([]byte(raw))} {
		nodes, skip, err := ParseNodes([]byte(data), true, 256)
		if err != nil || len(nodes) != 1 || skip[Invalid] != 1 || skip[Duplicate] != 1 || skip.Total() != 2 || nodes[0].Name != "测试" || nodes[0].Fingerprint != "chrome" {
			t.Fatalf("parse: %d %v %v", len(nodes), skip, err)
		}
	}
	for _, replace := range [][2]string{{"sid=abcd", "sid=a"}, {"tcp", "grpc"}, {"tcp", "xhttp"}, {"reality", "none"}, {"pbk=", "pk="}, {":443", ":99999"}, {"#", "&flow=other#"}, {"encryption=none", "encryption=other"}} {
		if _, _, e := ParseNodes([]byte(strings.Replace(example(), replace[0], replace[1], 1)), true, 256); e == nil {
			t.Fatal(replace)
		}
	}
	if _, _, e := ParseNodes(make([]byte, MaxBytes+1), true, 256); e != ErrSize {
		t.Fatal("bound")
	}
	for _, s := range []string{"127.0.0.1", "169.254.169.254", "::1", "::ffff:192.168.8.1", "10.8.0.1", "100.64.0.20", "fd00::1"} {
		if public(netip.MustParseAddr(s)) {
			t.Fatal("private URL", s)
		}
	}
	if _, e := (Route{Mode: "direct", Limit: 1}).Get("http://example.org", 4096); e != ErrURL {
		t.Fatal("accepted http")
	}
}

// onBoth runs a test as on the E750 and as on the other routers.
func onBoth(t *testing.T, fn func(t *testing.T)) {
	defer func(full bool) { Full = full }(Full)
	for _, full := range []bool{false, true} {
		Full = full
		t.Run(fmt.Sprintf("full=%t", full), fn)
	}
}

// assets returns a folder with the rule files that go into the package.
func assets(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, source := range map[string]string{"geoip.dat": "geoip.dat", "geosite.dat": map[bool]string{false: "geosite.dat", true: "geosite-full.dat"}[Full]} {
		path, err := filepath.Abs("../../rules/" + source)
		if err != nil || os.Symlink(path, dir+"/"+name) != nil {
			t.Fatal("rules")
		}
	}
	return dir
}

// accept lets the real core read a config, if XRAY_TEST names one.
func accept(t *testing.T, cfg M) {
	t.Helper()
	bin := os.Getenv("XRAY_TEST")
	if bin == "" {
		return
	}
	b, _ := json.Marshal(cfg)
	f := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(f, b, 0600); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(bin, "run", "-test", "-config", f)
	c.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+assets(t))
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%s\n%s", b, out)
	}
}

func TestModes(t *testing.T) { onBoth(t, testModes) }
func testModes(t *testing.T) {
	n, _ := parse(example())
	for _, mode := range []string{"custom", "split", "global"} {
		for _, udp := range []bool{false, true} {
			s := Defaults()
			s.Selected = n.ID
			s.Mode = mode
			s.UDP = udp
			s.QUIC = udp
			s.Proxy = "one.example.org"
			s.Direct = "two.example.org"
			cfg, e := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
			if e != nil {
				t.Fatal(e)
			}
			b, _ := json.Marshal(cfg)
			for name, wanted := range map[string]bool{"geosite:cn": mode == "split", "geoip:cn": mode == "split", "domain:one.example.org": mode == "custom" || (Full && mode == "split"), "xtls-rprx-vision-udp443": udp, "tproxy": udp, "local-dns": true, "foreign-dns": true, "tcp://1.1.1.1": true, "mux": false} {
				if bytes.Contains(b, []byte(name)) != wanted {
					t.Fatal(mode, name)
				}
			}
			accept(t, cfg)
		}
	}
	if Defaults().QUIC {
		t.Fatal("QUIC must start blocked")
	}
	tcp := Defaults()
	tcp.Selected, tcp.DNSTCP = n.ID, true
	cfg, err := Config(Profile{Node: n, Settings: tcp}, "192.168.8.1", Servers{}, "")
	if err != nil {
		t.Fatal(err)
	}
	// Other UDP stays proxied. No resolver is left that could wait for UDP.
	b, _ := json.Marshal(cfg)
	for name, wanted := range map[string]bool{"\"tag\":\"check-dns\"": false, "tproxy": true, "proxy-udp": true, "proxy-dns": false, "tcp://1.1.1.1": true} {
		if bytes.Contains(b, []byte(name)) != wanted {
			t.Fatal("TCP only", name)
		}
	}
	// Same condition as overview() in ui/app.js, which hides the proxy resolver.
	for _, c := range []struct{ mode, fallback, proxy, want string }{
		{"custom", "direct", "", "off"}, {"custom", "direct", " \n ", "off"}, {"custom", "direct", "one.example.org", "udp"},
		{"custom", "proxy", "", "udp"}, {"split", "direct", "", "udp"}, {"global", "direct", "", "udp"},
	} {
		s := Defaults()
		s.Selected, s.Mode, s.Default, s.Proxy = n.ID, c.mode, c.fallback, c.proxy
		cfg, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil || s.ProxyDNS() != c.want {
			t.Fatal(c, s.ProxyDNS(), err)
		}
		b, _ := json.Marshal(cfg)
		if used := c.want != "off"; bytes.Contains(b, []byte(`"tag":"check-dns"`)) != used || bytes.Contains(b, []byte("tcp://1.1.1.1")) != used {
			t.Fatal("resolver or probe does not match", c)
		}
	}
	bad := Defaults()
	bad.Proxy = "bad.test;touch /tmp/foo"
	if bad.Valid() {
		t.Fatal("invalid domain")
	}
}

func TestProxyDNSOrder(t *testing.T) { onBoth(t, testProxyDNSOrder) }
func testProxyDNSOrder(t *testing.T) {
	n, _ := parse(example())
	for _, mode := range []string{"custom", "split", "global"} {
		s := Defaults()
		s.Selected, s.Mode, s.Proxy = n.ID, mode, "one.example.org"
		c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil {
			t.Fatal(err)
		}
		servers := c["dns"].(M)["servers"].([]M)
		pairs := 0
		for i, v := range servers {
			// A lost packet to the local resolver is sent once more, too.
			if v["address"] == s.Local && v["finalQuery"] == nil {
				next := servers[i+1]
				if v["timeoutMs"] != 2000 || next["address"] != s.Local || next["finalQuery"] != true || next["timeoutMs"] != nil || len2(v["domains"]) != len2(next["domains"]) {
					t.Fatal(mode, v, next)
				}
			} else if v["address"] == s.Local && (i == 0 || servers[i-1]["address"] != s.Local) {
				t.Fatal("a single local resolver", mode, v)
			}
			if v["address"] != s.Remote {
				continue
			}
			// UDP first and not final, then the same domains over TCP.
			next := servers[i+1]
			if v["finalQuery"] != nil || v["timeoutMs"] != 2000 || next["address"] != "tcp://"+s.Remote || next["finalQuery"] != true ||
				v["tag"] != "foreign-dns" || next["tag"] != "foreign-dns" || len2(v["domains"]) != len2(next["domains"]) {
				t.Fatal(mode, v, next)
			}
			pairs++
		}
		extra := 0
		if Full && mode == "split" {
			extra = 1
		}
		if want := map[string]int{"custom": 2, "split": 1, "global": 1}[mode] + extra; pairs != want {
			t.Fatal(mode, pairs)
		}
		rules := 0
		for _, r := range c["routing"].(M)["rules"].([]M) {
			if len2(r["domain"]) > 0 {
				rules++
			}
		}
		// The proxied domains of custom mode have one rule for UDP and one for the rest.
		if want := map[string]int{"custom": 2, "split": 1}[mode] + 2*extra; rules != want {
			t.Fatal("domain routed twice", mode, rules)
		}
	}
}

// With failover, every rule that leads to a node asks a balancer, and nothing else changes.
func TestSwitchable(t *testing.T) {
	n, _ := parse(example())
	for _, udp := range []bool{false, true} {
		s := Defaults()
		s.Selected, s.UDP, s.IPv6, s.Proxy = n.ID, udp, "proxy", "one.example.org"
		p := Profile{Node: n, Settings: s}
		build := func() M {
			c, err := Config(p, "192.168.8.1", Servers{}, "/tmp/relay")
			if err != nil {
				t.Fatal(err)
			}
			AddIPv6(c, s, "br-lan", "dual")
			return c
		}
		plain, c := build(), build()
		Switchable(c)
		tags, balancers := map[string]bool{}, map[string]string{}
		for _, out := range c["outbounds"].([]M) {
			tags[out["tag"].(string)] = true
		}
		for _, b := range c["routing"].(M)["balancers"].([]M) {
			balancers[b["tag"].(string)] = b["selector"].([]string)[0]
		}
		rules := c["routing"].(M)["rules"].([]M)
		for i, old := range plain["routing"].(M)["rules"].([]M) {
			to := old["outboundTag"].(string)
			if !strings.HasPrefix(to, "proxy") {
				if rules[i]["outboundTag"] != to || !tags[to] {
					t.Fatal(rules[i])
				}
				continue
			}
			if rules[i]["outboundTag"] != nil || rules[i]["balancerTag"] != to || !tags[balancers[to]+"1"] {
				t.Fatal(udp, rules[i], balancers)
			}
		}
		// Selectors are prefixes. None may match an outbound of another balancer.
		for a, prefix := range balancers {
			for tag := range tags {
				if strings.HasPrefix(tag, prefix) != (tag == a+"@1") {
					t.Fatal(a, tag)
				}
			}
		}
		added, targets := p.Replacement()
		if len(added) != len(balancers) || len(targets) != len(balancers) || len(balancers) != map[bool]int{false: 1, true: 3}[udp] {
			t.Fatal(udp, len(added), targets, balancers)
		}
		for _, out := range added {
			if tag := out["tag"].(string); tags[tag] || targets[strings.TrimSuffix(tag, "@2")] != tag {
				t.Fatal(tag, targets)
			}
		}
		accept(t, c)
	}
}

func len2(v any) int { list, _ := v.([]string); return len(list) }

func TestFingerprints(t *testing.T) {
	for name, want := range map[string]string{"chrome": "chrome", "safari": "safari", "firefox": "firefox", "ios": "ios", "edge": "edge", "qq": "qq",
		"android": "chrome", "360": "chrome", "random": "chrome", "randomized": "chrome"} {
		n, ok := parse(strings.Replace(example(), "?", "?fp="+name+"&", 1))
		if !ok || n.Fingerprint != name {
			t.Fatal("subscription value changed", name, n.Fingerprint)
		}
		s := Defaults()
		s.Selected = n.ID
		c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(c)
		if !bytes.Contains(b, []byte(`"fingerprint":"`+want+`"`)) {
			t.Fatal(name, "did not connect as", want)
		}
	}
}

func TestRanges(t *testing.T) {
	msg := func(num byte, body ...byte) []byte { return append([]byte{num<<3 | 2, byte(len(body))}, body...) }
	cidr := func(bits byte, ip ...byte) []byte { return msg(2, append(msg(1, ip...), 2<<3, bits)...) }
	entry := func(code string, parts ...[]byte) []byte {
		return msg(1, append(msg(1, []byte(code)...), bytes.Join(parts, nil)...)...)
	}
	show := func(list []Range) string {
		var out []string
		for _, r := range list {
			out = append(out, r.From.String()+"-"+r.To.String())
		}
		return strings.Join(out, " ")
	}
	file := slices.Concat(entry("US", cidr(8, 9, 0, 0, 0)),
		entry("CN", cidr(24, 1, 0, 3, 0), cidr(23, 1, 0, 1, 9), cidr(25, 1, 0, 3, 128), cidr(16, 7, 7, 0, 0), cidr(24, 7, 7, 1, 0), cidr(32, 5, 5, 5, 5), cidr(4, 240, 0, 0, 0), cidr(32, make([]byte, 16)...)),
		entry("cn", cidr(8, 8, 0, 0, 0)))
	list, err := Ranges(file, "cn")
	if got := show(list); err != nil || got != "1.0.0.0-1.0.1.255 1.0.3.0-1.0.3.255 5.5.5.5-5.5.5.5 7.7.0.0-7.7.255.255 240.0.0.0-255.255.255.255" {
		t.Fatal(got, err)
	}
	for name, bad := range map[string][]byte{"missing": entry("US", cidr(8, 9, 0, 0, 0)), "inverse": entry("CN", cidr(8, 9, 0, 0, 0), []byte{3 << 3, 1}),
		"prefix": entry("CN", cidr(33, 9, 0, 0, 0)), "cut": file[:len(file)-3], "empty": nil} {
		if _, err := Ranges(bad, "cn"); err == nil {
			t.Fatal("accepted", name)
		}
	}
	bundled, err := os.ReadFile("../../rules/geoip.dat")
	if err != nil {
		t.Fatal(err)
	}
	if list, err = Ranges(bundled, "cn"); err != nil || len(list) < 1000 {
		t.Fatal(len(list), err)
	}
	in := func(ip string) bool {
		a := netip.MustParseAddr(ip)
		return slices.ContainsFunc(list, func(r Range) bool { return r.From.Compare(a) <= 0 && a.Compare(r.To) <= 0 })
	}
	for ip, want := range map[string]bool{"223.5.5.5": true, "114.114.114.114": true, "1.1.1.1": false, "8.8.8.8": false} {
		if in(ip) != want {
			t.Fatal(ip)
		}
	}
}

// The first matching rule decides, as in Xray. Domain rules are skipped here.
func outboundFor(c M, inbound, network string) (tag string, out M) {
	for _, r := range c["routing"].(M)["rules"].([]M) {
		tags, tagged := r["inboundTag"].([]string)
		nets, _ := r["network"].(string)
		if r["domain"] != nil || r["ip"] != nil || (tagged && !slices.Contains(tags, inbound)) || (nets != "" && !slices.Contains(strings.Split(nets, ","), network)) {
			continue
		}
		tag = r["outboundTag"].(string)
		break
	}
	for _, o := range c["outbounds"].([]M) {
		if o["tag"] == tag {
			return tag, o
		}
	}
	return tag, nil
}

func TestOutbounds(t *testing.T) {
	n, _ := parse(example())
	for name, c := range map[string]struct {
		set  func(*Settings)
		want map[string]string
	}{
		"default":     {func(*Settings) {}, map[string]string{"clients tcp": "proxy", "udp udp": "proxy-udp", "foreign-dns udp": "proxy-dns", "foreign-dns tcp": "proxy-dns", "check-dns udp": "proxy-dns", "check tcp": "proxy", "local-dns udp": "direct", "resolver udp": "dns"}},
		"tcp dns":     {func(s *Settings) { s.DNSTCP = true }, map[string]string{"clients tcp": "proxy", "udp udp": "proxy-udp", "foreign-dns tcp": "proxy"}},
		"udp off":     {func(s *Settings) { s.UDP = false }, map[string]string{"clients tcp": "proxy", "foreign-dns tcp": "proxy", "check tcp": "proxy"}},
		"all direct":  {func(s *Settings) { s.Mode, s.Default = "custom", "direct" }, map[string]string{"clients tcp": "direct", "udp udp": "direct", "check tcp": "proxy"}},
		"custom node": {func(s *Settings) { s.Mode = "custom" }, map[string]string{"clients tcp": "proxy", "udp udp": "proxy-udp", "foreign-dns udp": "proxy-dns"}},
	} {
		s := Defaults()
		s.Selected = n.ID
		c.set(&s)
		cfg, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil {
			t.Fatal(err)
		}
		for from, want := range c.want {
			f := strings.Fields(from)
			tag, out := outboundFor(cfg, f[0], f[1])
			if tag != want || out == nil {
				t.Fatal(name, from, tag, out)
			}
			// Only UDP and DNS connections may be cut off early. None is multiplexed.
			stream, _ := out["streamSettings"].(M)
			sock, _ := stream["sockopt"].(M)
			if timeout := map[string]any{"proxy-udp": 10000, "proxy-dns": 5000}[tag]; sock["tcpUserTimeout"] != timeout || out["mux"] != nil {
				t.Fatal(name, tag, sock, out["mux"])
			}
		}
	}
}

// Every node gets a socket of its own that leads to it and nowhere else.
func TestProbeConfig(t *testing.T) {
	var nodes []Node
	for i := range 3 {
		n, ok := parse(example())
		if !ok {
			t.Fatal("fixture")
		}
		n.Host = fmt.Sprintf("node%d.example.org", i)
		nodes = append(nodes, n)
	}
	dir := t.TempDir()
	b, _ := json.Marshal(ProbeConfig(nodes, dir))
	var c struct {
		Inbounds []struct {
			Tag, Listen string
			Settings    struct{ Address string }
		}
		Outbounds []struct {
			Tag      string
			Settings struct{ Address string }
		}
		Routing struct {
			Rules []struct {
				InboundTag  []string
				OutboundTag string
			}
		}
	}
	if json.Unmarshal(b, &c) != nil || len(c.Inbounds) != 3 || len(c.Outbounds) != 3 || len(c.Routing.Rules) != 3 {
		t.Fatal(string(b))
	}
	for i := range nodes {
		tag, rule := strconv.Itoa(i), c.Routing.Rules[i]
		if c.Inbounds[i].Tag != tag || c.Inbounds[i].Listen != dir+"/"+tag || c.Inbounds[i].Settings.Address != "www.google.com" || c.Outbounds[i].Tag != tag ||
			c.Outbounds[i].Settings.Address != nodes[i].Host || rule.InboundTag[0] != tag || rule.OutboundTag != tag {
			t.Fatal(i, string(b))
		}
	}
	accept(t, ProbeConfig(nodes, dir))
}

// Xray crashes on a path that it cannot parse. Subscriptions may contain one.
func TestSpider(t *testing.T) {
	for raw, want := range map[string]string{"%2Fa%3Fb%3D1": "/a?b=1", "%2F%25zz": "/", "%2F%25zz%3Fp%3D1": "/", "": "/"} {
		n, ok := parse(strings.Replace(example(), "spx=%2F", "spx="+raw, 1))
		if !ok {
			t.Fatal(raw)
		}
		s := Defaults()
		s.Selected = n.ID
		c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil {
			t.Fatal(err)
		}
		got := c["outbounds"].([]M)[0]["streamSettings"].(M)["realitySettings"].(M)["spiderX"]
		if got != want {
			t.Fatal(raw, got)
		}
		accept(t, c)
		accept(t, ProbeConfig([]Node{n}, t.TempDir()))
	}
}

func TestQUICRule(t *testing.T) {
	defer func(full bool) { Full = full }(Full)
	for _, c := range []struct {
		mode        string
		quic, udp   bool
		full, small string
	}{
		{"split", false, true, "direct", "false"}, {"split", false, false, "direct", "false"}, {"split", true, false, "direct", "false"},
		{"split", true, true, "true", "true"}, {"global", false, true, "false", "false"}, {"custom", false, true, "false", "false"},
	} {
		s := Settings{Mode: c.mode, Default: "proxy", QUIC: c.quic, UDP: c.udp}
		for full, want := range map[bool]string{true: c.full, false: c.small} {
			if Full = full; s.QUICRule() != want {
				t.Fatal(c, full, s.QUICRule())
			}
		}
	}
}

func TestAllowsQUIC(t *testing.T) {
	for _, c := range []struct {
		mode, fallback  string
		quic, udp, want bool
	}{
		{"split", "direct", true, true, true}, {"split", "direct", false, true, false}, {"global", "proxy", true, false, false},
		{"custom", "proxy", true, false, false}, {"custom", "direct", true, false, true},
	} {
		if s := (Settings{Mode: c.mode, Default: c.fallback, QUIC: c.quic, UDP: c.udp}); s.AllowsQUIC() != c.want {
			t.Fatal(c)
		}
	}
}
