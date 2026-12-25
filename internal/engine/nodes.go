// Package engine contains the platform-independent Q Lite configuration logic.
package engine

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const MaxBytes = 1 << 20

var (
	uuid  = regexp.MustCompile("(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
	label = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	// Names that only a router answers, and addresses that are written differently.
	local    = regexp.MustCompile(`\.(lan|local|localdomain|localhost|home|internal|home\.arpa|x?[0-9a-f]*[0-9])$`)
	ErrSize  = errors.New("size")
	ErrURL   = errors.New("url")
	ErrFetch = errors.New("fetch")
)

type Node struct {
	ID, Name, Host, UUID, Key, SNI, ShortID, Fingerprint, Spider string
	Port                                                         int
	Extra
}

// clientHello replaces fingerprints that cannot be relied on for REALITY. The
// android and 360 presets have no TLS 1.3. The random ones are drawn once at
// startup and may pick a hello that newer servers refuse until the next restart.
// Stored nodes keep their original value, so their IDs do not change.
func clientHello(name string) string {
	switch name {
	case "android", "360", "random", "randomized":
		return "chrome"
	}
	return name
}

func domain(s string) bool {
	if len(s) > 253 || !strings.Contains(s, ".") || net.ParseIP(s) != nil {
		return false
	}
	for _, v := range strings.Split(s, ".") {
		if !label.MatchString(v) {
			return false
		}
	}
	return true
}

// id stands for the connection parameters. Nodes that earlier versions know keep the
// one they have, because it is what the settings refer to.
func (n Node) id() string {
	text := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%s", n.Host, n.UUID, n.Port, n.SNI, n.ShortID, n.Key, n.Fingerprint, n.Spider)
	if !n.Classic() {
		n.ID, n.Name = "", ""
		b, _ := json.Marshal(n)
		text = string(b)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))[:24]
}

// Skipped counts the links that were left out, for each reason.
type Skipped map[string]int

func (s Skipped) Total() (n int) {
	for _, v := range s {
		n += v
	}
	return n
}

// NoNodes says why there was nothing to import.
type NoNodes struct{ Skipped }

func (NoNodes) Error() string { return "nodes" }

const groupLimit = 256

// ParseNodes reads links, as they are or in Base64. There is space for as many nodes
// as room says. Those from a subscription may not lead into the LAN.
func ParseNodes(body []byte, subscription bool, room int) (nodes []Node, skipped Skipped, err error) {
	skipped = Skipped{}
	if len(body) > MaxBytes {
		return nil, skipped, ErrSize
	}
	data := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if !strings.Contains(data, "://") {
		encoded := strings.NewReplacer("-", "+", "_", "/", " ", "", "\t", "", "\r", "", "\n", "").Replace(data)
		decoded, e := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
		if e != nil {
			return nil, skipped, NoNodes{}
		}
		data = string(decoded)
	}
	seen := map[string]bool{}
	classic := 0
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > 4096 {
			skipped[Invalid]++
			continue
		}
		n, why := parseLink(line)
		if why == "" && seen[n.ID] {
			why = Duplicate
		}
		if why == "" && subscription && !n.Classic() {
			// A plain WebSocket would be a request that the link has made up.
			if ip, e := netip.ParseAddr(n.Host); e == nil && !public(ip) || e != nil && local.MatchString(n.Host) {
				why = Unsupported
			}
		}
		if why != "" {
			skipped[why]++
			continue
		}
		if n.Classic() {
			if classic++; classic > groupLimit {
				return nil, skipped, ErrSize
			}
		}
		seen[n.ID] = true
		nodes = append(nodes, n)
	}
	// Subscriptions that had space when only the classic nodes counted keep them all.
	others := max(0, min(room, groupLimit)-classic)
	nodes = slices.DeleteFunc(nodes, func(n Node) bool {
		if n.Classic() {
			return false
		}
		if others == 0 {
			skipped[OverLimit]++
			return true
		}
		others--
		return false
	})
	if len(nodes) == 0 {
		return nil, skipped, NoNodes{skipped}
	}
	return
}

