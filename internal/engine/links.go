package engine

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Why a link was left out.
const (
	Invalid     = "invalid"     // broken or incomplete
	Unsupported = "unsupported" // a protocol or an option that Q Lite does not have
	Insecure    = "insecure"    // would not check the certificate, or not encrypt at all
	TooSlow     = "slow"        // see fits
	Duplicate   = "duplicate"
	OverLimit   = "limit"
)

func parse(line string) (Node, bool) {
	n, why := parseLink(line)
	return n, why == ""
}

// parseLink reads a link as clients share it. The reason is empty for a good one.
func parseLink(line string) (n Node, why string) {
	scheme, rest, _ := strings.Cut(line, "://")
	switch strings.ToLower(scheme) {
	case "vless":
		n, why = parseVLESS(line)
	case "trojan":
		n, why = parseTrojan(line)
	case "ss":
		n, why = parseShadowsocks(rest)
	case "vmess":
		n, why = parseVMess(rest)
	case "hysteria2", "hy2":
		n, why = parseHysteria(rest)
	case "hysteria", "tuic", "anytls", "naive", "naive+https", "mieru", "mierus", "juicity", "ssr", "snell", "wireguard", "wg", "socks", "socks5", "http", "https":
		return Node{}, Unsupported
	default:
		return Node{}, Invalid
	}
	if why != "" {
		return Node{}, why
	}
	if !n.fits() {
		return Node{}, TooSlow
	}
	n.Name = n.label(n.Name)
	n.ID = n.id()
	return n, ""
}

// label returns a name that is safe to show, also on a screenshot.
func (n Node) label(name string) string {
	name = strings.TrimSpace(name)
	lower := strings.ToLower(name)
	leaks := func(secret string) bool {
		// Shadowsocks may have several in one.
		return slices.ContainsFunc(strings.Split(strings.ToLower(secret), ":"), func(part string) bool {
			return len(part) >= 6 && strings.Contains(lower, part)
		})
	}
	if name == "" || !utf8.ValidString(name) || len(name) > 192 || strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.Contains(name, "://") || leaks(n.UUID) || leaks(n.Key) || leaks(n.Obfs) {
		kind, _, _ := strings.Cut(n.Protocol(), " ")
		return fmt.Sprintf("%s · %d", kind, n.Port)
	}
	return name
}

// Renamed returns a copy that belongs to no subscription.
func (n Node) Renamed(name string) Node {
	n.Name = n.label(name)
	n.ID = n.id()
	return n
}

func printable(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// address reads the server. A name goes to the core as it is.
func (n *Node) address(host, port string) bool {
	n.Host = strings.ToLower(host)
	if !domain(n.Host) && net.ParseIP(n.Host) == nil {
		return false
	}
	var err error
	n.Port, err = strconv.Atoi(port)
	return err == nil && n.Port >= 1 && n.Port <= 65535
}

// query reads the parameters. A repeated one is ambiguous.
func query(raw string) (url.Values, bool) {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, false
	}
	for _, v := range q {
		if len(v) != 1 {
			return nil, false
		}
	}
	return q, true
}

// disguised is true if the link asks for one that the server expects, too.
func disguised(q url.Values) bool {
	v := q.Get("fm")
	return v != "" && v != "{}" && v != "null"
}

func first(q url.Values, names ...string) string {
	for _, name := range names {
		if v := q.Get(name); v != "" {
			return v
		}
	}
	return ""
}

