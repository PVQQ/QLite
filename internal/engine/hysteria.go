package engine

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

// hops checks the ports that Hysteria changes between. The core keeps a list of all.
func hops(ports string) bool {
	total := 0
	for _, part := range strings.Split(ports, ",") {
		from, to, isRange := strings.Cut(part, "-")
		a, b := portNumber(from), portNumber(from)
		if isRange {
			b = portNumber(to)
		}
		if a == 0 || b < a {
			return false
		}
		total += b - a + 1
	}
	return total <= 65535
}

// portNumber returns 0 if it is none.
func portNumber(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != s {
		return 0
	}
	return n
}

func parseHysteria(rest string) (n Node, why string) {
	n.Kind, n.Security = "hysteria", "tls"
	rest, name, _ := strings.Cut(rest, "#")
	n.Name, _ = url.PathUnescape(name)
	rest, raw, _ := strings.Cut(rest, "?")
	q, ok := query(raw)
	if !ok {
		return n, Invalid
	}
	rest = strings.TrimSuffix(rest, "/")
	if disguised(q) {
		return n, Unsupported
	}
	// Both the password and the port may be missing.
	at := strings.LastIndexByte(rest, '@')
	var err error
	if n.UUID, err = url.PathUnescape(rest[:max(at, 0)]); err != nil || !printable(n.UUID, 512) {
		return n, Invalid
	}
	host, port, err := net.SplitHostPort(rest[at+1:])
	if err != nil {
		if host, port, err = net.SplitHostPort(rest[at+1:] + ":443"); err != nil {
			return n, Invalid
		}
	}
	// The ports to change between are in the address or in a parameter.
	ports := strings.ReplaceAll(q.Get("mport"), ":", "-")
	if strings.ContainsAny(port, ",-") {
		ports = port
		port = port[:strings.IndexAny(port, ",-")]
	}
	if !n.address(host, port) {
		return n, Invalid
	}
	if ports != "" && ports != port {
		if len(ports) > 256 || !hops(ports) {
			return n, Invalid
		}
		n.Ports = ports
	}
	switch q.Get("obfs") {
	case "", "none":
	case "salamander":
		if n.Obfs = q.Get("obfs-password"); len(n.Obfs) < 4 || !printable(n.Obfs, 512) {
			return n, Invalid
		}
	default:
		return n, Unsupported
	}
	if why = n.security(q, "tls"); why == "" && n.Security != "tls" {
		why = Unsupported
	}
	// It is always HTTP/3, whatever the link says.
	n.ALPN, n.Fingerprint = "", ""
	return n, why
}

// hysteria completes the settings of the transport.
func (n Node) hysteria(stream M) {
	stream["network"], stream["hysteriaSettings"] = "hysteria", M{"version": 2, "auth": n.UUID}
	var masks []M
	if n.Obfs != "" {
		masks = append(masks, M{"type": "salamander", "settings": M{"password": n.Obfs}})
	}
	if n.Ports != "" {
		// It opens the connection itself, and so has to be the last one.
		masks = append(masks, M{"type": "udphop", "settings": M{"mode": "intervalRemote", "remotePorts": n.Ports}})
	}
	if masks != nil {
		stream["finalmask"] = M{"udp": masks}
	}
}
