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
	for file, want := range map[string]string{"proxy\n": "proxy", "node": "node", "": "none", "2001:db8::1": "none"} {
		atomic(runtimeDir+"/ipv6", []byte(file))
		if !strings.Contains(report(s), "\nipv6=block ipv6_rules="+want+"\n") {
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

func TestFollowIPv6WithoutProxy(t *testing.T) {
	testState(t)
	oldAnswers, oldOpen := answersIPv6, openIPv6
	t.Cleanup(func() { answersIPv6, openIPv6 = oldAnswers, oldOpen })
	answersIPv6 = func() bool { return false }
	for dns, want := range map[string]bool{"off": true, "udp": false} {
		var got bool
		openIPv6 = func(on bool) { got = on }
		atomic(runtimeDir+"/ipv6", []byte("node"))
		atomic(runtimeDir+"/dns", []byte(dns))
		if followIPv6(); got != want {
			t.Fatal(dns, got)
		}
	}
}

// Going back to the chosen node keeps the core, so the rules have to follow here.
func TestFailbackFollowsIPv6(t *testing.T) {
	oldAnswers, oldOpen := answersIPv6, openIPv6
	t.Cleanup(func() { answersIPv6, openIPv6 = oldAnswers, oldOpen })
	for state, want := range map[string]string{"proxy": "true", "node": "true", "tcp": "false", "block": "", "direct": "", "": ""} {
		f := failoverState(t, 2)
		got := ""
		answersIPv6 = func() bool { return state != "tcp" }
		openIPv6 = func(on bool) { got += map[bool]string{true: "true", false: "false"}[on] }
		atomic(runtimeDir+"/ipv6", []byte(state))
		(Standby{Node: f.Groups[0].Nodes[1], Steady: maxSteady}).save()
		s, _ := read()
		f.up = map[string]bool{s.Profile.Node.Name: true}
		if err := s.comeBack(text(runtimeDir+"/pid"), readStandby()); err != nil || got != want {
			t.Fatal(state, got, err)
		}
	}
}