func parseVLESS(line string) (n Node, why string) {
	u, err := url.Parse(line)
	if err != nil || u.User == nil || !uuid.MatchString(u.User.Username()) || (u.Path != "" && u.Path != "/") {
		return n, Invalid
	}
	if _, p := u.User.Password(); p {
		return n, Invalid
	}
	q, ok := query(u.RawQuery)
	if !ok || !n.address(u.Hostname(), u.Port()) {
		return n, Invalid
	}
	n.Name, n.UUID = u.Fragment, strings.ToLower(u.User.Username())
	switch v := q.Get("encryption"); {
	case v == "" || v == "none":
	case validEncryption(v):
		n.Encryption = v
	default:
		return n, Invalid
	}
	if why = n.transport(q.Get("type"), q.Get("headerType"), q.Get("path"), q.Get("host"), q.Get("mode"), extra(q.Get("extra"), padding(q))); why != "" {
		return n, why
	}
	if why = n.security(q, "none"); why != "" {
		return n, why
	}
	switch q.Get("flow") {
	case "", "none":
		n.Flow = "none"
	case "xtls-rprx-vision", "xtls-rprx-vision-udp443":
		// Without its own encryption, Vision works only right inside of TLS or REALITY.
		if n.Transport != "" {
			return n, Unsupported
		}
	default:
		return n, Unsupported
	}
	if n.Security == "none" && n.Encryption == "" {
		return n, Insecure
	}
	if disguised(q) && !n.Classic() {
		return n, Unsupported
	}
	return n, ""
}

func parseTrojan(line string) (n Node, why string) {
	u, err := url.Parse(line)
	if err != nil || u.User == nil || (u.Path != "" && u.Path != "/") {
		return n, Invalid
	}
	q, ok := query(u.RawQuery)
	if !ok || !n.address(u.Hostname(), u.Port()) {
		return n, Invalid
	}
	n.Kind, n.Name, n.UUID = "trojan", u.Fragment, secret(u.User)
	if n.UUID == "" || !printable(n.UUID, 512) {
		return n, Invalid
	}
	if q.Get("flow") != "" || disguised(q) {
		return n, Unsupported
	}
	if why = n.transport(q.Get("type"), q.Get("headerType"), q.Get("path"), q.Get("host"), q.Get("mode"), extra(q.Get("extra"), padding(q))); why != "" {
		return n, why
	}
	if why = n.security(q, "tls"); why != "" {
		return n, why
	}
	if n.Security == "none" {
		return n, Insecure
	}
	return n, ""
}

// secret returns the whole part before the @. A password may contain a colon.
func secret(u *url.Userinfo) string {
	if p, ok := u.Password(); ok {
		return u.Username() + ":" + p
	}
	return u.Username()
}

// The ciphers that the core has, and the length of the keys for those of 2022.
var ciphers = map[string]int{
	"aes-128-gcm": 0, "aes-256-gcm": 0, "chacha20-ietf-poly1305": 0, "xchacha20-ietf-poly1305": 0,
	"2022-blake3-aes-128-gcm": 16, "2022-blake3-aes-256-gcm": 32, "2022-blake3-chacha20-poly1305": 32,
}

