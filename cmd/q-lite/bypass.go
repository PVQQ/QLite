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
//
// For IPv6 the set is always there, and the file replaces what it holds.
func writeBypass(asset string, s engine.Settings) {
	path, path6 := runtimeDir+"/cn.nft", runtimeDir+"/cn6.nft"
	os.Remove(path)
	os.Remove(path6)
	var file []byte
	if s.Mode == "split" {
		file, _ = os.ReadFile(asset + "/geoip.dat")
	}
	if s.IPv6 == "proxy" || s.IPv6 == "auto" {
		set := "flush set ip6 q_lite cn\n"
		if ranges, err := s.KernelRanges(file, true); err == nil && len(ranges) > 0 {
			set += nftElements("ip6", ranges)
		}
		_ = atomic(path6, []byte(set))
	}
	if ranges, err := s.KernelRanges(file, false); err == nil && len(ranges) > 0 {
		_ = atomic(path, []byte("add set ip q_lite cn { type ipv4_addr; flags interval; }\n"+nftElements("ip", ranges)))
	}
}

func nftElements(family string, ranges []engine.Range) string {
	var b strings.Builder
	b.WriteString("add element " + family + " q_lite cn { ")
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
