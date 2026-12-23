package main

import (
	"os"
	"strings"

	"qlite/internal/engine"
)

// writeBypass prepares the kernel set for split mode, where geoip:cn is direct
// unless the user sends some of it to the proxy. It reads the geoip.dat that Xray is
// about to load, so both agree. Failure is harmless. Xray then routes the same
// addresses itself.
func writeBypass(asset string, s engine.Settings) {
	path := runtimeDir + "/cn.nft"
	os.Remove(path)
	if s.Mode != "split" {
		return
	}
	file, err := os.ReadFile(asset + "/geoip.dat")
	if err != nil {
		return
	}
	ranges, err := s.KernelRanges(file)
	if err != nil || len(ranges) == 0 {
		return
	}
	_ = atomic(path, []byte(nftSet(ranges)))
}

func nftSet(ranges []engine.Range) string {
	var b strings.Builder
	b.WriteString("add set ip q_lite cn { type ipv4_addr; flags interval; }\nadd element ip q_lite cn { ")
	for i, r := range ranges {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(r.From.String())
		if r.To != r.From {
			b.WriteString("-" + r.To.String())
		}
	}
	b.WriteString(" }\n")
	return b.String()
}