func parseShadowsocks(rest string) (n Node, why string) {
	rest, name, _ := strings.Cut(rest, "#")
	n.Kind, n.Security = "shadowsocks", "none"
	n.Name, _ = url.PathUnescape(name)
	rest, raw, _ := strings.Cut(rest, "?")
	q, ok := query(raw)
	if !ok {
		return n, Invalid
	}
	// The core could use some of these, but hardly any other client does.
	other := func(name string, plain ...string) bool { return !slices.Contains(plain, q.Get(name)) }
	if other("plugin", "") || other("type", "", "tcp", "raw") || other("security", "", "none") || other("headerType", "", "none") || disguised(q) {
		return n, Unsupported
	}
	rest = strings.TrimSuffix(rest, "/")
	at := strings.LastIndexByte(rest, '@')
	if at < 0 {
		// The old form encodes everything.
		b, ok := unbase64(rest)
		if !ok {
			return n, Invalid
		}
		rest = string(b)
		if at = strings.LastIndexByte(rest, '@'); at < 0 {
			return n, Invalid
		}
		rest = url.PathEscape(rest[:at]) + rest[at:]
		at = strings.LastIndexByte(rest, '@')
	}
	user, err := url.PathUnescape(rest[:at])
	if err != nil {
		return n, Invalid
	}
	if !strings.Contains(user, ":") {
		b, ok := unbase64(user)
		if !ok {
			return n, Invalid
		}
		user = string(b)
	}
	host, port, err := net.SplitHostPort(rest[at+1:])
	if err != nil || !n.address(host, port) {
		return n, Invalid
	}
	n.Cipher, n.UUID, _ = strings.Cut(user, ":")
	n.Cipher = strings.ToLower(n.Cipher)
	switch n.Cipher {
	case "chacha20-poly1305":
		n.Cipher = "chacha20-ietf-poly1305"
	case "xchacha20-poly1305":
		n.Cipher = "xchacha20-ietf-poly1305"
	case "none", "plain":
		return n, Insecure
	}
	size, known := ciphers[n.Cipher]
	if !known {
		return n, Unsupported
	}
	if n.UUID == "" || !printable(n.UUID, 512) {
		return n, Invalid
	}
	if size > 0 {
		// Several keys lead through a relay, which this cipher does not have.
		keys := strings.Split(n.UUID, ":")
		if len(keys) > 1 && strings.Contains(n.Cipher, "chacha20") {
			return n, Unsupported
		}
		for _, key := range keys {
			if b, err := base64.StdEncoding.DecodeString(key); err != nil || len(b) != size {
				return n, Invalid
			}
		}
	}
	return n, ""
}

func parseVMess(rest string) (n Node, why string) {
	b, ok := unbase64(strings.TrimSpace(rest))
	if !ok {
		// The form with an @ is rare, and so are clients that read it.
		return n, map[bool]string{true: Unsupported, false: Invalid}[strings.Contains(rest, "@")]
	}
	var fields map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if d.Decode(&fields) != nil {
		return n, Invalid
	}
	// Clients write numbers with and without quotes.
	get := func(key string) string {
		switch v := fields[key].(type) {
		case string:
			return strings.TrimSpace(v)
		case json.Number:
			return v.String()
		case bool:
			return strconv.FormatBool(v)
		}
		return ""
	}
	n.Kind, n.Name, n.UUID = "vmess", get("ps"), strings.ToLower(get("id"))
	if !uuid.MatchString(n.UUID) || !n.address(get("add"), get("port")) {
		return n, Invalid
	}
	if aid := get("aid"); aid != "" && aid != "0" {
		return n, Unsupported
	}
	// The cipher in "scy" is up to the client. The core takes the best one for this router.
	header, mode, options := "", get("mode"), get("extra")
	switch get("net") {
	case "", "tcp", "raw":
		header = get("type")
	case "xhttp", "splithttp":
		// Some panels put the mode there, and the settings next to everything else.
		if kind := get("type"); mode == "" && kind != "none" && kind != get("net") {
			mode = kind
		}
		if inner, ok := fields["extra"].(map[string]any); ok {
			b, _ := json.Marshal(inner)
			options = string(b)
		}
		options = extra(options, fields)
	}
	if why = n.transport(get("net"), header, get("path"), get("host"), mode, options); why != "" {
		return n, why
	}
	q := url.Values{}
	for _, key := range []string{"sni", "fp", "alpn", "allowInsecure", "insecure", "pcs", "vcn", "ech"} {
		q.Set(key, get(key))
	}
	if _, ok := fields["fm"].(map[string]any); ok || disguised(url.Values{"fm": {get("fm")}}) {
		return n, Unsupported
	}
	if tls := get("tls"); tls != "" {
		q.Set("security", tls)
	}
	return n, n.security(q, "none")
}

func unbase64(s string) ([]byte, bool) {
	s = strings.TrimRight(strings.NewReplacer("-", "+", "_", "/").Replace(s), "=")
	b, err := base64.RawStdEncoding.DecodeString(s)
	return b, err == nil && utf8.Valid(b)
}

