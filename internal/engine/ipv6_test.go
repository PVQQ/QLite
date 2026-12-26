package engine

import (
	"encoding/json"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestIPv6Config(t *testing.T) { onBoth(t, testIPv6Config) }
func testIPv6Config(t *testing.T) {
	n, _ := parse(example())
	for _, mode := range []string{"split", "global", "custom"} {
		for _, udp := range []bool{false, true} {
			for _, six := range []string{"direct", "block", "proxy", "auto"} {
				s := Defaults()
				s.Selected, s.Mode, s.UDP, s.IPv6 = n.ID, mode, udp, six
				config := func() M {
					c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{Names: []string{"node.example.org"}}, t.TempDir()+"/relay")
					if err != nil {
						t.Fatal(err)
					}
					return c
				}
				c, plain := config(), config()
				AddIPv6(c, s, "br-lan", "local")
				accept(t, c)
				var tags []string
				for _, in := range c["inbounds"].([]M) {
					tag := in["tag"].(string)
					if in["listen"] != OwnIPv6 && tag != "check6" {
						continue
					}
					tags = append(tags, tag)
					// Everything on the address of ours is bound to the LAN device.
					if b, _ := json.Marshal(in["streamSettings"]); tag != "check6" && !strings.Contains(string(b), `"opt":"25","system":"linux","type":"str","value":"br-lan"`) {
						t.Fatal(tag, string(b))
					}
					if _, sniffs := in["sniffing"]; sniffs != (mode != "global" && (tag == "clients6" || tag == "udp6")) {
						t.Fatal(mode, tag, "sniffing")
					}
				}
				want := map[string]string{"direct": "", "block": "resolver6", "proxy": "resolver6 clients6 check6", "auto": "resolver6 clients6 check6"}[six]
				if (six == "proxy" || six == "auto") && udp {
					want = "resolver6 clients6 udp6 check6"
				}
				if got := strings.Join(tags, " "); got != want {
					t.Fatal(mode, udp, six, got)
				}
				// Nothing about IPv4 changes, and DNS only in proxy mode.
				if six != "proxy" && six != "auto" {
					a, _ := json.Marshal([]any{c["dns"], c["outbounds"]})
					b, _ := json.Marshal([]any{plain["dns"], plain["outbounds"]})
					if string(a) != string(b) {
						t.Fatal(mode, six, string(a))
					}
					continue
				}
				for _, capability := range []string{"v4", "dual"} {
					other := config()
					AddIPv6(other, s, "br-lan", capability)
					dns := other["dns"].(M)
					if capability == "v4" {
						if dns["queryStrategy"] != "UseIPv4" {
							t.Fatal(capability, dns)
						}
						continue
					}
					accept(t, other)
					if dns["queryStrategy"] != "UseIP" {
						t.Fatal("missing AAAA", dns)
					}
					for _, r := range dns["servers"].([]M) {
						names, _ := r["domains"].([]string)
						if (r["queryStrategy"] == "UseIPv4") != slices.Contains(names, "full:node.example.org") {
							t.Fatal("unexpected resolver family", r)
						}
					}
				}
				dns := c["dns"].(M)
				for _, server := range dns["servers"].([]M) {
					names, _ := server["domains"].([]string)
					four := server["tag"] == "foreign-dns" || slices.Contains(names, "full:node.example.org")
					if (server["queryStrategy"] == "UseIPv4") != four {
						t.Fatal(mode, server)
					}
				}
				b, _ := json.Marshal(c["outbounds"])
				if dns["queryStrategy"] != "UseIP" || !strings.Contains(string(b), `{"action":"hijack","qType":"1,28"}`) {
					t.Fatal(string(b))
				}
			}
		}
	}
}

func TestIPv6Setting(t *testing.T) {
	if Defaults().IPv6 != "auto" {
		t.Fatal("fresh installation must auto-detect IPv6")
	}
	for _, prior := range []string{"block", "auto", "proxy", "direct"} {
		s := Settings{IPv6: prior}
		s.Upgrade()
		if s.IPv6 != prior {
			t.Fatal("upgrade changed IPv6", prior, s.IPv6)
		}
	}
	// A state file from before this setting existed.
	s := Settings{Fetch: "auto"}
	if s.Upgrade(); s.IPv6 != "block" {
		t.Fatal(s.IPv6)
	}
	for v, want := range map[string]bool{"auto": true, "block": true, "proxy": true, "direct": true, "": false, "on": false} {
		s := Defaults()
		if s.IPv6 = v; s.Valid() != want {
			t.Fatal(v)
		}
	}
}

func TestKernelRangesIPv6(t *testing.T) {
	defer func(full bool) { Full = full }(Full)
	Full = true
	file, err := os.ReadFile("../../rules/geoip.dat")
	if err != nil {
		t.Fatal(err)
	}
	in := func(s Settings, ip string) bool {
		t.Helper()
		list, err := s.KernelRanges(file, true)
		if err != nil {
			t.Fatal(err)
		}
		a := netip.MustParseAddr(ip)
		for i, r := range list {
			if !r.From.Is6() || r.To.Less(r.From) || (i > 0 && !list[i-1].To.Less(r.From)) {
				t.Fatal("disorder", r)
			}
		}
		return slices.ContainsFunc(list, func(r Range) bool { return !a.Less(r.From) && !r.To.Less(a) })
	}
	split := Settings{Mode: "split"}
	for ip, want := range map[string]bool{"240e::80": true, "2408:8000::1": true, "2606:4700:4700::1111": false, "2001:4860:4860::8888": false, "::1": false} {
		if in(split, ip) != want {
			t.Fatal(ip)
		}
	}
	// What the user sends to the proxy must not be forwarded by the kernel.
	for _, c := range []struct {
		proxy, ip string
		want      bool
	}{
		{"240e::/64", "240e::80", false}, {"240e::/64", "240e:0:0:1::80", true}, {"240e::80", "240e::80", false}, {"240e::80", "240e::81", true},
		{"::/0", "240e::80", false}, {"geoip:cn", "240e::80", false}, {"1.2.3.0/24", "240e::80", true}, {"0.0.0.0/0", "240e::80", true}, {"a.test", "240e::80", false},
	} {
		if in(Settings{Mode: "split", Proxy: c.proxy}, c.ip) != c.want {
			t.Fatal(c)
		}
	}
	// An IPv6 entry leaves the IPv4 ranges alone.
	four, err := split.KernelRanges(file, false)
	got, e := Settings{Mode: "split", Proxy: "240e::/20 2001:db8::1"}.KernelRanges(file, false)
	if err != nil || e != nil || !slices.Equal(four, got) {
		t.Fatal(len(four), len(got), err, e)
	}
}
