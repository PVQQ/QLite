package engine

import (
	"encoding/json"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

// Extra is what a node has beyond VLESS with REALITY and Vision over TCP. All of it
// is empty for those, so that their stored form and their ID stay as they always were.
type Extra struct {
	Kind       string `json:",omitempty"` // trojan, shadowsocks, vmess or hysteria. Empty for VLESS.
	Security   string `json:",omitempty"` // tls or none. Empty for REALITY.
	Flow       string `json:",omitempty"` // none for VLESS without Vision
	Encryption string `json:",omitempty"` // of VLESS itself
	Cipher     string `json:",omitempty"` // of Shadowsocks
	Transport  string `json:",omitempty"` // ws, httpupgrade or xhttp. Empty for plain TCP.
	Path       string `json:",omitempty"`
	HostHeader string `json:",omitempty"`
	Mode       string `json:",omitempty"` // of xhttp
	Options    string `json:",omitempty"` // more settings of xhttp, as JSON
	ALPN       string `json:",omitempty"`
	Pin        string `json:",omitempty"` // SHA-256 of the certificate
	Obfs       string `json:",omitempty"` // password of the Salamander disguise of Hysteria
	Ports      string `json:",omitempty"` // that Hysteria changes between
}

// Classic is true for the only kind of node that earlier versions know, and that the
// page can edit field by field.
func (n Node) Classic() bool { return n.Extra == Extra{} }

// Vision lets the kernel forward HTTPS, which is encrypted already. With anything
// else, this router encrypts every byte. It also does so if VLESS Encryption runs
// inside of REALITY or TLS, because Vision only takes off one of the two.
func (n Node) Vision() bool { return n.Kind == "" && n.Flow == "" }

// needsAES is true if the traffic is encrypted with AES as a rule. Servers choose it
// for TLS, because the client looks like a browser on a fast computer. Where the core
// has the choice, it takes ChaCha20 on processors without AES.
func (n Node) needsAES() bool {
	if n.Kind == "shadowsocks" {
		return strings.Contains(n.Cipher, "aes")
	}
	return n.Security != "none" && (!n.Vision() || n.Encryption != "")
}

// FastAES is true if the processor has instructions for AES and the core uses them.
// The core does not on 32-bit ARM.
var FastAES = sync.OnceValue(func() bool {
	if runtime.GOARCH == "amd64" {
		return true
	}
	info, _ := os.ReadFile("/proc/cpuinfo")
	return runtime.GOARCH == "arm64" && regexp.MustCompile(`(?m)^Features\s*:.* aes( |$)`).Match(info)
})

// Slow is true if this router can only use the node at a small part of its speed.
// Without its own instructions, AES takes four times the work of ChaCha20.
func (n Node) Slow() bool { return n.needsAES() && !FastAES() }

// fits says whether this router should have the node at all. The small routers of the
// Lite profile stay below 10 Mbps with AES.
func (n Node) fits() bool { return Full || !n.needsAES() }

// Shared is true if the node may be behind a CDN, which has the same addresses for
// many sites. Only REALITY rules that out, because it does not work through one.
func (n Node) Shared() bool { return n.Transport != "" && n.Security != "" }

// Protocol describes the node in a few words, which are the same in all languages.
func (n Node) Protocol() string {
	words := []string{map[string]string{"": "VLESS", "trojan": "Trojan", "shadowsocks": "Shadowsocks", "vmess": "VMess", "hysteria": "Hysteria2"}[n.Kind]}
	switch {
	case n.Kind == "shadowsocks":
		words = append(words, n.Cipher)
	case n.Kind == "hysteria":
	case n.Security == "":
		words = append(words, "REALITY")
	case n.Security == "tls":
		words = append(words, "TLS")
	}
	if n.Encryption != "" {
		words = append(words, "Encryption")
	}
	if n.Vision() {
		words = append(words, "Vision")
	}
	if n.Transport != "" {
		words = append(words, map[string]string{"ws": "WebSocket", "httpupgrade": "HTTPUpgrade", "xhttp": "XHTTP"}[n.Transport])
	}
	return strings.Join(words, " · ")
}

// outbound connects to the node. The timeout is in milliseconds, 0 for none.
func (n Node) outbound(tag, flow string, timeout int) M {
	kind, settings := n.Kind, M{"address": n.Host, "port": n.Port}
	switch n.Kind {
	case "":
		kind = "vless"
		settings["id"], settings["encryption"] = n.UUID, "none"
		if n.Encryption != "" {
			settings["encryption"] = n.Encryption
		}
		if n.Vision() {
			settings["flow"] = flow
		}
	case "trojan":
		settings["password"] = n.UUID
	case "shadowsocks":
		settings["method"], settings["password"] = n.Cipher, n.UUID
	case "vmess":
		settings["id"], settings["security"] = n.UUID, "auto"
	case "hysteria":
		settings["version"] = 2
	}
	return M{"protocol": kind, "tag": tag, "settings": settings, "streamSettings": n.stream(timeout)}
}

func (n Node) stream(timeout int) M {
	stream := M{"network": "tcp"}
	if n.Transport != "" {
		stream["network"] = n.Transport
		with := M{"path": n.Path}
		if n.HostHeader != "" {
			with["host"] = n.HostHeader
		}
		if n.Transport == "xhttp" {
			if n.Options != "" {
				_ = json.Unmarshal([]byte(n.Options), &with)
			}
			if with["mode"] = n.Mode; n.Mode == "" {
				with["mode"] = "auto"
			}
		}
		stream[n.Transport+"Settings"] = with
	}
	switch n.Security {
	case "":
		spider := n.Spider
		if _, err := url.Parse(spider); err != nil {
			// Xray crashes on it. The path hardly matters, it is only for visits to a
			// server that turns out not to be the node.
			spider = "/"
		}
		stream["security"] = "reality"
		stream["realitySettings"] = M{"serverName": n.SNI, "fingerprint": clientHello(n.Fingerprint), "publicKey": n.Key, "shortId": n.ShortID, "spiderX": spider}
	case "tls":
		tls := M{"serverName": n.SNI}
		if n.Fingerprint != "" {
			tls["fingerprint"] = clientHello(n.Fingerprint)
		}
		if n.ALPN != "" {
			tls["alpn"] = strings.Split(n.ALPN, ",")
		}
		if n.Pin != "" {
			tls["pinnedPeerCertSha256"] = n.Pin
		}
		stream["security"], stream["tlsSettings"] = "tls", tls
	}
	if n.Kind == "hysteria" {
		n.hysteria(stream)
	} else if timeout > 0 {
		stream["sockopt"] = M{"tcpUserTimeout": timeout}
	}
	return stream
}