func (n *Node) transport(kind, header, path, host, mode, options string) (why string) {
	switch kind {
	case "", "tcp", "raw":
		if header != "" && header != "none" {
			return Unsupported
		}
		return ""
	case "ws", "httpupgrade", "xhttp":
		n.Transport = kind
	case "splithttp":
		n.Transport = "xhttp"
	default:
		return Unsupported
	}
	if n.Path = path; !strings.HasPrefix(path, "/") {
		n.Path = "/" + path
	}
	// Some panels list several names. The first one is as good as the others.
	host, _, _ = strings.Cut(strings.ToLower(host), ",")
	if n.HostHeader = strings.TrimSpace(host); n.HostHeader != "" && !domain(n.HostHeader) && net.ParseIP(n.HostHeader) == nil {
		return Invalid
	}
	if !printable(n.Path, 1024) {
		return Invalid
	}
	if _, err := url.Parse(n.Path); err != nil {
		return Invalid
	}
	if n.Transport != "xhttp" {
		return ""
	}
	switch mode {
	case "", "auto":
	case "packet-up", "stream-up", "stream-one":
		n.Mode = mode
	default:
		return Invalid
	}
	n.Options, why = xhttpOptions(options)
	return why
}

// What a link may say about xhttp. The first ones are for clients and the last ones
// for servers. The others would send the traffic somewhere else or change its form,
// which the server has to know.
var (
	xhttpClient  = []string{"xPaddingBytes", "scMaxEachPostBytes", "scMinPostsIntervalMs", "noGRPCHeader", "xmux"}
	xhttpForeign = []string{"downloadSettings", "headers", "xPaddingObfsMode", "sessionIDPlacement", "seqPlacement", "uplinkDataPlacement", "uplinkHTTPMethod"}
	xhttpServer  = []string{"noSSEHeader", "scMaxBufferedPosts", "scStreamUpServerSecs", "serverMaxHeaderBytes", "path", "host", "mode"}
)

var xhttpDefaults = M{"xPaddingKey": "x_padding", "xPaddingHeader": "X-Padding", "xPaddingPlacement": "queryInHeader", "xPaddingMethod": "repeat-x",
	"sessionIDPlacement": "path", "seqPlacement": "path", "uplinkHTTPMethod": "POST", "uplinkDataPlacement": "auto"}

// extra adds the settings of xhttp that a link has outside of the field for them.
func extra(raw string, outside M) string {
	in := M{}
	if raw != "" {
		d := json.NewDecoder(strings.NewReader(raw))
		d.UseNumber()
		if d.Decode(&in) != nil {
			return raw
		}
		if in == nil {
			in = M{}
		}
	}
	for _, key := range slices.Concat(xhttpClient, xhttpForeign) {
		if v := outside[key]; v != nil && in[key] == nil {
			in[key] = v
		}
	}
	if v := outside["x_padding_bytes"]; v != nil && in["xPaddingBytes"] == nil {
		in["xPaddingBytes"] = v
	}
	if len(in) == 0 {
		return ""
	}
	b, _ := json.Marshal(in)
	return string(b)
}

func padding(q url.Values) M {
	if v := q.Get("x_padding_bytes"); v != "" {
		return M{"x_padding_bytes": v}
	}
	return nil
}

// between reads a number or a range, in the form that the core uses.
func between(v any, limit int) (from, to int, ok bool) {
	a, b, isRange := strings.Cut(fmt.Sprint(v), "-")
	from, e := strconv.Atoi(a)
	if to = from; isRange {
		var err error
		if to, err = strconv.Atoi(b); err != nil {
			return 0, 0, false
		}
	}
	return min(from, to), max(from, to), e == nil && min(from, to) >= 0 && max(from, to) <= limit
}

// empty is true for a setting that is only there to say that it is off.
func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case bool:
		return !v
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	}
	return v == "" || v == json.Number("0")
}

