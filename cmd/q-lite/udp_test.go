package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"qlite/internal/engine"
)

func TestUDPQueueScope(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		for _, mode := range []string{"global", "split", "custom"} {
			profile := testState(t).Profile
			profile.Settings.UDP = enabled
			profile.Settings.Mode = mode
			cfg, err := engine.Config(profile, "192.168.37.1", engine.Servers{}, "")
			if err != nil {
				t.Fatal(err)
			}
			size := configureUDP(cfg)
			if !enabled && size != 0 {
				t.Fatal("unexpected socket change")
			}
			for _, in := range cfg["inbounds"].([]M) {
				tag := in["tag"].(string)
				_, sniff := in["sniffing"]
				if sniff != ((tag == "clients" || tag == "udp") && mode != "global") {
					t.Fatal("sniffing", tag, mode)
				}
				if tag != "udp" {
					if _, exists := in["streamSettings"]; exists {
						t.Fatal("unexpected socket options", tag)
					}
					continue
				}
				sock := in["streamSettings"].(M)["sockopt"].(M)
				if sock["tproxy"] != "tproxy" {
					t.Fatal("lost TPROXY")
				}
				if opts, ok := sock["customSockopt"].([]M); ok {
					if len(opts) != 1 || opts[0]["network"] != "udp" || opts[0]["value"] != "1048576" {
						t.Fatal("bad queue")
					}
				}
			}
		}
	}
}

func TestListenerCountersIgnoreOtherInterfaces(t *testing.T) {
	lan := net.ParseIP("192.168.37.1")
	prefix := fmt.Sprintf("%08X", binary.NativeEndian.Uint32(lan.To4()))
	line := func(ip, port string, n int) string {
		return fmt.Sprintf("0: %s:%s 00000000:0000 07 00000000:0000000A 00:0 0 0 0 0 0 0 %d\n", ip, port, n)
	}
	data := line("00000000", "4C4C", 45) + line(prefix, "4C4C", 1) + line("00000000", "4C4E", 63) + line(prefix, "4C4E", 2)
	dns := "udp_dns queued_bytes=10 drops=1\n"
	if got := listenerCounters(strings.NewReader(data), lan, true); got != dns+"udp_proxy queued_bytes=10 drops=2\n" {
		t.Fatal(got)
	}
	if got := listenerCounters(strings.NewReader(data), lan, false); got != dns {
		t.Fatal(got)
	}
	if got := listenerCounters(strings.NewReader(data), nil, true); got != "" {
		t.Fatal(got)
	}
}

func TestDNSCheckIgnoresHostFile(t *testing.T) {
	// A system answer for localhost (or a failed lookup) cannot prove that
	// the non-listening endpoint served a successful DNS reply.
	if _, err := checkResolver("127.0.0.1:0", "localhost."); err == nil {
		t.Fatal("hosts answer presented as a successful DNS probe")
	}
}

func TestUDPDNSProbe(t *testing.T) {
	answer := func(reply func(n int, q []byte) []byte) string {
		conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		count := 0
		go func() {
			b := make([]byte, 512)
			for {
				n, from, err := conn.ReadFrom(b)
				if err != nil {
					return
				}
				count++
				if r := reply(count, b[:n]); r != nil {
					conn.WriteTo(r, from)
				}
			}
		}()
		return conn.LocalAddr().String()
	}
	refused := func(q []byte) []byte { r := append([]byte{}, q...); r[2], r[3] = 0x81, 0x85; return r }
	for name, c := range map[string]struct {
		reply func(int, []byte) []byte
		want  bool
	}{
		"silent": {func(int, []byte) []byte { return nil }, false},
		"error":  {func(_ int, q []byte) []byte { return refused(q) }, true},
		"lost": {func(n int, q []byte) []byte {
			if n == 1 {
				return nil
			}
			return refused(q)
		}, true},
		"echo": {func(_ int, q []byte) []byte { return q }, false},
	} {
		addr := answer(c.reply)
		if got := udpDNSAnswers(addr, 2, 150*time.Millisecond); got != c.want {
			t.Fatal(name, got)
		}
	}
}

// Firmware may have TPROXY only for nft, and no iptables command at all.
func TestStartNeedsOneFirewallTool(t *testing.T) {
	s := testState(t)
	o := s.Profile.Settings
	o.UDP = true
	for _, c := range []struct {
		tools   string
		refused bool
	}{{"ip nft", false}, {"ip iptables", false}, {"ip", true}, {"nft iptables", true}} {
		dir := t.TempDir()
		for _, name := range strings.Fields(c.tools) {
			if err := os.WriteFile(dir+"/"+name, []byte("#!/bin/sh\n"), 0755); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", dir)
		_, err := change(Request{Action: "apply", Options: o})
		if got := err != nil && err.Error() == "udp"; got != c.refused {
			t.Fatal(c.tools, err)
		}
	}
}
