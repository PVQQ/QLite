//go:build linux

package main

import (
	"strconv"
	"syscall"
)

// Use the target ABI (SOL_SOCKET and SO_RCVBUF differ on MIPS).
// Probe an unbound socket first. A rejected Xray custom option would
// otherwise skip the following IP_TRANSPARENT setup on that listener.
func udpQueue() (M, int) {
	const target = 1 << 20
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, 0
	}
	defer syscall.Close(fd)
	read := func() int { n, _ := syscall.GetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_RCVBUF); return n }
	initial := read()
	if initial == 0 || initial >= 2*target {
		return nil, initial
	}
	opt, size := 0, initial
	for _, k := range []int{syscall.SO_RCVBUF, syscall.SO_RCVBUFFORCE} {
		if syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, k, target) != nil {
			continue
		}
		if n := read(); n > size {
			opt, size = k, n
			if n >= 2*target {
				break
			}
		}
	}
	if opt == 0 {
		return nil, initial
	}
	return M{"system": "linux", "network": "udp", "type": "int", "level": strconv.Itoa(syscall.SOL_SOCKET), "opt": strconv.Itoa(opt), "value": strconv.Itoa(target)}, size
}