// Resolve once per dial. Never send subscription requests to LAN or link-local services.
func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, block := range []string{"100.64.0.0/10", "198.18.0.0/15", "192.0.0.0/24", "240.0.0.0/4", "64:ff9b::/96", "2002::/16"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return false
		}
	}
	return true
}
func dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil {
		return nil, ErrURL
	}
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if e != nil {
		return nil, ErrFetch
	}
	d := &net.Dialer{Timeout: 4 * time.Second}
	for _, ip := range ips {
		if public(ip) {
			c, e := d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if e == nil {
				return c, nil
			}
		}
	}
	return nil, ErrFetch
}

// ErrProxy says that a download may only use the node, but the service is off.
var ErrProxy = errors.New("needProxy")

// Route says how a download leaves the router. The socket is an HTTP proxy that
// leads to the node, empty while the service is off.
type Route struct {
	Mode, Socket string
	Limit        time.Duration
}

// Get fetches a file. In auto mode the node goes first, because it reaches more.
// But a server that moved is the very reason to update a subscription, so the
// router tries by itself if that fails.
func (r Route) Get(uri string, limit int64) ([]byte, error) {
	if !validURL(uri) {
		return nil, ErrURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.Limit)
	defer cancel()
	if r.Mode == "proxy" && r.Socket == "" {
		return nil, ErrProxy
	}
	if r.Mode != "direct" && r.Socket != "" {
		via := ctx
		if r.Mode == "auto" {
			// A node that answers and then stalls must leave time for the rest.
			var stop context.CancelFunc
			via, stop = context.WithTimeout(ctx, r.Limit*2/3)
			defer stop()
		}
		data, err := download(via, uri, limit, r.Socket)
		if err == nil || r.Mode == "proxy" || err == ErrSize {
			return data, err
		}
	}
	return download(ctx, uri, limit, "")
}

func validURL(uri string) bool {
	u, e := url.Parse(uri)
	return e == nil && len(uri) <= 4096 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

// download uses the HTTP proxy at the socket if there is one. The node resolves
// the name then, so the check for private addresses does not apply.
func download(ctx context.Context, uri string, limit int64, socket string) ([]byte, error) {
	req, e := http.NewRequestWithContext(ctx, "GET", uri, nil)
	if e != nil {
		return nil, ErrURL
	}
	req.Header.Set("User-Agent", "v2rayN/7.12.0 Q-Lite")
	transport := &http.Transport{
		DialContext: dialPublic, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
	}
	if socket != "" {
		// Xray accepts at once. Only the handshake shows whether the node answers.
		transport.TLSHandshakeTimeout = 6 * time.Second
		transport.Proxy = http.ProxyURL(&url.URL{Scheme: "http", Host: "node"})
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		}
	}
	c := http.Client{Transport: transport, CheckRedirect: func(r *http.Request, prev []*http.Request) error {
		if len(prev) > 3 || r.URL.Scheme != "https" || r.URL.User != nil {
			return ErrURL
		}
		return nil
	}}
	res, e := c.Do(req)
	if e != nil {
		return nil, ErrFetch
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, ErrFetch
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if e != nil {
		return nil, ErrFetch
	}
	if int64(len(b)) > limit {
		return nil, ErrSize
	}
	return b, nil
}

// ManualNode uses the same validation and canonical node ID as a VLESS link.
func ManualNode(n Node) (Node, bool) {
	host := strings.TrimSpace(n.Host)
	if net.ParseIP(host) == nil && !domain(strings.ToLower(host)) {
		return Node{}, false
	}
	if !uuid.MatchString(n.UUID) || n.Port < 1 || n.Port > 65535 {
		return Node{}, false
	}
	q := url.Values{"security": {"reality"}, "flow": {"xtls-rprx-vision"}, "type": {"tcp"},
		"pbk": {n.Key}, "sid": {n.ShortID}, "sni": {n.SNI}, "fp": {n.Fingerprint}, "spx": {n.Spider}}
	u := url.URL{Scheme: "vless", User: url.User(n.UUID), Host: net.JoinHostPort(host, strconv.Itoa(n.Port)), RawQuery: q.Encode(), Fragment: n.Name}
	if len(u.String()) > 4096 {
		return Node{}, false
	}
	return parse(u.String())
}
