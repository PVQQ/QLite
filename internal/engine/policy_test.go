package engine

import (
	"slices"
	"strings"
	"testing"
)

func TestNetworkPolicy(t *testing.T) {
	old := Full
	defer func() { Full = old }()
	Full = true
	s := Defaults()
	if !s.ValidPolicy() || !slices.Equal(s.Networks(), []string{"lan"}) {
		t.Fatal("empty settings must keep the original LAN")
	}
	for _, names := range []string{"lan lan", "lan wan", "lo", "wwan", "wan6", "loopback", "a/b", "guest;reboot", "lan guest*", "Kelvin", "a b c d e f g h i"} {
		s.LANs = names
		if s.Valid() {
			t.Fatal(names)
		}
	}
	s.LANs = "lan  guest\tvlan_23"
	if !slices.Equal(s.Networks(), []string{"lan", "guest", "vlan_23"}) {
		t.Fatal(s.Networks())
	}
	s.Clients = "02:12:34:AB:CD:EF global\n 192.168.7.3 default\n\n192.168.7.0/24 direct\n2001:db8::/64 global"
	if !s.Valid() || s.ClientRules() != "ether 02:12:34:ab:cd:ef global\nip 192.168.7.3/32 default\nip 192.168.7.0/24 direct\nip6 2001:db8::/64 global\n" {
		t.Fatal(s.ClientRules())
	}
	Full = false
	if s.Valid() {
		t.Fatal("unsupported on Lite")
	}
	Full = true
	for _, clients := range []string{
		"192.168.7.42/24 direct", "192.168.7.3 direct\n192.168.7.3/32 global",
		"ff:ff:ff:ff:ff:ff default", "10.0.0.1 ; drop", "fe80::1%eth0 direct", "2001:db8::1 unknown",
		"foobar direct", "10.2.3.4\nglobal", "10.1.2.3 direct;reboot", strings.Repeat("x", 8193),
	} {
		s.Clients = clients
		if s.Valid() || s.ClientRules() != "" {
			t.Fatal(clients)
		}
	}
}

func TestPolicyListeners(t *testing.T) {
	old := Full
	defer func() { Full = old }()
	Full = true
	n, _ := parse(example())
	for _, udp := range []bool{false, true} {
		s := Defaults()
		s.Selected, s.IPv6, s.UDP = n.ID, "auto", udp
		s.LANs, s.Clients = "lan guest", "192.168.8.55 global"
		c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil {
			t.Fatal(err)
		}
		AddIPv6(c, s, "br-lan", "dual")
		AddClientInbounds(c, s, []string{"br-lan", "br-guest"})
		seen := map[string]bool{}
		for _, in := range c["inbounds"].([]M) {
			tag := in["tag"].(string)
			if seen[tag] {
				t.Fatal(tag)
			}
			seen[tag] = true
			if in["listen"] == OwnIPv6 {
				dev := in["streamSettings"].(M)["sockopt"].(M)["customSockopt"].([]M)[0]["value"]
				if (dev == "br-guest") != strings.HasSuffix(tag, "-1") {
					t.Fatal(dev, tag)
				}
			}
		}
		if !seen["global-clients"] || !seen["global-clients6-1"] || !seen["resolver6-1"] || seen["global-udp6-1"] != udp || seen["global-udp"] != udp {
			t.Fatal(seen)
		}
		Switchable(c)
		accept(t, c)
	}
}
