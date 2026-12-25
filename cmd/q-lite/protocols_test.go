package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"qlite/internal/engine"
)

// certificate returns one for example.com, as PEM, and its SHA-256.
func certificate(t *testing.T) (cert, key []string, pin string) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "example.com"}, DNSNames: []string{"example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := x509.MarshalPKCS8PrivateKey(private)
	lines := func(kind string, b []byte) []string {
		return strings.Split(strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: b}))), "\n")
	}
	return lines("CERTIFICATE", der), lines("PRIVATE KEY", b), fmt.Sprintf("%x", sha256.Sum256(der))
}

// echoes answers on TCP and UDP with what it gets, on the same port.
func echoes(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	u, err := net.ListenPacket("udp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { u.Close() })
	go func() {
		for b := make([]byte, 2048); ; {
			n, from, err := u.ReadFrom(b)
			if err != nil {
				return
			}
			u.WriteTo(b[:n], from)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// hopping opens UDP ports that all lead to one server, as a firewall does for Hysteria.
func hopping(t *testing.T, server string, count int) (ports []string) {
	t.Helper()
	var lock sync.Mutex
	// Where each client last came in, and its way to the server.
	type client struct {
		up   net.Conn
		via  net.PacketConn
		from net.Addr
	}
	clients := map[string]*client{}
	for range count {
		l, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		_, port, _ := net.SplitHostPort(l.LocalAddr().String())
		ports = append(ports, port)
		go func() {
			for b := make([]byte, 2048); ; {
				n, from, err := l.ReadFrom(b)
				if err != nil {
					return
				}
				lock.Lock()
				c := clients[from.String()]
				if c == nil {
					up, err := net.Dial("udp", server)
					if err != nil {
						lock.Unlock()
						return
					}
					c = &client{up: up, from: from}
					clients[from.String()] = c
					go func() {
						for b := make([]byte, 2048); ; {
							n, err := up.Read(b)
							if err != nil {
								return
							}
							lock.Lock()
							via := c.via
							lock.Unlock()
							via.WriteTo(b[:n], from)
						}
					}()
				}
				c.via = l
				lock.Unlock()
				c.up.Write(b[:n])
			}
		}()
	}
	return ports
}

// The page has no form for these, so only the name may change.
func TestRenameOtherProtocol(t *testing.T) {
	testState(t)
	m, err := change(Request{Action: "import", Group: "manual", Source: "ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:secret-password")) + "@node.example.org:8388#old\ntuic://x"})
	if err != nil || m["added"] != 1 || fmt.Sprint(m["skipped"]) != "map[unsupported:1]" {
		t.Fatal(m, err)
	}
	id := m["focus"].(string)
	m, err = change(Request{Action: "detail", ID: id})
	if err != nil || m["classic"] != false || m["protocol"] != "Shadowsocks · chacha20-ietf-poly1305" {
		t.Fatal(m, err)
	}
	before := m["node"].(engine.Node)
	var none engine.NoNodes
	if _, err = change(Request{Action: "import", Group: "manual", Source: "tuic://x\ntuic://y\nss://"}); !errors.As(err, &none) || fmt.Sprint(none.Skipped) != "map[invalid:1 unsupported:2]" {
		t.Fatal(err)
	}
	m, err = change(Request{Action: "saveNode", ID: id, Node: engine.Node{Name: "new", Host: "other.example.org", Port: 1}})
	if err != nil || m["focus"] != id {
		t.Fatal(m, err)
	}
	for _, n := range m["nodes"].([]M) {
		if n["id"] == id && (n["name"] != "new" || n["protocol"] != before.Protocol()) {
			t.Fatal(n)
		}
	}
	before.Name = "new"
	s, _ := read()
	if n, manual := s.inspectNode(id); n != before || !manual {
		t.Fatal(n)
	}
	// Its secrets stay out of what users post in public.
	if text := report(s); strings.Contains(text, "secret-password") || strings.Contains(text, "node.example.org") {
		t.Fatal(text)
	}
}

// Links as panels write them, a server for each, and real traffic between the two.
func TestTraffic(t *testing.T) {
	bin := os.Getenv("XRAY_TEST")
	if bin == "" {
		t.Skip("XRAY_TEST names no core")
	}
	n := testState(t).Profile.Node
	bin, _ = filepath.Abs(bin)
	if err := os.Symlink(bin, bundle+"/xray"); err != nil {
		t.Fatal(err)
	}
	broken := n
	broken.Encryption = "x"
	if !starts(n) || starts(broken) {
		t.Fatal("the core does not check nodes")
	}
	cert, private, pin := certificate(t)
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.TLS = &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}
	site.Config.ErrorLog = log.New(io.Discard, "", 0)
	site.StartTLS()
	defer site.Close()
	x25519, _ := ecdh.X25519().GenerateKey(rand.Reader)
	out, err := exec.Command(bin, "vlessenc").Output()
	keys := regexp.MustCompile(`"(?:de|en)cryption": "([^"]+)"`).FindAllSubmatch(out, 2)
	if err != nil || len(keys) != 2 {
		t.Fatal(err, string(out))
	}
	decryption, encryption := string(keys[0][1]), string(keys[1][1])

	const user, vision, password = "00000000-0000-4000-8000-000000000003", "xtls-rprx-vision", "pass word/+@:"
	key := func(size int) string {
		b := make([]byte, size)
		rand.Read(b)
		return base64.StdEncoding.EncodeToString(b)
	}
	key16, key32 := key(16), key(32)
	merge := func(maps ...M) M {
		all := M{}
		for _, m := range maps {
			for k, v := range m {
				all[k] = v
			}
		}
		return all
	}
	// What the servers and the links have in common.
	reality := M{"security": "reality", "realitySettings": M{"target": site.Listener.Addr().String(), "serverNames": []string{"example.com"}, "privateKey": base64.RawURLEncoding.EncodeToString(x25519.Bytes()), "shortIds": []string{"ab"}}}
	secure := M{"security": "tls", "tlsSettings": M{"certificates": []M{{"certificate": cert, "key": private}}}}
	realityLink := "security=reality&sni=example.com&fp=chrome&sid=ab&pbk=" + base64.RawURLEncoding.EncodeToString(x25519.PublicKey().Bytes())
	tlsLink := "security=tls&sni=example.com&fp=chrome&pcs=" + pin
	vless := func(flow, decryption string) M {
		return M{"protocol": "vless", "settings": M{"clients": []M{{"id": user, "flow": flow}}, "decryption": decryption}}
	}
	trojan := M{"protocol": "trojan", "settings": M{"clients": []M{{"password": password}}}}
	vmess := M{"protocol": "vmess", "settings": M{"clients": []M{{"id": user}}}}
	shadowsocks := func(method, password string) M {
		return M{"protocol": "shadowsocks", "settings": M{"method": method, "password": password, "network": "tcp,udp"}}
	}
	hysteria := M{"protocol": "hysteria", "settings": M{"version": 2, "users": []M{{"auth": password}}}}
	quic := merge(secure, M{"network": "hysteria", "hysteriaSettings": M{"version": 2}})
	salamander := merge(quic, M{"finalmask": M{"udp": []M{{"type": "salamander", "settings": M{"password": "cry_me_a_r1ver"}}}}})
	ws := M{"network": "ws", "wsSettings": M{"path": "/w"}}
	upgrade := M{"network": "httpupgrade", "httpupgradeSettings": M{"path": "/u"}}
	xhttp := M{"network": "xhttp", "xhttpSettings": M{"path": "/x"}}
	vlessLink := func(query string) func(string) string {
		return func(port string) string { return "vless://" + user + "@127.0.0.1:" + port + "?" + query }
	}
	escaped := "pass%20word%2F%2B%40%3A"
	trojanLink := func(query string) func(string) string {
		return func(port string) string { return "trojan://" + escaped + "@127.0.0.1:" + port + "?" + query }
	}
	ssLink := func(method, password string) func(string) string {
		return func(port string) string {
			return "ss://" + base64.RawURLEncoding.EncodeToString([]byte(method+":"+password)) + "@127.0.0.1:" + port
		}
	}
	vmessLink := func(more M) func(string) string {
		return func(port string) string {
			b, _ := json.Marshal(merge(M{"v": "2", "ps": "x", "add": "127.0.0.1", "port": port, "id": user, "aid": "0", "net": "tcp", "type": "none"}, more))
			return "vmess://" + base64.StdEncoding.EncodeToString(b)
		}
	}
	hysteriaLink := func(query string) func(string) string {
		return func(port string) string {
			return "hysteria2://" + escaped + "@127.0.0.1:" + port + "/?sni=example.com&pinSHA256=" + pin + query
		}
	}
	cases := []struct {
		name            string
		inbound, stream M
		link            func(port string) string
	}{
		{"VLESS REALITY Vision", vless(vision, "none"), reality, vlessLink("flow=" + vision + "&" + realityLink)},
		{"VLESS TLS Vision", vless(vision, "none"), secure, vlessLink("flow=" + vision + "&" + tlsLink)},
		{"VLESS Encryption Vision", vless(vision, decryption), nil, vlessLink("flow=" + vision + "&encryption=" + encryption)},
		{"VLESS REALITY", vless("", "none"), reality, vlessLink(realityLink)},
		{"VLESS REALITY XHTTP", vless("", "none"), merge(reality, xhttp), vlessLink("type=xhttp&path=%2Fx&" + realityLink)},
		{"VLESS TLS XHTTP packet-up", vless("", "none"), merge(secure, xhttp), vlessLink("type=xhttp&path=%2Fx&mode=packet-up&extra=%7B%22xPaddingBytes%22%3A%22100-1000%22%2C%22xmux%22%3A%7B%22maxConcurrency%22%3A%2216-32%22%7D%7D&" + tlsLink)},
		{"VLESS TLS WebSocket", vless("", "none"), merge(secure, ws), vlessLink("type=ws&path=%2Fw&host=cdn.example.com&alpn=h2%2Chttp%2F1.1&" + tlsLink)},
		{"VLESS TLS HTTPUpgrade", vless("", "none"), merge(secure, upgrade), vlessLink("type=httpupgrade&path=%2Fu&" + tlsLink)},
		{"Trojan TLS", trojan, secure, trojanLink(tlsLink)},
		{"Trojan TLS WebSocket", trojan, merge(secure, ws), trojanLink("type=ws&path=%2Fw&" + tlsLink)},
		{"VMess", vmess, nil, vmessLink(nil)},
		{"VMess TLS WebSocket", vmess, merge(secure, ws), vmessLink(M{"net": "ws", "path": "/w", "tls": "tls", "sni": "example.com", "pcs": pin})},
		{"Shadowsocks ChaCha20", shadowsocks("chacha20-ietf-poly1305", password), nil, ssLink("chacha20-ietf-poly1305", password)},
		{"Shadowsocks AES-256", shadowsocks("aes-256-gcm", password), nil, ssLink("aes-256-gcm", password)},
		{"Shadowsocks 2022 AES-128", shadowsocks("2022-blake3-aes-128-gcm", key16), nil, ssLink("2022-blake3-aes-128-gcm", key16)},
		{"Shadowsocks 2022 ChaCha20", shadowsocks("2022-blake3-chacha20-poly1305", key32), nil, ssLink("2022-blake3-chacha20-poly1305", key32)},
		{"Hysteria2", hysteria, quic, hysteriaLink("")},
		{"Hysteria2 obfs", hysteria, salamander, hysteriaLink("&obfs=salamander&obfs-password=cry_me_a_r1ver")},
		{"Hysteria2 obfs, many ports", hysteria, salamander, func(port string) string {
			ports := strings.Join(hopping(t, "127.0.0.1:"+port, 3), ",")
			return hysteriaLink("&obfs=salamander&obfs-password=cry_me_a_r1ver&mport=" + ports)(port)
		}},
	}
	target := echoes(t)
	base := 20000 + os.Getpid()%100*100
	var servers, in, outbounds, routes []M
	for i, c := range cases {
		port := base + i
		inbound := merge(c.inbound, M{"listen": "127.0.0.1", "port": port})
		if c.stream != nil {
			inbound["streamSettings"] = c.stream
		}
		servers = append(servers, inbound)
		nodes, skipped, err := engine.ParseNodes([]byte(c.link(fmt.Sprint(port))), false, 1)
		if err != nil || skipped.Total() != 0 {
			t.Fatal(c.name, err, skipped)
		}
		s := engine.Defaults()
		s.QUIC = true
		for _, out := range (engine.Profile{Node: nodes[0], Settings: s}).Outbounds() {
			network, tag := "tcp", fmt.Sprintf("%d-%s", i, out["tag"])
			switch out["tag"] {
			case "proxy-udp":
				network = "udp"
			case "proxy-dns":
				continue
			}
			out["tag"] = tag
			outbounds = append(outbounds, out)
			in = append(in, M{"tag": tag, "listen": "127.0.0.1", "port": base + 50 + i, "protocol": "dokodemo-door", "settings": M{"address": "127.0.0.1", "port": target, "network": network}})
			routes = append(routes, M{"type": "field", "inboundTag": []string{tag}, "outboundTag": tag})
		}
	}
	last := func(offset int) func() bool {
		return func() bool {
			for i := range cases {
				if cases[i].inbound["protocol"] == "hysteria" && offset == 0 {
					continue
				}
				if !listens("tcp", fmt.Sprintf("127.0.0.1:%d", base+offset+i))() {
					return false
				}
			}
			return true
		}
	}
	startCore(t, M{"log": M{"loglevel": "warning"}, "inbounds": servers, "outbounds": []M{{"protocol": "freedom", "settings": M{"finalRules": []M{{"action": "allow"}}}}}}, last(0))
	startCore(t, M{"log": M{"loglevel": "warning"}, "inbounds": in, "outbounds": outbounds, "routing": M{"rules": routes}}, last(50))
	data := make([]byte, 1<<20)
	rand.Read(data)
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			address := fmt.Sprintf("127.0.0.1:%d", base+50+i)
			conn, err := net.Dial("tcp", address)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(20 * time.Second))
			go conn.Write(data)
			back := make([]byte, len(data))
			if n, err := io.ReadFull(conn, back); err != nil || !bytes.Equal(back, data) {
				t.Error("TCP", n, err)
			}
			packets, err := net.Dial("udp", address)
			if err != nil {
				t.Fatal(err)
			}
			defer packets.Close()
			for _, size := range []int{1, 100, 1200} {
				var err error
				// A first packet may get lost while the connection starts.
				for range 5 {
					packets.Write(data[:size])
					packets.SetReadDeadline(time.Now().Add(2 * time.Second))
					var n int
					if n, err = packets.Read(back); err == nil && bytes.Equal(back[:n], data[:size]) {
						break
					}
				}
				if err != nil {
					t.Error("UDP", size, err)
				}
			}
		})
	}
}
