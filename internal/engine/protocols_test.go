package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

const (
	testUser = "00000000-0000-4000-8000-000000000001"
	testKey  = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE"
	testPin  = "0101010101010101010101010101010101010101010101010101010101010101"
	testEnc  = "mlkem768x25519plus.native.0rtt." + testKey
)

func vmessLink(changes M) string {
	m := M{"v": "2", "ps": "名称", "add": "edge.example.org", "port": "443", "id": testUser, "aid": "0", "net": "tcp", "type": "none", "host": "", "path": "", "tls": ""}
	for k, v := range changes {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return "vmess://" + base64.StdEncoding.EncodeToString(b)
}

func ssLink(user string) string {
	return "ss://" + base64.RawURLEncoding.EncodeToString([]byte(user)) + "@edge.example.org:8388#%E5%90%8D%E7%A7%B0"
}

var (
	vless   = "vless://" + testUser + "@edge.example.org:443?"
	reality = "&security=reality&sni=example.org&sid=ab&pbk=" + testKey
	key16   = base64.StdEncoding.EncodeToString(make([]byte, 16))
	key32   = base64.StdEncoding.EncodeToString(make([]byte, 32))
)

// good lists links as the panels write them, and what Q Lite calls them.
var good = []struct {
	link, name string
	lite       bool
}{
	{vless + "type=tcp&flow=xtls-rprx-vision" + reality, "VLESS · REALITY · Vision", true},
	{vless + "mode=multi&security=tls&encryption=none&type=tcp&flow=xtls-rprx-vision&fp=chrome&sni=example.org", "VLESS · TLS · Vision", true},
	{vless + "type=tcp&flow=xtls-rprx-vision&encryption=" + testEnc, "VLESS · Encryption · Vision", true},
	{vless + "type=tcp&flow=xtls-rprx-vision-udp443&encryption=mlkem768x25519plus.random.1rtt.100-111-1111.75-0-111.50-0-3333." + testKey + reality, "VLESS · REALITY · Encryption · Vision", false},
	{vless + "type=tcp&flow=" + reality, "VLESS · REALITY", false},
	{vless + "type=xhttp&path=%2Fx&host=edge.example.org&mode=auto&extra=%7B%22xPaddingBytes%22%3A%22100-1000%22%2C%22noGRPCHeader%22%3Atrue%2C%22xmux%22%3A%7B%22maxConcurrency%22%3A%2216-32%22%7D%7D" + reality, "VLESS · REALITY · XHTTP", false},
	{vless + "type=ws&path=%2Fw%3Fed%3D2048&host=cdn.example.org&security=tls&alpn=h2%2Chttp%2F1.1&pcs=" + testPin + "," + strings.Replace(testPin, "01", "02", 1), "VLESS · TLS · WebSocket", false},
	{vless + "type=httpupgrade&path=%2Fu&host=cdn.example.org&security=tls&sni=example.org", "VLESS · TLS · HTTPUpgrade", false},
	{"trojan://p%3Aw@edge.example.org:443?allowInsecure=0&peer=example.org&sni=example.org#x", "Trojan · TLS", false},
	{"trojan://secret@edge.example.org:443?type=ws&path=%2Ft&host=example.org#x", "Trojan · TLS · WebSocket", false},
	{"trojan://secret@edge.example.org:443?type=tcp" + reality, "Trojan · REALITY", false},
	{ssLink("chacha20-ietf-poly1305:secret"), "Shadowsocks · chacha20-ietf-poly1305", true},
	{"ss://chacha20-poly1305:s%40cret@203.0.113.9:8388/?plugin=#x", "Shadowsocks · chacha20-ietf-poly1305", true},
	{"ss://" + base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:a@b/c%d@[2001:db8::1]:8388")) + "#x", "Shadowsocks · chacha20-ietf-poly1305", true},
	{ssLink("2022-blake3-chacha20-poly1305:" + key32), "Shadowsocks · 2022-blake3-chacha20-poly1305", true},
	{ssLink("aes-128-gcm:secret"), "Shadowsocks · aes-128-gcm", false},
	{ssLink("2022-blake3-aes-128-gcm:" + key16 + ":" + key16), "Shadowsocks · 2022-blake3-aes-128-gcm", false},
	{ssLink("2022-blake3-aes-256-gcm:" + key32), "Shadowsocks · 2022-blake3-aes-256-gcm", false},
	{vmessLink(nil), "VMess", true},
	{vmessLink(M{"net": "ws", "path": "/v"}), "VMess · WebSocket", true},
	{vless + "type=tcp&encryption=" + testEnc, "VLESS · Encryption", true},
	{vmessLink(M{"port": 443, "aid": 0, "net": "ws", "type": "ws", "path": "/v", "host": "cdn.example.org", "tls": "tls", "sni": "example.org", "fp": "chrome"}), "VMess · TLS · WebSocket", false},
	{vmessLink(M{"net": "xhttp", "type": "xhttp", "path": "/v", "tls": "tls", "mode": "auto", "extra": nil}), "VMess · TLS · XHTTP", false},
	{"hysteria2://secret@edge.example.org:443?insecure=0&sni=example.org#x", "Hysteria2", false},
	{"hy2://user:pa%20ss@edge.example.org:443,5000-6000/?obfs=salamander&obfs-password=cry_me_a_r1ver&pinSHA256=" + strings.ToUpper(testPin) + "&insecure=1#x", "Hysteria2", false},
	{"hysteria2://secret@edge.example.org:443?insecure=0&mport=20000-30000", "Hysteria2", false},
}

func TestProtocols(t *testing.T) { onBoth(t, testProtocols) }
func testProtocols(t *testing.T) {
	ids := map[string]bool{}
	var probe []Node
	for _, c := range good {
		n, why := parseLink(c.link)
		if !c.lite && !Full {
			if why != TooSlow {
				t.Fatal(c.link, why)
			}
			continue
		}
		if why != "" || n.Protocol() != c.name || ids[n.ID] || n.Name == "" || strings.Contains(n.Name, testUser) {
			t.Fatal(c.link, why, n.Protocol(), n)
		}
		ids[n.ID] = true
		probe = append(probe, n)
		// What is saved comes back the same.
		b, _ := json.Marshal(n)
		var back Node
		if json.Unmarshal(b, &back) != nil || back != n || n.Renamed(n.Name) != n {
			t.Fatal(string(b), back)
		}
		if n.Classic() == strings.Contains(string(b), "Security") && n.Classic() {
			t.Fatal("a classic node has new fields", string(b))
		}
		for _, udp := range []bool{false, true} {
			s := Defaults()
			s.Selected, s.UDP, s.QUIC = n.ID, udp, udp
			cfg, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(cfg)
			if strings.Contains(string(b), "xtls-rprx-vision") != n.Vision() {
				t.Fatal(c.link, "flow")
			}
			accept(t, cfg)
		}
	}
	accept(t, ProbeConfig(probe, "/tmp"))
}

// The ID is what the settings refer to. It must never change for saved nodes.
func TestClassicID(t *testing.T) {
	n, ok := parse(example())
	if !ok || !n.Classic() || n.ID != "9e71a5ce7bd17a3dbb97f477" {
		t.Fatal(n.ID)
	}
	b, _ := json.Marshal(n)
	if want := `{"ID":"9e71a5ce7bd17a3dbb97f477","Name":"测试","Host":"edge.example.org","UUID":"` + testUser + `","Key":"` + testKey + `","SNI":"example.org","ShortID":"abcd","Fingerprint":"chrome","Spider":"/","Port":443}`; string(b) != want {
		t.Fatal(string(b))
	}
}

func TestSkipped(t *testing.T) {
	tls := vless + "security=tls&sni=example.org&"
	xhttp := func(extra string) string {
		return vless + "type=xhttp" + reality + "&extra=" + url.QueryEscape(extra)
	}
	for _, c := range []struct{ link, why string }{
		// These would not notice somebody in the middle, or have no encryption.
		{tls + "allowInsecure=1", Insecure}, {tls + "insecure=true", Insecure}, {vless + "type=tcp", Insecure}, {vless + "security=none&type=ws", Insecure},
		{"trojan://secret@edge.example.org:443?allowInsecure=1", Insecure}, {"trojan://secret@edge.example.org:443?security=none", Insecure},
		{"hysteria2://secret@edge.example.org:443?insecure=1", Insecure}, {ssLink("none:x"), Insecure}, {vmessLink(M{"tls": "tls", "allowInsecure": true}), Insecure},
		// Options that would be ignored silently.
		{vless + "type=grpc" + reality, Unsupported}, {vless + "type=tcp&headerType=http" + reality, Unsupported}, {vless + "type=xhttp&flow=xtls-rprx-vision" + reality, Unsupported},
		{vless + "flow=xtls-rprx-direct" + reality, Unsupported}, {tls + "ech=AAAA", Unsupported}, {tls + "vcn=example.org", Unsupported}, {tls + "fm=%7B%22tcp%22%3A%5B%5D%7D", Unsupported}, {"trojan://secret@edge.example.org:443?flow=xtls-rprx-vision", Unsupported}, {"trojan://secret@edge.example.org:443?fm=%7B%22a%22%3A1%7D", Unsupported}, {"hysteria2://secret@edge.example.org:443?fm=%7B%22a%22%3A1%7D", Unsupported},
		{"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:x")) + "@edge.example.org:8388/?plugin=obfs-local%3Bobfs%3Dhttp", Unsupported}, {ssLink("aes-256-cfb:x"), Unsupported}, {strings.Replace(ssLink("aes-128-gcm:x"), "#", "?type=ws&security=tls#", 1), Unsupported}, {strings.Replace(ssLink("aes-128-gcm:x"), "#", "?type=grpc#", 1), Unsupported}, {strings.Replace(ssLink("aes-128-gcm:x"), "#", "?fm=%7B%22tcp%22%3A1%7D#", 1), Unsupported}, {ssLink("2022-blake3-chacha20-poly1305:" + key32 + ":" + key32), Unsupported},
		{vmessLink(M{"aid": "64"}), Unsupported}, {vmessLink(M{"vcn": "example.org", "tls": "tls"}), Unsupported}, {vmessLink(M{"fm": M{"tcp": 1}}), Unsupported}, {vmessLink(M{"net": "xhttp", "extra": M{"downloadSettings": M{"address": "x"}}}), Unsupported}, {vmessLink(M{"net": "xhttp", "headers": M{"a": "b"}}), Unsupported}, {vmessLink(M{"net": "xhttp", "extra": M{}, "downloadSettings": M{"address": "x"}}), Unsupported}, {vmessLink(M{"net": "xhttp", "extra": "null", "headers": M{"a": "b"}}), Unsupported}, {vmessLink(M{"net": "kcp"}), Unsupported}, {vmessLink(M{"type": "http"}), Unsupported},
		{"hysteria2://secret@edge.example.org:443?obfs=other", Unsupported}, {"tuic://x:y@edge.example.org:443", Unsupported}, {"anytls://x@edge.example.org:443", Unsupported}, {"hysteria://edge.example.org:443?auth=x", Unsupported},
		// Settings that lead elsewhere.
		{xhttp(`{"downloadSettings":{"address":"192.168.8.1"}}`), Unsupported}, {xhttp(`{"xmux":{"other":1}}`), Unsupported}, {xhttp(`{"headers":{"a":"b"}}`), Unsupported},
		{xhttp(`{"xPaddingBytes":"many"}`), Invalid}, {xhttp(`{"noGRPCHeader":"yes"}`), Invalid}, {xhttp(`[]`), Invalid}, {vless + "type=xhttp&mode=other" + reality, Invalid},
		{tls + "type=ws&host=a%20b", Invalid}, {tls + "type=ws&path=%0A", Invalid}, {vless + "encryption=other" + reality, Invalid}, {vless + "encryption=mlkem768x25519plus.native.0rtt.AAAA", Invalid},
		{tls + "alpn=spdy", Invalid}, {tls + "pcs=1234", Invalid}, {tls + "pcs=" + testPin + ",12", Invalid}, {tls + "fp=netscape", Invalid}, {tls + "sni=a&sni=b", Invalid},
		{tls + "sni=a%20b", Invalid}, {"trojan://@edge.example.org:443", Invalid}, {"trojan://secret@edge.example.org", Invalid},
		{"ss://!!!@edge.example.org:1", Invalid}, {"ss://", Invalid}, {ssLink("2022-blake3-aes-128-gcm:short"), Invalid}, {ssLink("aes-128-gcm:"), Invalid},
		{"vmess://e30=", Invalid}, {"vmess://", Invalid}, {vmessLink(M{"id": "x"}), Invalid}, {vmessLink(M{"port": 70000}), Invalid},
		{"hysteria2://", Invalid}, {"hysteria2://s@a b", Invalid}, {"hysteria2://s@edge.example.org:443?mport=9-1", Invalid}, {"hysteria2://s@edge.example.org:443,99999", Invalid}, {"hysteria2://s@edge.example.org:443?mport=1-2-3", Invalid}, {"hysteria2://s@edge.example.org:443?obfs=salamander", Invalid},
		{"nonsense", Invalid}, {"file:///etc/passwd", Invalid},
	} {
		if n, why := parseLink(c.link); why != c.why || n != (Node{}) {
			t.Errorf("%s: %q, not %q", c.link, why, c.why)
		}
	}
	// The page shows why nothing could be imported.
	defer func() { Full = true }()
	Full = false
	_, _, err := ParseNodes([]byte(ssLink("aes-128-gcm:x")+"\n"+tls+"insecure=1"), true, 256)
	if none, ok := err.(NoNodes); !ok || fmt.Sprint(none.Skipped) != "map[insecure:1 slow:1]" {
		t.Fatal(err)
	}
}

