// Package engine contains the platform-independent Q Lite configuration logic.
package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxBytes = 1 << 20

var (
	uuid     = regexp.MustCompile("(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")
	label    = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	ErrNodes = errors.New("nodes")
	ErrSize  = errors.New("size")
	ErrURL   = errors.New("url")
	ErrFetch = errors.New("fetch")
)

type Node struct {
	ID, Name, Host, UUID, Key, SNI, ShortID, Fingerprint, Spider string
	Port                                                         int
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
func parse(line string) (n Node, ok bool) {
	u, e := url.Parse(line)
	if e != nil || u.Scheme != "vless" || u.User == nil || !uuid.MatchString(u.User.Username()) || (u.Path != "" && u.Path != "/") {
		return
	}
	if _, p := u.User.Password(); p {
		return
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return
	}
	for _, v := range q {
		if len(v) != 1 {
			return
		}
	}
	if q.Get("security") != "reality" || q.Get("flow") != "xtls-rprx-vision" {
		return
	}
	switch q.Get("type") {
	case "", "tcp", "raw":
	default:
		return
	}
	switch q.Get("encryption") {
	case "", "none":
	default:
		return
	}
	switch q.Get("headerType") {
	case "", "none":
	default:
		return
	}
	n.Host = strings.ToLower(u.Hostname())
	if !domain(n.Host) && net.ParseIP(n.Host) == nil {
		return
	}
	n.Port, e = strconv.Atoi(u.Port())
	if e != nil || n.Port < 1 || n.Port > 65535 {
		return
	}
	n.UUID = strings.ToLower(u.User.Username())
	n.SNI = strings.ToLower(q.Get("sni"))
	if n.SNI == "" {
		n.SNI = strings.ToLower(q.Get("servername"))
	}
	if !domain(n.SNI) {
		return
	}
	n.Key = strings.TrimRight(q.Get("pbk"), "=")
	p, e := base64.RawURLEncoding.Strict().DecodeString(n.Key)
	if e != nil || len(p) != 32 || bytes.Equal(p, make([]byte, 32)) {
		return
	}
	n.ShortID = q.Get("sid")
	if _, e = hex.DecodeString(n.ShortID); e != nil || len(n.ShortID) > 16 {
		return
	}
	n.Fingerprint = strings.ToLower(q.Get("fp"))
	switch n.Fingerprint {
	case "":
		n.Fingerprint = "chrome"
	case "chrome", "safari", "firefox", "ios", "edge", "android", "random", "randomized", "qq", "360":
	default:
		return
	}
	n.Spider = q.Get("spx")
	if n.Spider == "" {
		n.Spider = "/"
	}
	if !strings.HasPrefix(n.Spider, "/") || len(n.Spider) > 512 || strings.IndexFunc(n.Spider, unicode.IsControl) >= 0 {
		return
	}
	n.Name = strings.TrimSpace(u.Fragment)
	if n.Name == "" || !utf8.ValidString(n.Name) || len(n.Name) > 192 || strings.IndexFunc(n.Name, unicode.IsControl) >= 0 || strings.Contains(n.Name, "://") || strings.Contains(n.Name, n.UUID) || strings.Contains(n.Name, n.Key) {
		n.Name = fmt.Sprintf("VLESS · %d", n.Port)
	}
	n.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%s", n.Host, n.UUID, n.Port, n.SNI, n.ShortID, n.Key, n.Fingerprint, n.Spider))))[:24]
	return n, true
}

func ParseNodes(body []byte) (nodes []Node, skipped int, err error) {
	if len(body) > MaxBytes {
		return nil, 0, ErrSize
	}
	data := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if !strings.Contains(data, "://") {
		encoded := strings.NewReplacer("-", "+", "_", "/", " ", "", "\t", "", "\r", "", "\n", "").Replace(data)
		decoded, e := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
		if e != nil {
			return nil, 0, ErrNodes
		}
		data = string(decoded)
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(line) > 4096 {
			skipped++
			continue
		}
		n, ok := parse(line)
		if !ok || seen[n.ID] {
			skipped++
			continue
		}
		if len(nodes) >= 256 {
			return nil, 0, ErrSize
		}
		seen[n.ID] = true
		nodes = append(nodes, n)
	}
	if len(nodes) == 0 {
		return nil, skipped, ErrNodes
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
