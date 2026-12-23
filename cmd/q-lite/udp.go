package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
)

func configureUDP(c M) int {
	for _, in := range c["inbounds"].([]M) {
		if in["tag"] != "udp" {
			continue
		}
		option, capacity := udpQueue()
		if option != nil {
			sock := in["streamSettings"].(M)["sockopt"].(M)
			sock["customSockopt"] = []M{option}
		}
		return capacity
	}
	return 0
}

// /proc/net/udp ends in drops. Omit IPs, inode numbers and other sockets.
func udpCounters() string {
	f, err := os.Open("/proc/net/udp")
	if err != nil {
		return ""
	}
	defer f.Close()
	return listenerCounters(f, net.ParseIP(text(runtimeDir+"/lan")), text(runtimeDir+"/udp") != "")
}

func listenerCounters(f io.Reader, lan net.IP, udp bool) string {
	if lan.To4() == nil {
		return ""
	}
	local := fmt.Sprintf("%08X:", binary.NativeEndian.Uint32(lan.To4()))
	var b strings.Builder
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		fields := strings.Fields(lines.Text())
		if len(fields) < 13 {
			continue
		}
		var label string
		switch fields[1] {
		case local + "4C4C":
			label = "dns"
		case local + "4C4E":
			if !udp {
				continue
			}
			label = "proxy"
		default:
			continue
		}
		rx := strings.Split(fields[4], ":")
		if len(rx) != 2 {
			continue
		}
		queued, qerr := strconv.ParseUint(rx[1], 16, 64)
		drops, derr := strconv.ParseUint(fields[len(fields)-1], 10, 64)
		if qerr == nil && derr == nil {
			fmt.Fprintf(&b, "udp_%s queued_bytes=%d drops=%d\n", label, queued, drops)
		}
	}
	return b.String()
}
