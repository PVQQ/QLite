package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeviceInfo(t *testing.T) {
	s := testState(t)
	old := deviceProbe
	t.Cleanup(func() { deviceProbe = old })
	deviceProbe = func(input, command string, args ...string) (string, bool) {
		switch command {
		case "nft":
			if !strings.HasPrefix(input, "table ip ") || strings.Join(args, " ") != "-c -f -" {
				t.Fatal("firewall probe must be read-only")
			}
			return "", true
		case "ip":
			return "ip utility, iproute2-6.5.0", true
		case "ubus":
			return "network.interface.lan\nnetwork.interface.loopback\nnetwork.interface.wan6\nnetwork.interface.guest", true
		}
		return "", false
	}
	for file, value := range map[string]string{"devices": "br-lan br-guest", "ipv6": "tcp", "status": "running"} {
		if atomic(runtimeDir+"/"+file, []byte(value)) != nil {
			t.Fatal("store")
		}
	}
	d := deviceInfo()
	if d["lanNames"] != "lan guest" || d["lan"] != "br-lan br-guest" || d["ipv6"] != "tcp" ||
		d["status"] != "running" || d["ipFull"] != true || d["firewall"] != "nft" || d["tproxy"] != true {
		t.Fatal("wrong device status", d)
	}
	raw, _ := json.Marshal(d)
	for _, private := range []string{s.Profile.Node.UUID, s.Profile.Node.Host, s.Groups[0].URL} {
		if strings.Contains(string(raw), private) {
			t.Fatal("device diagnostics disclosed credentials")
		}
	}
	if atomic(runtimeDir+"/table", []byte("qlite")) != nil || atomic(runtimeDir+"/udp", nil) != nil {
		t.Fatal("store")
	}
	if fw, tp := firewallSupport(); fw != "iptables" || !tp {
		t.Fatal("missed the active backend", fw, tp)
	}
}

func TestDeviceParsing(t *testing.T) {
	if downloadRAM("tmpfs /tmp tmpfs rw 0 0") != 41984 || downloadRAM("disk /tmp ext4 rw 0 0") != 32768 {
		t.Fatal("download memory")
	}
	if total, avail := memoryKiB("MemTotal: 130572 kB\nMemFree: 8796 kB\nMemAvailable: 28548 kB"); total != 130572 || avail != 28548 {
		t.Fatal("memory", total, avail)
	}
	release := openWrtRelease("DISTRIB_ARCH='mipsel_24kc'\nDISTRIB_TARGET=\"ramips/mt7621\"\n")
	if release["DISTRIB_ARCH"] != "mipsel_24kc" || release["DISTRIB_TARGET"] != "ramips/mt7621" {
		t.Fatal("firmware", release)
	}
}

func TestReportRejectsUnknownMarkers(t *testing.T) {
	s := testState(t)
	for _, file := range []string{"dns", "cn", "status", "ipv6"} {
		if atomic(runtimeDir+"/"+file, []byte("private-token")) != nil {
			t.Fatal("store")
		}
	}
	s.Profile.Settings.Fetch, s.Profile.Settings.IPv6 = "private-token", "private-token"
	if strings.Contains(report(s), "private-token") {
		t.Fatal("diagnostic log included arbitrary data")
	}
}
