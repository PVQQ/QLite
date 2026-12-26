package engine

import (
	"strconv"
	"strings"
	"syscall"
)

// OwnIPv6 is an address that only this router uses, for the listeners. The prefix
// of a LAN can change at any time. The script firewall6 adds the address.
const OwnIPv6 = "fd51:4c69:7465::1"

// AddIPv6 makes the core take IPv6 from the LAN device dev. In block mode that is
// only DNS, so that clients which ask the router over IPv6 get the same answers.
// Start with IPv4 answers until the service has checked both the firewall
// and the current node. DNS queries can themselves arrive over either family.
func AddIPv6(c M, s Settings, dev, dnsMode string) {
	if s.IPv6 == "direct" {
		return
	}
	inbounds, routing := c["inbounds"].([]M), c["routing"].(M)
	routes := routing["rules"].([]M)
	// Clients often ask from a link-local address. Only a socket that is bound to
	// the LAN device can answer those. Xray has an option for that, but uses it for
	// outbounds only. The number of SO_BINDTODEVICE is the same on all our targets.
	bind := M{"system": "linux", "type": "str", "level": strconv.Itoa(syscall.SOL_SOCKET), "opt": "25", "value": dev}
	add := func(tag string, port int, settings, sockopt M) {
		sockopt["customSockopt"] = []M{bind}
		in := M{"tag": tag, "listen": OwnIPv6, "port": port, "protocol": "dokodemo-door", "settings": settings, "streamSettings": M{"sockopt": sockopt}}
		if s.Mode != "global" && tag != "resolver6" {
			sniff := []string{"tls", "http"}
			if tag == "udp6" {
				sniff = []string{"quic"}
			}
			in["sniffing"] = M{"enabled": true, "destOverride": sniff, "routeOnly": true}
		}
		inbounds = append(inbounds, in)
	}
	add("resolver6", 19532, M{"address": "1.1.1.1", "port": 53, "network": "tcp,udp"}, M{})
	first := []M{{"type": "field", "inboundTag": []string{"resolver6"}, "outboundTag": "dns"}}
	if s.IPv6 == "proxy" || s.IPv6 == "auto" {
		add("clients6", 19531, M{"network": "tcp", "followRedirect": true}, M{})
		if s.UDP {
			add("udp6", 19534, M{"network": "udp", "followRedirect": true}, M{"tproxy": "tproxy"})
		}
		// The service asks here whether the server of the node has IPv6.
		inbounds = append(inbounds, M{"tag": "check6", "listen": "127.0.0.1", "port": 19535, "protocol": "dokodemo-door", "settings": M{"address": "2606:4700:4700::1111", "port": 53, "network": "tcp"}})
		first = append(first, M{"type": "field", "inboundTag": []string{"check6"}, "outboundTag": "proxy"})
		if dnsMode == "local" || dnsMode == "dual" {
			enableAAAA(c, dnsMode == "dual")
		}
	}
	c["inbounds"], routing["rules"] = inbounds, append(first, routes...)
}

// The node bypass rules have only IPv4 endpoints. Keep those lookups on A
// even when proxy domains and direct sites can both use IPv6.
func enableAAAA(c M, dual bool) {
	dns := c["dns"].(M)
	dns["queryStrategy"] = "UseIP"
	for _, server := range dns["servers"].([]M) {
		names, _ := server["domains"].([]string)
		if (!dual && server["tag"] == "foreign-dns") || (len(names) > 0 && strings.HasPrefix(names[0], "full:")) {
			server["queryStrategy"] = "UseIPv4"
		}
	}
	for _, out := range c["outbounds"].([]M) {
		if out["tag"] == "dns" {
			out["settings"].(M)["rules"].([]M)[0]["qType"] = "1,28"
		}
	}
}
