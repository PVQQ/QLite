package main

import (
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// The listeners exist only while the firewall guards them, which lan6 tells.
func TestRenderIPv6(t *testing.T) {
	s := testState(t)
	bundle = "../../rules"
	for _, c := range []struct {
		setting, dev, tags, set string
	}{
		{"block", "", "", ""}, {"block", "br-lan", "resolver6", ""}, {"direct", "br-lan", "", ""},
		{"proxy", "br-lan", "resolver6 clients6 check6", "flush set ip6 q_lite cn\nadd element ip6 q_lite cn { 2001:"},
		{"proxy", "", "", "flush set ip6 q_lite cn\nadd element ip6 q_lite cn { 2001:"},
	} {
		s.Profile.Settings.IPv6 = c.setting
		if save(s) != nil || atomic(runtimeDir+"/lan6", []byte(c.dev)) != nil {
			t.Fatal("store")
		}
		config, options := rendered(t)
		if len(options) != 7 || options[6] != c.setting {
			t.Fatal(options)
		}
		for _, tag := range []string{"resolver6", "clients6", "udp6", "check6"} {
			if strings.Contains(config, `"tag":"`+tag+`"`) != strings.Contains(" "+c.tags+" ", " "+tag+" ") {
				t.Fatal(c, tag)
			}
		}
		if set := text(runtimeDir + "/cn6.nft"); !strings.HasPrefix(set, c.set) || (c.set == "") != (set == "") {
			t.Fatalf("%v %.80q", c, set)
		}
	}
	// Outside split mode nothing is mainland, but an old list has to go.
	s.Profile.Settings.Mode = "global"
	save(s)
	if rendered(t); text(runtimeDir+"/cn6.nft") != "flush set ip6 q_lite cn" {
		t.Fatal(text(runtimeDir + "/cn6.nft"))
	}
}

func TestIPv6Report(t *testing.T) {
	s := testState(t)
	for file, want := range map[string]string{"unprotected": "unprotected", "proxy\n": "proxy", "node": "node", "": "none", "2001:db8::1": "none"} {
		atomic(runtimeDir+"/ipv6", []byte(file))
		if !strings.Contains(report(s), "\nipv6=auto ipv6_rules="+want+"\n") {
			t.Fatal(file, report(s))
		}
	}
}

func TestIPv6Probe(t *testing.T) {
	serve := func(reply func(q []byte) []byte) string {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				q := make([]byte, 2+len(dnsQuery))
				io.ReadFull(conn, q)
				if r := reply(q); r != nil {
					conn.Write(r)
				}
				conn.Close()
			}
		}()
		return l.Addr().String()
	}
	for name, c := range map[string]struct {
		reply func([]byte) []byte
		want  bool
	}{
		// Xray accepts first and closes when the node has no way to the address.
		"closed": {func([]byte) []byte { return nil }, false},
		"echo":   {func(q []byte) []byte { return q }, false},
		"answer": {func(q []byte) []byte { r := append([]byte{}, q...); r[4] |= 0x80; return r }, true},
	} {
		if got := tcpDNSAnswers(serve(c.reply), 1, time.Second); got != c.want {
			t.Fatal(name, got)
		}
	}
	if tcpDNSAnswers("127.0.0.1:1", 1, time.Second) {
		t.Fatal("no listener")
	}
}

// Going back to the chosen node keeps the core, so the rules have to follow here.
func TestFailbackFollowsIPv6(t *testing.T) {
	oldCheck := checkIPv6
	t.Cleanup(func() { checkIPv6 = oldCheck })
	for state, want := range map[string]bool{"proxy": true, "node": true, "tcp": true, "block": false, "direct": false, "off": false, "unprotected": false, "": false} {
		f := failoverState(t, 2)
		got := false
		checkIPv6 = func() error { got = true; return nil }
		atomic(runtimeDir+"/ipv6", []byte(state))
		(Standby{Node: f.Groups[0].Nodes[1], Steady: maxSteady}).save()
		s, _ := read()
		f.up = map[string]bool{s.Profile.Node.Name: true}
		if err := s.comeBack(text(runtimeDir+"/pid"), readStandby()); err != nil || got != want {
			t.Fatal(state, got, err)
		}
	}
}

func TestDNSChangePreservesPendingGeo(t *testing.T) {
	s := testState(t)
	s.Geo = "b"
	if save(s) != nil {
		t.Fatal("store")
	}
	files := map[string]string{"geo": "a:active:site", "cn6.nft": "active6", "cn.nft": "active4", "lan6": "br-lan 7"}
	for path, value := range files {
		if atomic(runtimeDir+"/"+path, []byte(value)) != nil {
			t.Fatal(path)
		}
	}
	t.Setenv("QLITE_DNS_ONLY", "1")
	t.Setenv("QLITE_DNS6", "dual")
	raw, args := rendered(t)
	if args[0] != home+"/geo-a" || !strings.Contains(raw, `"queryStrategy":"UseIP"`) {
		t.Fatal("wrong assets or DNS strategy", args)
	}
	for path, value := range files {
		if text(runtimeDir+"/"+path) != value {
			t.Fatal("lost active GEO marker or rules", path)
		}
	}
}
