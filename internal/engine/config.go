package engine

import (
	"errors"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type Settings struct {
	Selected string `json:"selected"`
	Mode     string `json:"mode"`
	Local    string `json:"local"`
	Remote   string `json:"remote"`
	Direct   string `json:"direct"`
	Proxy    string `json:"proxy"`
	Default  string `json:"fallback"`
	IPv6     string `json:"ipv6"` // what happens to IPv6 from the LAN: block, proxy or direct
	QUIC     bool   `json:"quic"`
	UDP      bool   `json:"udp"`
	DNSTCP   bool   `json:"dnsTCP"`
	Failover bool   `json:"failover"`
	Boot     bool   `json:"boot"`
	Delay    int    `json:"delay"`

	// How subscriptions and rules are fetched: auto, proxy or direct. The rest is
	// for the full profile. Days between updates, 0 for none, and the
	// hour of the day. Empty addresses stand for the usual source of the rules.
	Fetch      string `json:"fetch"`
	NodesEvery int    `json:"nodesEvery"`
	GeoEvery   int    `json:"geoEvery"`
	Hour       int    `json:"hour"`
	GeositeURL string `json:"geositeURL"`
	GeoIPURL   string `json:"geoipURL"`
}

// Without returns s with the values of p in every field that the running service
// does not depend on.
func (s Settings) Without(p Settings) Settings {
	s.Boot, s.Delay = p.Boot, p.Delay
	s.Fetch, s.NodesEvery, s.GeoEvery, s.Hour, s.GeositeURL, s.GeoIPURL = p.Fetch, p.NodesEvery, p.GeoEvery, p.Hour, p.GeositeURL, p.GeoIPURL
	return s
}

// Upgrade fills in what a state file from an earlier version lacks.
func (s *Settings) Upgrade() {
	if s.Fetch == "" {
		s.Fetch, s.Hour = "auto", Defaults().Hour
	}
	if s.IPv6 == "" {
		s.IPv6 = Defaults().IPv6
	}
}

// Full is set at control startup from the installed feature profile.
var Full = true

// QUIC starts blocked. Vision can hand HTTPS over TCP to the kernel, while every
// proxied QUIC packet is encrypted again. In tests that took more than ten times
// the processor time for each byte.
//
// IPv6 starts blocked, because it would go around the proxy, and with it the DNS rules.
func Defaults() Settings {
	return Settings{Mode: "split", Local: "223.5.5.5", Remote: "1.1.1.1", Default: "proxy", IPv6: "block", UDP: true, Delay: 10, Fetch: "auto", Hour: 4}
}

type Profile struct {
	Settings Settings
	Node     Node
}
type M = map[string]any

var ErrSettings = errors.New("settings")

func (s Settings) Valid() bool {
	for _, v := range []string{s.Local, s.Remote} {
		a, e := netip.ParseAddr(v)
		if e != nil || !a.Is4() || !a.IsGlobalUnicast() || a.IsLoopback() {
			return false
		}
	}
	for _, uri := range []string{s.GeositeURL, s.GeoIPURL} {
		if uri != "" && !validURL(uri) {
			return false
		}
	}
	if s.IPv6 != "block" && s.IPv6 != "proxy" && s.IPv6 != "direct" {
		return false
	}
	if s.Fetch != "auto" && s.Fetch != "proxy" && s.Fetch != "direct" || s.Hour < 0 || s.Hour > 23 || s.NodesEvery < 0 || s.NodesEvery > 30 || s.GeoEvery < 0 || s.GeoEvery > 30 {
		return false
	}
	_, d := parseList(s.Direct)
	_, p := parseList(s.Proxy)
	return d == "" && p == "" && s.Delay >= 0 && s.Delay <= 180 && (s.Mode == "split" || s.Mode == "global" || s.Mode == "custom") && (s.Default == "direct" || s.Default == "proxy")
}

// AllowsQUIC is false when QUIC would leave outside the proxy, because the service
// does not take over UDP although some traffic is meant to be proxied.
func (s Settings) AllowsQUIC() bool { return s.QUIC && (s.UDP || s.ProxyDNS() == "off") }

// QUICRule tells the firewall what to do with QUIC. Direct means that only the
// QUIC which the kernel forwards to mainland addresses may pass.
func (s Settings) QUICRule() string {
	switch {
	case s.AllowsQUIC():
		return "true"
	case Full && s.Mode == "split":
		return "direct"
	}
	return "false"
}

// ProxyDNS names the transport tried first for proxied lookups. It is off when
// custom mode sends every domain direct, so that nothing would ever use it.
func (s Settings) ProxyDNS() string {
	switch {
	case s.Mode == "custom" && s.Default != "proxy" && len(strings.Fields(s.Proxy)) == 0:
		return "off"
	case s.UDP && !s.DNSTCP:
		return "udp"
	}
	return "tcp"
}

// outbound connects to the node. The timeout is in milliseconds, 0 for none.
func (n Node) outbound(tag, flow string, timeout int) M {
	spider := n.Spider
	if _, err := url.Parse(spider); err != nil {
		// Xray crashes on it. The path hardly matters, it is only for visits to a
		// server that turns out not to be the node.
		spider = "/"
	}
	stream := M{"network": "tcp", "security": "reality", "realitySettings": M{"serverName": n.SNI, "fingerprint": clientHello(n.Fingerprint), "publicKey": n.Key, "shortId": n.ShortID, "spiderX": spider}}
	if timeout > 0 {
		stream["sockopt"] = M{"tcpUserTimeout": timeout}
	}
	return M{"protocol": "vless", "tag": tag, "streamSettings": stream,
		"settings": M{"address": n.Host, "port": n.Port, "id": n.UUID, "encryption": "none", "flow": flow}}
}

// Outbounds returns every way to the node.
//
// A connection that dies silently, as when a mobile uplink changes address, stays
// in use for as long as clients keep sending, until the kernel gives up after
// about 15 minutes. UDP clients never notice, so those outbounds have a timeout.
// TCP clients do, and a timeout would end sessions that could survive a short
// outage. It also ends a UDP flow whose client is silent when one keepalive goes
// missing. The client's next packet starts a new connection.
func (p Profile) Outbounds() []M {
	n, s, flow := p.Node, p.Settings, "xtls-rprx-vision"
	if s.QUIC {
		flow += "-udp443"
	}
	proxies := []M{n.outbound("proxy", flow, 0)}
	if s.UDP {
		// One connection per flow. Sharing one would save handshakes, but a bulk
		// upload would then delay every game and call that shares it.
		proxies = append(proxies, n.outbound("proxy-udp", flow, 10000))
	}
	if s.ProxyDNS() == "udp" {
		// All lookups share one connection, apart from other UDP for the same reason.
		proxies = append(proxies, n.outbound("proxy-dns", flow, 5000))
	}
	return proxies
}

// outboundOf names the outbound that stands for one of the tags in Outbounds, when
// the core has been given another node for the n-th time.
func outboundOf(tag string, n int) string { return tag + "@" + strconv.Itoa(n) }

// Switchable changes a config so that the running core can go over to another node.
// To remove an outbound would end the connections that use it. So the rules ask a
// balancer instead, which can be told to take a newer outbound.
func Switchable(c M) {
	routing := c["routing"].(M)
	var balancers []M
	for _, out := range c["outbounds"].([]M) {
		if tag := out["tag"].(string); strings.HasPrefix(tag, "proxy") {
			out["tag"] = outboundOf(tag, 1)
			balancers = append(balancers, M{"tag": tag, "selector": []string{tag + "@"}})
		}
	}
	routing["balancers"] = balancers
	for _, rule := range routing["rules"].([]M) {
		if tag := rule["outboundTag"].(string); strings.HasPrefix(tag, "proxy") {
			delete(rule, "outboundTag")
			rule["balancerTag"] = tag
		}
	}
}

// Replacement returns the outbounds to add for another node, and for each balancer
// the one that it has to take then.
func (p Profile) Replacement() ([]M, map[string]string) {
	outbounds, targets := p.Outbounds(), map[string]string{}
	for _, out := range outbounds {
		tag := out["tag"].(string)
		// A core gets another node once at most. The next failure starts a new core.
		out["tag"] = outboundOf(tag, 2)
		targets[tag] = outboundOf(tag, 2)
	}
	return outbounds, targets
}

// ProbeConfig is for a second core that only tests nodes. Whatever connects to the
// socket with the number of a node in dir reaches Google through that node.
func ProbeConfig(nodes []Node, dir string) M {
	var in, out, routes []M
	for i, n := range nodes {
		tag := strconv.Itoa(i)
		in = append(in, M{"tag": tag, "listen": dir + "/" + tag, "protocol": "dokodemo-door", "settings": M{"address": "www.google.com", "port": 443, "network": "tcp"}})
		out = append(out, n.outbound(tag, "xtls-rprx-vision", 0))
		routes = append(routes, M{"type": "field", "inboundTag": []string{tag}, "outboundTag": tag})
	}
	return M{"log": M{"loglevel": "none"}, "inbounds": in, "outbounds": out, "routing": M{"rules": routes}}
}

// RulesConfig uses the rule files as Config does, for a test that they load.
func RulesConfig(s Settings) M {
	domains, ips := []string{"geosite:cn"}, []string{"geoip:cn", "geoip:private"}
	for _, raw := range []string{s.Proxy, s.Direct} {
		l, _ := parseList(raw)
		domains, ips = append(domains, l.domains...), append(ips, l.ips...)
	}
	return M{"outbounds": []M{{"protocol": "freedom", "tag": "direct"}}, "routing": M{"rules": []M{
		{"type": "field", "domain": domains, "outboundTag": "direct"}, {"type": "field", "ip": ips, "outboundTag": "direct"}}}}
}

// Servers says where nodes listen: the IPv4 addresses for each port, and the names
// that lead to them.
type Servers struct {
	Ports map[int][]string
	Names []string
}

// Config builds the config of the core. Clients reach the servers directly, so that
// a device with a proxy of its own does not go through two. Only the port of the
// node counts, everything else at that address is routed as usual. The relay is a socket
// where this router can use the node as an HTTP proxy, for updates.
func Config(p Profile, lan string, servers Servers, relay string) (M, error) {
	n, s := p.Node, p.Settings
	a, e := netip.ParseAddr(lan)
	if e != nil || !a.Is4() || !s.Valid() || n.ID == "" || s.Selected != n.ID {
		return nil, ErrSettings
	}
	dnsProxy := "proxy"
	if s.ProxyDNS() == "udp" {
		dnsProxy = "proxy-dns"
	}
	inbounds := []M{
		{"tag": "clients", "listen": lan, "port": 19531, "protocol": "dokodemo-door", "settings": M{"network": "tcp", "followRedirect": true}, "sniffing": M{"enabled": true, "destOverride": []string{"tls", "http"}, "routeOnly": true}},
		{"tag": "resolver", "listen": lan, "port": 19532, "protocol": "dokodemo-door", "settings": M{"address": "1.1.1.1", "port": 53, "network": "tcp,udp"}},
		{"tag": "check", "listen": "127.0.0.1", "port": 19533, "protocol": "dokodemo-door", "settings": M{"address": "www.google.com", "port": 443, "network": "tcp"}},
	}
	if s.ProxyDNS() == "udp" {
		// The service asks here once, before it takes over any traffic.
		inbounds = append(inbounds, M{"tag": "check-dns", "listen": "127.0.0.1", "port": 19533, "protocol": "dokodemo-door", "settings": M{"address": s.Remote, "port": 53, "network": "udp"}})
	}
	if s.UDP {
		inbounds = append(inbounds, M{"tag": "udp", "listen": lan, "port": 19534, "protocol": "dokodemo-door", "settings": M{"network": "udp", "followRedirect": true}, "streamSettings": M{"sockopt": M{"tproxy": "tproxy"}}, "sniffing": M{"enabled": true, "destOverride": []string{"quic"}, "routeOnly": true}})
	}
	// Global mode never routes by domain. Skip per-flow protocol inspection.
	if s.Mode == "global" {
		for _, in := range inbounds {
			delete(in, "sniffing")
		}
	}
	// DNS generated by Xray carries a separate inbound tag per resolver.
	// These rules precede destination rules, including global mode.
	var routes []M
	add := func(field string, values []string, to string) {
		if len(values) > 0 {
			routes = append(routes, M{"type": "field", field: values, "outboundTag": to})
		}
	}
	// Client traffic. UDP to the node takes its own outbound.
	send := func(to string, match M) {
		if to == "proxy" && s.UDP {
			udp := M{"type": "field", "network": "udp", "outboundTag": "proxy-udp"}
			maps.Copy(udp, match)
			routes = append(routes, udp)
		}
		rest := M{"type": "field", "network": "tcp,udp", "outboundTag": to}
		maps.Copy(rest, match)
		routes = append(routes, rest)
	}
	add("inboundTag", []string{"resolver"}, "dns")
	if relay != "" {
		inbounds = append(inbounds, M{"tag": "relay", "listen": relay, "protocol": "http"})
		add("inboundTag", []string{"relay"}, "proxy")
	}
	add("inboundTag", []string{"check"}, "proxy")
	add("inboundTag", []string{"check-dns", "foreign-dns"}, dnsProxy)
	add("inboundTag", []string{"local-dns"}, "direct")
	add("ip", []string{"geoip:private"}, "direct")
	// Keep the router's hostname and DHCP names on the LAN resolver.
	system := func(names []string) M {
		return M{"address": "127.0.0.1", "tag": "local-dns", "domains": names, "skipFallback": true, "finalQuery": true}
	}
	resolvers := []M{system([]string{"domain:lan", "domain:local", "regexp:^[^.]+$"})}
	names := func(values []string, to string) {
		server := M{"address": s.Local, "tag": "local-dns", "finalQuery": true}
		if to == "proxy" {
			server = M{"address": "tcp://" + s.Remote, "tag": "foreign-dns", "finalQuery": true}
		}
		group := []M{server}
		if to == "direct" {
			// For 8 seconds, Xray lets every lookup of a name wait for the first one, also
			// if its packet was lost. Only another server sends a new packet before that.
			// Names without a record are looked up twice, because Xray counts them as failures.
			group = []M{{"address": s.Local, "tag": "local-dns", "timeoutMs": 2000}, server}
		} else if s.ProxyDNS() == "udp" {
			// Xray opens a connection, and so a REALITY handshake, for each tcp://
			// query. UDP queries share one. TCP covers a lost answer, but its cache is
			// only read after the UDP timeout, so nodes without UDP DNS need TCP alone.
			// Names without an A record also go on to TCP. Xray counts them as failures.
			group = []M{{"address": s.Remote, "tag": "foreign-dns", "timeoutMs": 2000}, server}
		}
		if len(values) > 0 {
			for _, v := range group {
				v["domains"] = values
				v["skipFallback"] = true
			}
			send(to, M{"domain": values})
		}
		resolvers = append(resolvers, group...)
	}
	fallback := "proxy"
	proxied, direct := s.lists()
	for _, l := range []struct {
		list
		to string
	}{{proxied, "proxy"}, {direct, "direct"}} {
		if len(l.domains) > 0 {
			names(l.domains, l.to)
		}
		if len(l.ips) > 0 {
			send(l.to, M{"ip": l.ips})
		}
	}
	// The user's own lists go first.
	for _, port := range slices.Sorted(maps.Keys(servers.Ports)) {
		routes = append(routes, M{"type": "field", "ip": servers.Ports[port], "port": port, "outboundTag": "direct"})
	}
	if len(servers.Names) > 0 {
		// The core finds the servers this way, too, so clients get the same addresses.
		full := make([]string, len(servers.Names))
		for i, name := range servers.Names {
			full[i] = "full:" + name
		}
		resolvers = append(resolvers, system(full))
	}
	if s.Mode == "custom" {
		fallback = s.Default
	}
	if s.Mode == "split" {
		names([]string{"geosite:cn"}, "direct")
		add("ip", []string{"geoip:cn"}, "direct")
	}
	names(nil, fallback)
	send(fallback, nil)
	return M{
		"log":      M{"loglevel": "none"},
		"dns":      M{"servers": resolvers, "queryStrategy": "UseIPv4", "disableFallbackIfMatch": true},
		"routing":  M{"domainStrategy": "AsIs", "rules": routes},
		"inbounds": inbounds,
		"outbounds": append(p.Outbounds(), M{"protocol": "freedom", "tag": "direct"},
			M{"protocol": "dns", "tag": "dns", "settings": M{"rules": []M{
				{"qType": 1, "action": "hijack"},
				{"action": "return", "rcode": 0},
			}}}),
	}, nil
}
