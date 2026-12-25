package engine

import (
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseList(t *testing.T) {
	defer func(full bool) { Full = full }(Full)
	for raw, want := range map[string]struct {
		full, small string // the bad entry, "" if all are good
		list        list
	}{
		"":                                  {},
		" Example.org \n a.test ":           {list: list{domains: []string{"domain:example.org", "domain:a.test"}}},
		"203.0.113.7/24 198.51.100.9":       {small: "203.0.113.7/24", list: list{ips: []string{"203.0.113.0/24", "198.51.100.9"}}},
		"geosite:netflix geosite:Google@cn": {small: "geosite:netflix", list: list{domains: []string{"geosite:netflix", "geosite:google@cn"}}},
		"geosite:category-ai-!cn":           {small: "geosite:category-ai-!cn", list: list{domains: []string{"geosite:category-ai-!cn"}}},
		"geoip:telegram":                    {small: "geoip:telegram", list: list{ips: []string{"geoip:telegram"}}},
		"0.0.0.0/0":                         {small: "0.0.0.0/0", list: list{ips: []string{"0.0.0.0/0"}}},
		"ok.test https://example.org/a":     {full: "https://example.org/a", small: "https://example.org/a"},
		"2001:DB8::1":                       {small: "2001:db8::1", list: list{ips: []string{"2001:db8::1"}}},
		"::ffff:1.2.3.4":                    {full: "::ffff:1.2.3.4", small: "::ffff:1.2.3.4"},
		"2001:db8::1/32":                    {small: "2001:db8::1/32", list: list{ips: []string{"2001:db8::/32"}}},
		"fe80::1%lan":                       {full: "fe80::1%lan", small: "fe80::1%lan"},
		"::ffff:1.2.3.0/120":                {full: "::ffff:1.2.3.0/120", small: "::ffff:1.2.3.0/120"},
		"2001:db8::/129":                    {full: "2001:db8::/129", small: "2001:db8::/129"},
		"1.2.3.4/33":                        {full: "1.2.3.4/33", small: "1.2.3.4/33"},
		"localhost":                         {full: "localhost", small: "localhost"},
		"geosite:":                          {full: "geosite:", small: "geosite:"},
		"geoip:!cn":                         {full: "geoip:!cn", small: "geoip:!cn"},
		"regexp:.*":                         {full: "regexp:.*", small: "regexp:.*"},
		`geosite:a","b`:                     {full: `geosite:a","b`, small: `geosite:a","b`},
		"ext:/etc/passwd:x":                 {full: "ext:/etc/passwd:x", small: "ext:/etc/passwd:x"},
		strings.Repeat("a.test ", 97):       {small: TooMany, list: list{domains: slices.Repeat([]string{"domain:a.test"}, 97)}},
		strings.Repeat("a.test ", 513):      {full: TooMany, small: TooMany},
		strings.Repeat(" ", 16385):          {full: TooMany, small: TooMany},
	} {
		for _, full := range []bool{false, true} {
			Full = full
			bad, expect := want.small, want.list
			if full {
				bad = want.full
			}
			if bad != "" {
				expect = list{}
			}
			if got, b := parseList(raw); b != bad || !reflect.DeepEqual(got, expect) {
				t.Fatalf("%.60q full=%t: %v %q", raw, full, got, b)
			}
		}
	}
}

func TestListsInConfig(t *testing.T) {
	defer func(full bool) { Full = full }(Full)
	Full = true
	n, _ := parse(example())
	for _, mode := range []string{"split", "custom", "global"} {
		s := Defaults()
		s.Selected, s.Mode = n.ID, mode
		s.Proxy = "geosite:netflix 203.0.113.0/24 one.example.org geosite:google@cn"
		s.Direct = "two.example.org geoip:telegram geosite:category-ai-!cn"
		c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", Servers{}, "")
		if err != nil {
			t.Fatal(err)
		}
		accept(t, c)
		// The order decides. Each line is the match and the exit for TCP.
		var order []string
		for _, r := range c["routing"].(M)["rules"].([]M) {
			if r["network"] == "udp" {
				continue
			}
			for _, field := range []string{"domain", "ip"} {
				if v, ok := r[field].([]string); ok {
					order = append(order, strings.Join(v, ",")+" "+r["outboundTag"].(string))
				}
			}
		}
		want := []string{"geoip:private direct"}
		if mode != "global" {
			want = append(want, "geosite:netflix,domain:one.example.org,geosite:google@cn proxy", "203.0.113.0/24 proxy", "domain:two.example.org,geosite:category-ai-!cn direct", "geoip:telegram direct")
		}
		if mode == "split" {
			want = append(want, "geosite:cn direct", "geoip:cn direct")
		}
		if !slices.Equal(order, want) {
			t.Fatal(mode, strings.Join(order, "\n"))
		}
		// UDP to the listed addresses takes the outbound for UDP.
		b, _ := json.Marshal(c["routing"])
		if got := strings.Contains(string(b), `{"ip":["203.0.113.0/24"],"network":"udp","outboundTag":"proxy-udp","type":"field"}`); got != (mode != "global") {
			t.Fatal(mode, string(b))
		}
	}
}

func TestBadEntry(t *testing.T) {
	defer func(full bool) { Full = full }(Full)
	Full = true
	dir := assets(t)
	open := func(name string) ([]byte, error) { return os.ReadFile(dir + "/" + name) }
	for raw, want := range map[string]string{
		"geosite:netflix geosite:category-ai-!cn geosite:google@cn geoip:telegram geosite:cn 1.2.3.4 a.test": "",
		"geosite:nosuchthing": "geosite:nosuchthing", "a.test geoip:us": "geoip:us", "geosite:cn bad": "bad",
	} {
		if got := (Settings{Proxy: raw}).BadEntry(open); got != want {
			t.Fatal(raw, got)
		}
		if got := (Settings{Direct: raw}).BadEntry(open); got != want {
			t.Fatal(raw, got)
		}
	}
	// Without categories no file is needed. A file that cannot be read has none.
	fail := func(string) ([]byte, error) { return nil, errors.New("gone") }
	junk := func(string) ([]byte, error) { return []byte("junk"), nil }
	if (Settings{Proxy: "a.test 1.2.3.4"}).BadEntry(fail) != "" || (Settings{Proxy: "geosite:cn"}).BadEntry(fail) == "" || (Settings{Proxy: "geosite:cn"}).BadEntry(junk) == "" {
		t.Fatal("rule files")
	}
}

// The kernel must not send anything direct that the user wants at the proxy.
func TestKernelRanges(t *testing.T) {
	defer func(full bool) { Full = full }(Full)
	file, err := os.ReadFile("../../rules/geoip.dat")
	if err != nil {
		t.Fatal(err)
	}
	all, err := Ranges(file, "cn")
	if err != nil {
		t.Fatal(err)
	}
	size := func(list []Range) (n uint64) {
		for i, r := range list {
			if r.To.Compare(r.From) < 0 || (i > 0 && r.From.Compare(list[i-1].To) <= 0) {
				t.Fatal("disorder", r)
			}
			n += uint64(number(r.To)-number(r.From)) + 1
		}
		return n
	}
	first := all[0]
	for _, c := range []struct {
		mode, proxy, direct string
		full                bool
		lost                uint64 // addresses taken out of the set
		none                bool
	}{
		{mode: "split", full: true}, {mode: "split", full: true, direct: "a.test geosite:netflix 9.9.9.0/24"},
		{mode: "split", full: true, proxy: "a.test", none: true}, {mode: "split", full: true, proxy: "geosite:netflix 1.2.3.4", none: true},
		{mode: "split", full: true, proxy: first.From.String(), lost: 1}, {mode: "split", full: true, proxy: first.From.String() + " " + first.To.String(), lost: 2},
		{mode: "split", full: true, proxy: first.From.Next().String(), lost: 1}, {mode: "split", full: true, proxy: "203.0.113.0/24"},
		{mode: "split", full: true, proxy: "0.0.0.0/0", lost: size(all)}, {mode: "split", full: true, proxy: "geoip:cn", lost: size(all)}, {mode: "split", full: true, proxy: "geoip:telegram"},
		{mode: "global", full: true, none: true}, {mode: "custom", full: true, none: true},
		// The E750 ignores the lists outside custom mode.
		{mode: "split", proxy: "a.test"},
	} {
		Full = c.full
		got, err := (Settings{Mode: c.mode, Proxy: c.proxy, Direct: c.direct}).KernelRanges(file, false)
		if err != nil || (c.none && got != nil) || (!c.none && size(got) != size(all)-c.lost) {
			t.Fatal(c, len(got), err)
		}
	}
}

func TestSubtract(t *testing.T) {
	r := func(s string) (out []Range) {
		for _, v := range strings.Fields(s) {
			var a, b uint32
			for i, part := range strings.Split(v, "-") {
				n := uint32(0)
				for _, d := range part {
					n = n*10 + uint32(d-'0')
				}
				if i == 0 {
					a, b = n, n
				} else {
					b = n
				}
			}
			out = append(out, Range{v4(a), v4(b)})
		}
		return out
	}
	for _, c := range [][3]string{
		{"10-20", "", "10-20"}, {"10-20", "10-20", ""}, {"10-20", "0-99", ""}, {"10-20", "0-10", "11-20"}, {"10-20", "20-30", "10-19"},
		{"10-20", "12-14", "10-11 15-20"}, {"10-20", "0-5 11 13-14 19-40", "10 12 15-18"}, {"10-20 30-40", "15-35", "10-14 36-40"}, {"10-20", "21-30", "10-20"},
	} {
		if got := subtract(r(c[0]), r(c[1])); !slices.Equal(got, r(c[2])) {
			t.Fatal(c, got)
		}
	}
	top := []Range{{v4(0), v4(1<<32 - 1)}}
	if got := subtract(top, top); got != nil {
		t.Fatal(got)
	}
}

func v4(n uint32) netip.Addr {
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

func number(a interface{ As4() [4]byte }) uint32 {
	b := a.As4()
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// Clients reach the nodes directly in every mode, unless they are listed.
func TestServersInConfig(t *testing.T) { onBoth(t, testServersInConfig) }
func testServersInConfig(t *testing.T) {
	n, _ := parse(example())
	servers := Servers{Ports: map[int][]string{443: {"198.51.100.1"}, 8443: {"198.51.100.1", "203.0.113.5"}}, Names: []string{"two.example.org"}}
	for _, mode := range []string{"split", "custom", "global"} {
		s := Defaults()
		s.Selected, s.Mode, s.Proxy = n.ID, mode, "two.example.org"
		c, err := Config(Profile{Node: n, Settings: s}, "192.168.8.1", servers, t.TempDir()+"/relay")
		if err != nil {
			t.Fatal(err)
		}
		accept(t, c)
		var order []string
		for _, r := range c["routing"].(M)["rules"].([]M) {
			b, _ := json.Marshal(r)
			for _, part := range [][2]string{{"relay", `"inboundTag":["relay"]`}, {"listed", `"domain":["domain:two.example.org"],"network":"tcp`}, {"443", `"ip":["198.51.100.1"],"outboundTag":"direct","port":443,`},
				{"8443", `"ip":["198.51.100.1","203.0.113.5"],"outboundTag":"direct","port":8443,`}, {"mainland", `geosite:cn`}, {"rest", `{"network":"tcp,udp","outboundTag":"proxy","type"`}} {
				if strings.Contains(string(b), part[1]) && !slices.Contains(order, part[0]) {
					order = append(order, part[0])
				}
			}
		}
		listed := mode == "custom" || (mode == "split" && Full)
		want := map[string]string{"custom": "relay listed 443 8443 rest", "global": "relay 443 8443 rest", "split": "relay listed 443 8443 mainland rest"}[mode]
		if !listed {
			want = strings.Replace(want, "listed ", "", 1)
		}
		if got := strings.Join(order, " "); got != want {
			t.Fatal(mode, got)
		}
		// The router's own resolver answers for the names, but only after the user's list.
		first := ""
		for _, r := range c["dns"].(M)["servers"].([]M) {
			for _, v := range append([]string{}, r["domains"].([]string)...) {
				if strings.Contains(v, "two.example.org") && first == "" {
					first = r["tag"].(string)
				}
			}
			if first != "" {
				break
			}
		}
		if first != map[bool]string{true: "foreign-dns", false: "local-dns"}[listed] {
			t.Fatal(mode, first)
		}
	}
}

func TestListed(t *testing.T) {
	file, err := os.ReadFile("../../rules/geosite-full.dat")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"www.google.com", "google.com", "notgoogle.com.example.xyz", "node.airport.jp", "www.youtube.com", "relay.example.cn"}
	got := Listed(file, names, []string{"geolocation-!cn", "gfw"})
	if !got["www.google.com"] || !got["google.com"] || !got["www.youtube.com"] || len(got) != 3 {
		t.Fatal(got)
	}
	if got := Listed([]byte("junk"), names, []string{"cn"}); len(got) != 0 {
		t.Fatal(got)
	}
}