// Nodes of the kind that earlier versions know come first when there is no space.
func TestRoom(t *testing.T) {
	var links []string
	for i := range 250 {
		links = append(links, strings.Replace(ssLink("chacha20-ietf-poly1305:secret"), "8388", fmt.Sprint(i+1), 1))
	}
	for i := range 20 {
		links = append(links, strings.Replace(example(), "443", fmt.Sprint(i+1), 1))
	}
	for room, others := range map[int]int{512: 236, 256: 236, 30: 10, 20: 0, 5: 0} {
		nodes, skipped, err := ParseNodes([]byte(strings.Join(links, "\n")), true, room)
		if err != nil || len(nodes) != 20+others || skipped[OverLimit] != 250-others || !nodes[len(nodes)-1].Classic() {
			t.Fatal(room, len(nodes), skipped, err)
		}
	}
}

// A subscription cannot make this router send requests of its choice into the LAN. The
// owner can still use a server there.
func TestPrivateServers(t *testing.T) {
	for _, host := range []string{"192.168.8.1", "127.0.0.1", "10.0.0.1", "169.254.1.1", "[::1]", "[fe80::1]", "[fd00::1]", "[::ffff:192.168.8.1]", "router.lan", "nas.local", "nas.home.arpa", "127.1", "0x7f.0.0.1"} {
		link := "vless://" + testUser + "@" + host + ":80?type=ws&path=%2Frelay%3Fturn%3Don&encryption=" + testEnc
		if _, skipped, err := ParseNodes([]byte(link), true, 256); err == nil || skipped[Unsupported] != 1 {
			t.Fatal(host, skipped)
		}
		if nodes, _, err := ParseNodes([]byte(link), false, 256); err != nil || len(nodes) != 1 {
			t.Fatal(host, err)
		}
	}
}

