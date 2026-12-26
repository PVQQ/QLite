package engine

import (
	"maps"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// Networks names logical OpenWrt networks. Do not infer a guest or WAN
// interface by enumerating available bridges.
func (s Settings) Networks() []string {
	names := strings.Fields(s.LANs)
	if len(names) == 0 {
		return []string{"lan"}
	}
	return names
}

func (s Settings) ValidPolicy() bool {
	if !Full && (strings.TrimSpace(s.Clients) != "" || strings.TrimSpace(s.LANs) != "") {
		return false
	}
	names := s.Networks()
	if len(names) > 8 || len(s.LANs) > 256 || len(s.Clients) > 8192 {
		return false
	}
	seen := map[string]bool{}
	for _, name := range names {
		id := strings.ToLower(name)
		if len(name) > 32 || seen[id] || id == "loopback" || id == "lo" || strings.HasPrefix(id, "wan") || strings.HasPrefix(id, "wwan") {
			return false
		}
		seen[id] = true
		for _, r := range name {
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
				return false
			}
		}
	}
	_, ok := s.parseClients()
	return ok
}

// Parse everything before emitting anything. Only canonical addresses and
// fixed words may reach the packet filter, never a raw line from the form.
func (s Settings) parseClients() (string, bool) {
	seen := map[string]bool{}
	var out strings.Builder
	for _, line := range strings.Split(s.Clients, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 2 || (f[1] != "direct" && f[1] != "global" && f[1] != "default") || len(seen) >= 64 {
			return "", false
		}
		var family, value string
		if mac, err := net.ParseMAC(f[0]); err == nil && len(mac) == 6 {
			if mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
				return "", false
			}
			family, value = "ether", mac.String()
		} else {
			p, err := netip.ParsePrefix(f[0])
			if err != nil {
				addr, err := netip.ParseAddr(f[0])
				if err != nil || addr.Zone() != "" {
					return "", false
				}
				p = netip.PrefixFrom(addr, addr.BitLen())
			}
			if p != p.Masked() || p.Addr().Is4In6() || p.Addr().IsMulticast() || p.Addr().IsLoopback() {
				return "", false
			}
			family, value = "ip6", p.String()
			if p.Addr().Is4() {
				family = "ip"
			}
		}
		if seen[value] {
			return "", false
		}
		seen[value] = true
		out.WriteString(family + " " + value + " " + f[1] + "\n")
	}
	return out.String(), true
}

func (s Settings) ClientRules() string {
	rules, _ := s.parseClients()
	return rules
}

// AddClientInbounds runs before Switchable. The global policy has its own
// listeners, so it can also work for a MAC whose IP address changes. DNS
// continues to use the shared resolver. Only the configured LAN devices get
// IPv6 listeners; a link-local DNS reply must leave on the incoming interface.
func AddClientInbounds(c M, s Settings, devices []string) {
	global := strings.Contains(s.ClientRules(), " global\n")
	if !global && len(devices) < 2 {
		return
	}
	in := c["inbounds"].([]M)
	routing := c["routing"].(M)
	var first []M
	add := func(b M, target string) {
		in = append(in, b)
		if target != "" {
			first = append(first, M{"type": "field", "inboundTag": []string{b["tag"].(string)}, "outboundTag": target})
		}
	}
	for _, original := range in {
		tag := original["tag"].(string)
		switch tag {
		case "clients", "udp", "clients6", "udp6", "resolver6":
		default:
			continue
		}
		count := 1
		if strings.HasSuffix(tag, "6") && len(devices) > 1 {
			count = len(devices)
		}
		for i := 0; i < count; i++ {
			b := maps.Clone(original)
			if i > 0 {
				b["tag"] = tag + "-" + strconv.Itoa(i)
				sockopt := maps.Clone(original["streamSettings"].(M)["sockopt"].(M))
				bind := maps.Clone(sockopt["customSockopt"].([]M)[0])
				bind["value"] = devices[i]
				sockopt["customSockopt"] = []M{bind}
				b["streamSettings"] = M{"sockopt": sockopt}
				if tag == "resolver6" {
					add(b, "dns")
				} else {
					add(b, "")
				}
			}
			if global && tag != "resolver6" {
				forced := maps.Clone(b)
				forced["tag"] = "global-" + b["tag"].(string)
				delete(forced, "sniffing")
				if strings.HasPrefix(tag, "udp") {
					forced["port"] = 19537
					add(forced, "proxy-udp")
				} else {
					forced["port"] = 19536
					add(forced, "proxy")
				}
			}
		}
	}
	c["inbounds"], routing["rules"] = in, append(first, routing["rules"].([]M)...)
}
