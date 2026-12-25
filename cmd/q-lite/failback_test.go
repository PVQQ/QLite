package main

import (
	"bufio"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"qlite/internal/engine"
)

// startCore runs the core that XRAY_TEST names until the test ends.
func startCore(t *testing.T, cfg M, ready func() bool) {
	t.Helper()
	dir := t.TempDir()
	b, _ := json.Marshal(cfg)
	output, _ := os.Create(dir + "/log")
	if err := os.WriteFile(dir+"/config.json", b, 0600); err != nil {
		t.Fatal(err)
	}
	c := exec.Command(bundle+"/xray", "run", "-config", dir+"/config.json")
	c.Env = append(os.Environ(), "XRAY_LOCATION_ASSET="+bundle)
	c.Stdout, c.Stderr = output, output
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	for range 200 {
		if ready() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	out, _ := os.ReadFile(dir + "/log")
	t.Fatalf("core: %s\n%s", out, b)
}

func listens(network, address string) func() bool {
	return func() bool {
		c, err := net.Dial(network, address)
		if err == nil {
			c.Close()
		}
		return err == nil
	}
}

// The chosen node comes back into use while a download still runs over the standby.
func TestFailbackKeepsConnections(t *testing.T) {
	bin := os.Getenv("XRAY_TEST")
	if bin == "" {
		t.Skip("XRAY_TEST names no core")
	}
	testState(t)
	bin, _ = filepath.Abs(bin)
	rules, _ := filepath.Abs("../../rules")
	for name, path := range map[string]string{"xray": bin, "geoip.dat": rules + "/geoip.dat", "geosite.dat": rules + "/geosite-full.dat"} {
		if err := os.Symlink(path, bundle+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	// It answers every message with the address that the connection came from.
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				from, _, _ := net.SplitHostPort(c.RemoteAddr().String())
				for b := make([]byte, 100); ; {
					if _, err := c.Read(b); err != nil {
						return
					}
					fmt.Fprintln(c, from)
				}
			}()
		}
	}()
	// REALITY borrows the handshake of a real site.
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.TLS = &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}
	site.Config.ErrorLog = log.New(io.Discard, "", 0)
	site.StartTLS()
	defer site.Close()
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	free := func() int {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	const user, vision = "00000000-0000-4000-8000-000000000003", "xtls-rprx-vision"
	var nodes []engine.Node
	var in, out, routes []M
	for i := range 2 {
		tag, port := fmt.Sprint(i), free()
		in = append(in, M{"tag": tag, "listen": "127.0.0.1", "port": port, "protocol": "vless",
			"settings": M{"clients": []M{{"id": user, "flow": vision}}, "decryption": "none"},
			"streamSettings": M{"network": "tcp", "security": "reality", "realitySettings": M{"target": site.Listener.Addr().String(), "serverNames": []string{"example.com"},
				"privateKey": base64.RawURLEncoding.EncodeToString(key.Bytes()), "shortIds": []string{"ab"}}}})
		// Each node has an address of its own on the way out.
		out = append(out, M{"tag": tag, "protocol": "freedom", "sendThrough": fmt.Sprintf("127.0.0.%d", 11+i), "settings": M{"finalRules": []M{{"action": "allow"}}}})
		routes = append(routes, M{"type": "field", "inboundTag": []string{tag}, "outboundTag": tag})
		n, ok := engine.ManualNode(engine.Node{Name: tag, Host: "127.0.0.1", Port: port, UUID: user, Key: base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), SNI: "example.com", ShortID: "ab"})
		if !ok {
			t.Fatal("node")
		}
		nodes = append(nodes, n)
	}
	startCore(t, M{"log": M{"loglevel": "warning"}, "inbounds": in, "outbounds": out, "routing": M{"rules": routes}}, listens("tcp", fmt.Sprintf("127.0.0.1:%d", nodes[1].Port)))

	profile := func(n engine.Node) engine.Profile {
		s := engine.Defaults()
		// TPROXY needs root.
		s.Selected, s.Failover, s.UDP = n.ID, true, false
		return engine.Profile{Node: n, Settings: s}
	}
	cfg, err := engine.Config(profile(nodes[1]), "127.0.0.9", engine.Servers{}, runtimeDir+"/relay")
	if err != nil {
		t.Fatal(err)
	}
	engine.Switchable(cfg)
	// The others have fixed ports, which another test may use at the same time.
	cfg["inbounds"] = slices.DeleteFunc(cfg["inbounds"].([]M), func(in M) bool { return in["tag"] != "relay" })
	cfg["api"] = M{"tag": "api", "listen": runtimeDir + "/api", "services": []string{"HandlerService", "RoutingService"}}
	startCore(t, cfg, func() bool { return listens("unix", runtimeDir+"/relay")() && listens("unix", runtimeDir+"/api")() })

	open := func() func() string {
		c, err := net.Dial("unix", runtimeDir+"/relay")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(30 * time.Second))
		r := bufio.NewReader(c)
		fmt.Fprintf(c, "CONNECT %[1]s HTTP/1.1\r\nHost: %[1]s\r\n\r\n", echo.Addr())
		if res, err := http.ReadResponse(r, nil); err != nil || res.StatusCode != 200 {
			t.Fatal(res, err)
		}
		return func() string {
			io.WriteString(c, "hello")
			line, err := r.ReadString('\n')
			if err != nil {
				return err.Error()
			}
			return strings.TrimSpace(line)
		}
	}
	old := open()
	if from := old(); from != "127.0.0.12" {
		t.Fatal("not over the standby node:", from)
	}
	if err := replaceOutbounds(profile(nodes[0])); err != nil {
		t.Fatal(err)
	}
	if from := open()(); from != "127.0.0.11" {
		t.Error("a new connection does not use the chosen node:", from)
	}
	if from := old(); from != "127.0.0.12" {
		t.Error("the existing connection was lost:", from)
	}
}
