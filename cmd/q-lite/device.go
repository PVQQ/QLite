package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"qlite/internal/engine"
)

// These checks run only when requested. They do not insert rules, reload the
// firewall, contact a public endpoint, or read the user's configuration.
var deviceProbe = func(input, command string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err == nil
}

func freeKiB(dir string) uint64 {
	var stat syscall.Statfs_t
	if syscall.Statfs(dir, &stat) != nil {
		return 0
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize) / 1024
}

func openWrtRelease(raw string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			values[k] = strings.Trim(strings.TrimSpace(v), "'\"")
		}
	}
	return values
}

func memoryKiB(raw string) (total, free uint64) {
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total, _ = strconv.ParseUint(f[1], 10, 64)
		case "MemAvailable:":
			free, _ = strconv.ParseUint(f[1], 10, 64)
		}
	}
	return
}

func availableInterfaces() string {
	out, ok := deviceProbe("", "ubus", "list", "network.interface.*")
	if !ok {
		return ""
	}
	var names []string
	for _, row := range strings.Fields(out) {
		name, match := strings.CutPrefix(row, "network.interface.")
		id := strings.ToLower(name)
		if !match || id == "" || len(id) > 32 || id == "loopback" || id == "lo" ||
			strings.HasPrefix(id, "wan") || strings.HasPrefix(id, "wwan") {
			continue
		}
		if strings.IndexFunc(id, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
		}) < 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, " ")
}

func firewallSupport() (backend string, tproxy bool) {
	// Prefer the actual backend when the proxy is on. A firmware may ship
	// both nft and iptables even when only one works.
	if st, err := os.Stat(runtimeDir + "/table"); err == nil {
		if st.Size() > 0 {
			backend = "iptables"
		} else {
			backend = "nft"
		}
	} else if _, ok := deviceProbe(`table ip q_lite_try {
 set s { type ipv4_addr; flags interval; }
 chain a { type nat hook prerouting priority -105; fib daddr type local return; tcp dport 53 redirect to :19532; }
 chain b { type filter hook input priority -10; ct status dnat accept; }
}
`, "nft", "-c", "-f", "-"); ok {
		backend = "nft"
	} else if _, ok := deviceProbe("", "iptables", "-w", "1", "-t", "nat", "-S"); ok {
		backend = "iptables"
	} else {
		backend = "none"
	}
	if _, err := os.Stat(runtimeDir + "/udp"); err == nil {
		return backend, true
	}
	if backend == "nft" {
		if _, ok := deviceProbe(`table ip q_lite_tproxy_try {
 chain c { type filter hook prerouting priority -150; meta l4proto udp tproxy to :19534; }
}
`, "nft", "-c", "-f", "-"); ok {
			return backend, true
		}
	}
	_, ipt := exec.LookPath("iptables")
	_, xt := os.Stat("/sys/module/xt_TPROXY")
	return backend, ipt == nil && (xt == nil || strings.Contains(text("/proc/net/ip_tables_targets"), "TPROXY"))
}

// Match check_download in the web updater, including the archive on tmpfs.
func downloadRAM(mounts string) int {
	required := 32768
	for _, line := range strings.Split(mounts, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[1] == "/tmp" {
			required = 32768
			if fields[2] == "tmpfs" || fields[2] == "ramfs" {
				required = 41984
			}
		}
	}
	return required
}

func deviceInfo() M {
	system := openWrtRelease(text("/etc/openwrt_release"))
	total, free := memoryKiB(text("/proc/meminfo"))
	firewall, tproxy := firewallSupport()
	ip, _ := deviceProbe("", "ip", "-V")
	status := text(runtimeDir + "/status")
	if status == "" {
		status = "off"
	}
	return M{
		"model": text("/tmp/sysinfo/model"), "board": text("/tmp/sysinfo/board_name"),
		"arch": system["DISTRIB_ARCH"], "target": system["DISTRIB_TARGET"],
		"firmware": system["DISTRIB_DESCRIPTION"], "full": engine.Full,
		"downloadKiB": downloadRAM(text("/proc/mounts")),
		"freeKiB": freeKiB("/usr/lib"), "tmpKiB": freeKiB("/tmp"), "ramKiB": free, "totalKiB": total,
		"firewall": firewall, "tproxy": tproxy, "ipFull": strings.Contains(ip, "iproute2"),
		"lan": text(runtimeDir + "/devices"), "lanNames": availableInterfaces(),
		"ipv6": ipv6State(), "status": status, "lastSwitch": lastSwitch(),
	}
}