// xhttpOptions keeps the settings that only tune the transport, within limits. The
// core makes the padding in memory, for example, however long it is.
func xhttpOptions(raw string) (string, string) {
	if raw == "" || raw == "null" {
		return "", ""
	}
	var in map[string]any
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	if len(raw) > 2048 || d.Decode(&in) != nil {
		return "", Invalid
	}
	out := M{}
	set := func(m M, key string, v any, limit int) bool {
		from, to, ok := between(v, limit)
		if ok && to > 0 {
			m[key] = fmt.Sprintf("%d-%d", from, to)
		}
		return ok
	}
	for key, v := range in {
		if empty(v) || v == xhttpDefaults[key] || slices.Contains(xhttpServer, key) {
			continue
		}
		ok := true
		switch key {
		case "xPaddingBytes":
			ok = set(out, key, v, 65536)
		case "scMaxEachPostBytes":
			// Each one waits in memory. The server takes smaller ones, too.
			from, to, valid := between(v, 100000000)
			if ok = valid; to > 0 {
				out[key] = fmt.Sprintf("%d-%d", min(from, 1000000), min(to, 1000000))
			}
		case "scMinPostsIntervalMs":
			ok = set(out, key, v, 60000)
		case "noGRPCHeader":
			_, ok = v.(bool)
			out[key] = v
		case "xmux":
			mux, isMap := v.(map[string]any)
			if !isMap {
				return "", Invalid
			}
			why := ""
			if out[key], why = xmux(mux, set); why != "" {
				return "", why
			}
		default:
			return "", Unsupported
		}
		if !ok {
			return "", Invalid
		}
	}
	for _, key := range []string{"xPaddingBytes", "scMaxEachPostBytes"} {
		if v, ok := out[key].(string); ok && strings.HasPrefix(v, "0-") {
			return "", Invalid
		}
	}
	if len(out) == 0 {
		return "", ""
	}
	b, _ := json.Marshal(out)
	return string(b), ""
}

// xmux says how many connections xhttp shares, and for how long.
func xmux(in map[string]any, set func(m M, key string, v any, limit int) bool) (M, string) {
	out := M{}
	for key, v := range in {
		switch key {
		case "maxConcurrency", "maxConnections", "cMaxReuseTimes", "hMaxRequestTimes", "hMaxReusableSecs":
			if !set(out, key, v, 1000000) {
				return nil, Invalid
			}
		case "hKeepAlivePeriod":
			// The only one that is not a range. A negative number turns it off.
			seconds, err := strconv.Atoi(fmt.Sprint(v))
			if err != nil || seconds < -1 || seconds > 86400 {
				return nil, Invalid
			}
			out[key] = seconds
		default:
			if !empty(v) {
				return nil, Unsupported
			}
		}
	}
	if out["maxConcurrency"] != nil && out["maxConnections"] != nil {
		return nil, Invalid
	}
	return out, ""
}

func (n *Node) security(q url.Values, fallback string) (why string) {
	kind := q.Get("security")
	if kind == "" {
		kind = fallback
	}
	n.Fingerprint = strings.ToLower(q.Get("fp"))
	switch n.Fingerprint {
	case "":
		n.Fingerprint = "chrome"
	case "chrome", "safari", "firefox", "ios", "edge", "android", "random", "randomized", "qq", "360":
	default:
		return Invalid
	}
	n.SNI = strings.ToLower(first(q, "sni", "servername", "peer"))
	switch kind {
	case "none":
		n.Security, n.Fingerprint, n.SNI = "none", "", ""
		return ""
	case "reality":
		if n.Transport == "ws" || n.Transport == "httpupgrade" {
			return Unsupported
		}
		return n.reality(q)
	case "tls":
	default:
		return Unsupported
	}
	n.Security = "tls"
	if q.Get("ech") != "" {
		// Without it, the name would be visible although the link hides it.
		return Unsupported
	}
	if q.Get("vcn") != "" {
		return Unsupported
	}
	insecure := strings.ToLower(first(q, "allowInsecure", "insecure", "allow_insecure"))
	if n.Pin = strings.ToLower(strings.ReplaceAll(first(q, "pcs", "pinSHA256"), ":", "")); n.Pin != "" {
		// More than one while the server changes its certificate.
		for _, pin := range strings.Split(n.Pin, ",") {
			if b, err := hex.DecodeString(pin); err != nil || len(b) != 32 {
				return Invalid
			}
		}
	} else if insecure != "" && insecure != "0" && insecure != "false" {
		// The core has no such option anymore, and anybody on the way could read along.
		return Insecure
	}
	if n.SNI == "" {
		if n.SNI = n.HostHeader; !domain(n.SNI) {
			n.SNI = n.Host
		}
	}
	if !domain(n.SNI) && net.ParseIP(n.SNI) == nil {
		return Invalid
	}
	if v := q.Get("alpn"); v != "" {
		for _, p := range strings.Split(v, ",") {
			if p != "h3" && p != "h2" && p != "http/1.1" {
				return Invalid
			}
		}
		n.ALPN = v
	}
	if n.Transport == "ws" || n.Transport == "httpupgrade" {
		// Panels add h2 although these cannot work with it. The core knows what to ask for.
		n.ALPN = ""
	}
	return ""
}

