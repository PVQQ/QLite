package main

import (
	"io"
	"net"
	"time"
)

// ipv6State says what the rules for IPv6 do now. The script firewall6 explains the
// words. Empty means that there are none.
func ipv6State() string {
	switch v := text(runtimeDir + "/ipv6"); v {
	case "direct", "block", "tcp", "proxy", "node", "off", "unprotected":
		return v
	}
	return ""
}

var answersIPv6 = func() bool { return tcpDNSAnswers("127.0.0.1:19535", 2, 4*time.Second) }

// Only the supervisor touches firewall state. This also serializes probes
// with a core replacement, so late results cannot open a different node.
var checkIPv6 = func() error { return signalService("recheck6") }

func followIPv6() {
	switch ipv6State() {
	case "tcp", "proxy", "node":
		_ = checkIPv6()
	}
}

// tcpDNSAnswers reports whether a DNS server behind endpoint replies over TCP. A
// connection alone proves nothing, because the core accepts it before it knows.
func tcpDNSAnswers(endpoint string, tries int, wait time.Duration) bool {
	for i := range tries {
		if i > 0 {
			time.Sleep(time.Second)
		}
		conn, err := net.DialTimeout("tcp4", endpoint, wait)
		if err != nil {
			continue
		}
		conn.SetDeadline(time.Now().Add(wait))
		reply := make([]byte, 14)
		_, err = conn.Write(append([]byte{0, byte(len(dnsQuery))}, dnsQuery...))
		if err == nil {
			_, err = io.ReadFull(conn, reply)
		}
		conn.Close()
		if err == nil && isReply(reply[2:]) {
			return true
		}
	}
	return false
}
