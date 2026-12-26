package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestUpgradePins(t *testing.T) {
	digest := strings.Repeat("a", 64)
	for _, arch := range []string{"arm32", "arm64", "mips", "mipsel"} {
		line := "        " + arch + ") url='" + releases + "0.10.0/q-lite-" + arch + ".tgz'\n            sha='" + digest + "' ;;"
		pin, err := parsePin([]byte(line), arch)
		if err != nil || pin.tag != "0.10.0" || pin.digest != digest || !strings.Contains(line, pin.url) {
			t.Fatal(arch, pin, err)
		}
		for _, bad := range []string{
			line + "\n" + line, strings.Replace(line, "https:", "http:", 1),
			strings.Replace(line, "PVQQ", "other", 1), strings.Replace(line, "q-lite-", "q-lite-other", 1),
			strings.Replace(line, digest, "abc", 1), strings.Replace(line, "0.10.0", "0.10.0-rc1", 1),
		} {
			if _, err := parsePin([]byte(bad), arch); err == nil {
				t.Fatal(bad)
			}
		}
	}
	data, err := os.ReadFile("../../install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parsePin(data, "mips"); err != nil {
		t.Fatal(err)
	}
	if !newer("0.10.0", "0.9.9") || !newer("1.0.0", "0.99.99") {
		t.Fatal("numeric version order")
	}
	for _, tag := range []string{"0.5.0", "0.4.99", "dev", "1.2", "01.2.3", "1.2.3;echo"} {
		if newer(tag, "0.5.0") {
			t.Fatal(tag)
		}
	}
}

func TestUpgradeDownload(t *testing.T) {
	for _, url := range []string{"http://release-assets.githubusercontent.com/x", "https://other.example/x", "https://release-assets.githubusercontent.com/x"} {
		r, _ := http.NewRequest("GET", url, nil)
		if (redirectRelease(r, nil) == nil) != (url == "https://release-assets.githubusercontent.com/x") {
			t.Fatal(url)
		}
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("bundle")))
	if copyBundle(io.Discard, strings.NewReader("bundle"), digest) != nil ||
		copyBundle(io.Discard, strings.NewReader("broken"), digest) == nil {
		t.Fatal("checksum")
	}
	large := strings.Repeat("x", maxBundle+1)
	if copyBundle(io.Discard, strings.NewReader(large), fmt.Sprintf("%x", sha256.Sum256([]byte(large)))) == nil {
		t.Fatal("oversize")
	}
}

func TestUpgradeLocks(t *testing.T) {
	old, v := runtimeDir, version
	runtimeDir, version = t.TempDir(), "0.5.0"
	defer func() { runtimeDir, version = old, v }()
	for _, name := range []string{"control", "test", "upgrade"} {
		unlock, err := lock(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := startUpgrade("0.5.1"); err == nil || err.Error() != "busy" {
			t.Fatal(name, err)
		}
		if name == "upgrade" && (progress("upgradeInstall") != nil || upgradeStatus() != "upgradeInstall") {
			t.Fatal("active worker")
		}
		unlock()
	}
	if upgradeStatus() != "upgradeFailed" {
		t.Fatal("orphaned worker")
	}
}

func TestManualInstallerLock(t *testing.T) {
	old := runtimeDir
	runtimeDir = t.TempDir()
	defer func() { runtimeDir = old }()
	script := runtimeDir + "/test.sh"
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ \"$1\" = locked ]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"control", "test", "upgrade"} {
		unlock, err := lock(name)
		if err != nil {
			t.Fatal(err)
		}
		if lockedSetup(script) == nil {
			t.Fatal("concurrent setup accepted", name)
		}
		unlock()
	}
	if err := lockedSetup(script); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"Q ERROR ram 1024": "upgradeSpace", "Q ERROR flash": "upgradeSpace",
		"Q ERROR tmp": "upgradeSpace", "Q ERROR start\nQ RESTORED": "upgradeRestored",
		"Q ERROR setup": "upgradeFailed",
	} {
		if got := setupFailure([]byte(key)); got != want {
			t.Fatal(key, got)
		}
	}
}
