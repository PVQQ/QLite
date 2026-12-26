package main

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every state that the service can write needs a label on the page and must not
// turn into "unknown" in a report.
func TestServiceStates(t *testing.T) {
	s := testState(t)
	run, err := os.ReadFile("../../root/usr/lib/q-lite/run")
	labels, err2 := os.ReadFile("../../ui/labels.tsv")
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	found := map[string]bool{}
	code := regexp.MustCompile(`(?m)^[ \t]*#.*$`).ReplaceAllString(string(run), "")
	for _, m := range regexp.MustCompile(`\b(?:fail |status |why=)([a-z][a-zA-Z0-9]*)\b`).FindAllStringSubmatch(code, -1) {
		found[m[1]] = true
	}
	if !found["running"] || !found["tproxy"] || !found["bridge"] || len(found) < 9 {
		t.Fatal(found)
	}
	for state := range found {
		if !strings.Contains(string(labels), "\n"+state+"\t") {
			t.Error("no label for", state)
		}
		if os.WriteFile(runtimeDir+"/status", []byte(state+"\n"), 0600) != nil ||
			os.WriteFile(runtimeDir+"/service-events", []byte("2026-01-01T00:00:00Z "+state+" ok\n"), 0600) != nil {
			t.Fatal("write")
		}
		if log := report(s); !strings.Contains(log, "state="+state+" ") || !strings.Contains(log, "2026-01-01T00:00:00Z "+state+" ok") {
			t.Error("report hides", state)
		}
	}
}

// The service must block QUIC when nothing would carry it to the node.
func TestRenderedQUIC(t *testing.T) {
	s := testState(t)
	for _, udp := range []bool{false, true} {
		s.Profile.Settings.UDP, s.Profile.Settings.QUIC = udp, true
		if save(s) != nil {
			t.Fatal("store")
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		old := os.Stdout
		os.Stdout = w
		err = render("192.168.37.1", false)
		os.Stdout = old
		w.Close()
		out, _ := io.ReadAll(r)
		if f := strings.Fields(string(out)); err != nil || len(f) != 7 || f[6] != "auto" || f[2] != map[bool]string{false: "direct", true: "true"}[udp] {
			t.Fatal(udp, string(out), err)
		}
		if want := fmt.Sprintf(" quic=%t ", udp); !strings.Contains(report(s), want) {
			t.Fatal("report shows the saved switch, not", want)
		}
	}
}