func (n *Node) reality(q url.Values) string {
	if !domain(n.SNI) {
		return Invalid
	}
	n.Key = strings.TrimRight(q.Get("pbk"), "=")
	p, err := base64.RawURLEncoding.Strict().DecodeString(n.Key)
	if err != nil || len(p) != 32 || bytes.Equal(p, make([]byte, 32)) {
		return Invalid
	}
	n.ShortID = q.Get("sid")
	if _, err = hex.DecodeString(n.ShortID); err != nil || len(n.ShortID) > 16 {
		return Invalid
	}
	if n.Spider = q.Get("spx"); n.Spider == "" {
		n.Spider = "/"
	}
	if !strings.HasPrefix(n.Spider, "/") || len(n.Spider) > 512 || strings.IndexFunc(n.Spider, unicode.IsControl) >= 0 {
		return Invalid
	}
	return ""
}

// validEncryption checks the value that "xray vlessenc" prints for clients, as strictly
// as the core does. It would not start.
func validEncryption(s string) bool {
	parts := strings.Split(s, ".")
	if len(s) > 3500 || len(parts) < 4 || parts[0] != "mlkem768x25519plus" ||
		!slices.Contains([]string{"native", "xorpub", "random"}, parts[1]) || (parts[2] != "0rtt" && parts[2] != "1rtt") {
		return false
	}
	// First come the lengths of the padding and the pauses in turn, each with its odds.
	parts = parts[3:]
	total := 0
	for i := 0; len(parts) > 0 && len(parts[0]) < 20; i++ {
		var v [3]int
		numbers := strings.Split(parts[0], "-")
		if len(numbers) != 3 {
			return false
		}
		for k, number := range numbers {
			var err error
			if v[k], err = strconv.Atoi(number); err != nil || v[k] > 65535 {
				return false
			}
		}
		if i == 0 && (v[0] < 100 || v[1] < 35 || v[2] < 35) {
			return false
		}
		if i%2 == 0 {
			total += max(v[1], v[2])
		}
		parts = parts[1:]
	}
	// Then the keys. Several lead through relays.
	for _, part := range parts {
		b, err := base64.RawURLEncoding.DecodeString(part)
		if err != nil || len(b) != 32 && !mlkemKey(b) {
			return false
		}
	}
	return len(parts) > 0 && total <= 65553
}

// mlkemKey checks a public key of ML-KEM-768 as FIPS 203 asks for: 768 numbers of 12
// bits below 3329, and a seed.
func mlkemKey(b []byte) bool {
	if len(b) != 1184 {
		return false
	}
	for i := 0; i < 1152; i += 3 {
		if int(b[i])|int(b[i+1]&15)<<8 >= 3329 || int(b[i+1]>>4)|int(b[i+2])<<4 >= 3329 {
			return false
		}
	}
	return true
}
