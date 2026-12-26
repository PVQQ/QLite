package engine

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Restore revalidates subscriptions without fetching any remote content.
func ValidSubscriptionURL(uri string) bool {
	return strings.HasPrefix(uri, "https://") && validURL(uri)
}

// ValidBackupNode round-trips saved credentials through the same parsers as
// imports. A backup must not inject unchecked XHTTP options into a core config,
// bypass Lite limits, or silently change an existing ID's connection parameters.
func ValidBackupNode(n Node, group string) bool {
	if n.Port <= 0 || n.Port > 65535 || len(n.Host) > 253 || len(n.Name) > 192 ||
		len(n.Options) > 2048 || len(n.Encryption) > 3500 || len(n.UUID) > 512 {
		return false
	}
	if group != "" && !n.Classic() {
		if ip, e := netip.ParseAddr(n.Host); e == nil && !public(ip) || e != nil && local.MatchString(n.Host) {
			return false
		}
	}
	endpoint := net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
	q := url.Values{}
	for k, v := range map[string]string{
		"sni": n.SNI, "fp": n.Fingerprint, "alpn": n.ALPN, "pcs": n.Pin,
		"pbk": n.Key, "sid": n.ShortID, "spx": n.Spider, "encryption": n.Encryption,
		"type": n.Transport, "path": n.Path, "host": n.HostHeader, "mode": n.Mode, "extra": n.Options,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	q.Set("security", n.Security)
	if n.Security == "" {
		q.Set("security", "reality")
	}
	var line string
	switch n.Kind {
	case "", "trojan":
		scheme := n.Kind
		if scheme == "" {
			scheme = "vless"
			if n.Vision() {
				q.Set("flow", "xtls-rprx-vision")
			}
		}
		u := url.URL{Scheme: scheme, Host: endpoint, User: url.User(n.UUID), RawQuery: q.Encode()}
		line = u.String()
	case "shadowsocks":
		line = "ss://" + base64.RawURLEncoding.EncodeToString([]byte(n.Cipher+":"+n.UUID)) + "@" + endpoint
	case "hysteria":
		q.Set("mport", n.Ports)
		if n.Obfs != "" {
			q.Set("obfs", "salamander")
			q.Set("obfs-password", n.Obfs)
		}
		line = "hy2://" + url.PathEscape(n.UUID) + "@" + endpoint + "?" + q.Encode()
	case "vmess":
		m := M{"id": n.UUID, "add": n.Host, "port": n.Port, "net": n.Transport, "tls": n.Security}
		for _, k := range []string{"path", "host", "mode", "extra", "sni", "fp", "alpn", "pcs"} {
			m[k] = q.Get(k)
		}
		b, _ := json.Marshal(m)
		line = "vmess://" + base64.RawStdEncoding.EncodeToString(b)
	default:
		return false
	}
	parsed, ok := parse(line)
	if !ok {
		return false
	}
	parsed.Name = parsed.label(n.Name)
	if group != "" {
		parsed.ID = group + ":" + parsed.ID
	}
	return parsed == n
}