func TestPublicNames(t *testing.T) {
	for _, host := range []string{"1.0.0.2.ip6.arpa", "home.example.org", "example.xn--p1ai", "lan.example.de"} {
		if _, skipped, err := ParseNodes([]byte("vless://"+testUser+"@"+host+":443?type=ws&encryption="+testEnc), true, 256); err != nil {
			t.Fatal(host, skipped)
		}
	}
}

// Links that the core once refused, or that take a lot of memory. It must start with
// everything that Q Lite accepts, because a subscription may change at any time.
func TestCoreAccepts(t *testing.T) {
	xhttp := func(extra string) string {
		return vless + "type=xhttp" + reality + "&extra=" + url.QueryEscape(extra)
	}
	encryption := func(padding string) string {
		return vless + "flow=xtls-rprx-vision&encryption=mlkem768x25519plus.native.0rtt." + padding + "." + testKey
	}
	big := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{255}, 1184))
	hysteria := func(port, more string) string {
		return "hysteria2://secret@edge.example.org:" + port + "?sni=example.org" + more
	}
	var nodes []Node
	for _, c := range []struct{ link, why string }{
		{vless + "type=ws" + reality, Unsupported}, {vless + "type=httpupgrade" + reality, Unsupported}, {"trojan://secret@edge.example.org:443?type=ws" + reality, Unsupported},
		{xhttp(`{"xmux":{"maxConcurrency":"16-32","maxConnections":"4"}}`), Invalid}, {xhttp(`{"xmux":{"maxConcurrency":"16-32","maxConnections":0}}`), ""},
		{xhttp(`{"xmux":{"hKeepAlivePeriod":"30"}}`), ""}, {xhttp(`{"xmux":{"hKeepAlivePeriod":-1}}`), ""}, {xhttp(`{"xmux":{"hKeepAlivePeriod":"10-30"}}`), Invalid},
		{xhttp(`{"xmux":{"maxConcurrency":"32-16","cMaxReuseTimes":"64-128","hMaxRequestTimes":600,"hMaxReusableSecs":"1800-3000"}}`), ""}, {xhttp(`{"xmux":{}}`), ""},
		{xhttp(`{"xPaddingBytes":"0-100"}`), Invalid}, {xhttp(`{"scMaxEachPostBytes":"0-100"}`), Invalid}, {xhttp(`{"xPaddingBytes":0,"scMaxEachPostBytes":"0"}`), ""},
		{xhttp(`{"xPaddingBytes":"999999999"}`), Invalid}, {xhttp(`{"xPaddingBytes":"1-65536"}`), ""}, {xhttp(`{"scMaxEachPostBytes":999999999}`), Invalid}, {xhttp(`{"scMaxEachPostBytes":"500000-10000000"}`), ""}, {xhttp(`{"uplinkHTTPMethod":"POST","sessionIDPlacement":"path"}`), ""}, {xhttp(`{"uplinkHTTPMethod":"GET"}`), Unsupported}, {xhttp(`{"headers":{"a":"b"}}`), Unsupported}, {xhttp(`{"xPaddingBytes":-5}`), Invalid}, {xhttp(`{"xPaddingBytes":1.5}`), Invalid},
		{xhttp(`{"headers":{},"downloadSettings":null,"xPaddingObfsMode":false,"xPaddingKey":"","noSSEHeader":true}`), ""}, {xhttp(`{"xPaddingObfsMode":true}`), Unsupported},
		{encryption("0-0-0"), Invalid}, {encryption("100-99999-99999"), Invalid}, {encryption("100-35-35"), ""}, {encryption("100-111-1111.75-0-111.50-0-3333"), ""}, {encryption("100-60000-60000.1-1-1.100-6000-6000"), Invalid},
		{encryption("100-35-35.1-1"), Invalid}, {vless + "encryption=mlkem768x25519plus.native.0rtt." + big, Invalid}, {vless + "encryption=mlkem768x25519plus.native.0rtt." + testKey + ".100-35-35", Invalid},
		{hysteria("443", "&mport=00443,0005-006"), Invalid}, {hysteria("443", "&mport="+strings.Repeat("1-65535,", 31)+"1-65535"), Invalid}, {hysteria("443", "&mport=1-65535"), ""}, {hysteria("443", "&mport=5000:6000,7000"), ""},
		{"hysteria2://edge.example.org?sni=example.org", ""}, {"hysteria2://secret@edge.example.org/?insecure=0", ""}, {"hysteria2://secret@203.0.113.9:443/?insecure=1&pinSHA256=" + testPin, ""}, {"hysteria2://secret@[2001:db8::1]", ""},
		{vless + "security=tls&sni=203.0.113.9&allowInsecure=False", ""}, {vless + "type=ws&path=w%3Fed%3D2560&security=tls&sni=example.org", ""}, {vless + "type=xhttp&x_padding_bytes=100-1000" + reality, ""},
		{vmessLink(M{"scy": "none"}), ""}, {vmessLink(M{"scy": "zero"}), ""}, {vmessLink(M{"net": "xhttp", "type": "packet-up", "xPaddingBytes": "100-200", "extra": M{}}), ""},
	} {
		n, why := parseLink(c.link)
		if why != c.why {
			t.Errorf("%s: %q, not %q", c.link, why, c.why)
		}
		if why == "" {
			nodes = append(nodes, n)
		}
	}
	// None of them is ignored silently.
	for link, want := range map[string]string{
		vless + "type=xhttp&x_padding_bytes=100-1000" + reality:                                                 `"xPaddingBytes":"100-1000"`,
		vmessLink(M{"net": "xhttp", "type": "packet-up", "xPaddingBytes": "100-200"}):                           `"mode":"packet-up","path":"/","xPaddingBytes":"100-200"`,
		vmessLink(M{"net": "xhttp", "extra": "{}", "x_padding_bytes": "1-9"}):                                   `"xPaddingBytes":"1-9"`,
		vless + "type=xhttp&x_padding_bytes=1-9&extra=%7B%22noGRPCHeader%22%3Atrue%7D" + reality:                `"noGRPCHeader":true,"path":"/","xPaddingBytes":"1-9"`,
		xhttp(`{"scMaxEachPostBytes":"500000-10000000"}`):                                                       `"scMaxEachPostBytes":"500000-1000000"`,
		vmessLink(M{"net": "xhttp", "mode": "stream-up", "extra": M{"scMinPostsIntervalMs": "10-50"}}):          `"scMinPostsIntervalMs":"10-50"`,
		vless + "type=ws&path=w&security=tls&sni=example.org":                                                   `"path":"/w"`,
		vless + "type=xhttp" + reality + "&mode=stream-one&extra=" + url.QueryEscape(`{"mode":"x","path":"y"}`): `"mode":"stream-one","path":"/"`,
	} {
		n, why := parseLink(link)
		if b, _ := json.Marshal(n.outbound("x", "", 0)); why != "" || !strings.Contains(string(b), want) {
			t.Error(link, why, string(b))
		}
	}
	accept(t, ProbeConfig(nodes, "/tmp"))
}

func FuzzLinks(f *testing.F) {
	for _, c := range good {
		f.Add(c.link)
	}
	f.Fuzz(func(t *testing.T, link string) {
		n, why := parseLink(link)
		if (why == "") != (n != Node{}) {
			t.Fatal(why, n)
		}
		if why == "" {
			if _, err := json.Marshal(n.outbound("x", "xtls-rprx-vision", 1)); err != nil || n.Port < 1 || n.Port > 65535 || n.ID != n.Renamed(n.Name).ID {
				t.Fatal(n, err)
			}
		}
	})
}
