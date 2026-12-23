package engine

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// Names of a category in the rule files, with an optional attribute as in
// google@cn. Whether the category exists depends on the file in use.
var category = regexp.MustCompile(`^[a-z0-9][a-z0-9_.!-]*(@[a-z0-9_!-]+)?$`)

// list is one of the two lists that the user writes.
type list struct{ domains, ips []string }

func (l list) empty() bool { return len(l.domains)+len(l.ips) == 0 }

// TooMany stands for the whole list, because an entry never contains a space.
const TooMany = " "

// parseList reads entries separated by spaces or lines. A bad one comes back, or
// TooMany. The E750 takes domains only.
func parseList(raw string) (l list, bad string) {
	limit, count := 4096, 96
	if Full {
		limit, count = 16384, 512
	}
	words := strings.Fields(strings.ToLower(raw))
	if len(raw) > limit || len(words) > count {
		return list{}, TooMany
	}
	for _, v := range words {
		kind, name, named := strings.Cut(v, ":")
		switch {
		case Full && named && kind == "geosite" && category.MatchString(name):
			l.domains = append(l.domains, v)
		case Full && named && kind == "geoip" && category.MatchString(name) && !strings.ContainsAny(name, "@!"):
			l.ips = append(l.ips, v)
		case domain(v):
			l.domains = append(l.domains, "domain:"+v)
		default:
			ip, ok := ipRange(v)
			if !Full || !ok {
				return list{}, v
			}
			l.ips = append(l.ips, ip)
		}
	}
	return l, ""
}

func ipRange(v string) (string, bool) {
	if a, err := netip.ParseAddr(v); err == nil {
		return v, a.Is4()
	}
	p, err := netip.ParsePrefix(v)
	return p.Masked().String(), err == nil && p.Addr().Is4()
}

// lists returns the lists that apply in the current mode. The one of the proxy
// goes first where both name the same thing.
func (s Settings) lists() (proxy, direct list) {
	if s.Mode == "custom" || (Full && s.Mode == "split") {
		proxy, _ = parseList(s.Proxy)
		direct, _ = parseList(s.Direct)
	}
	return proxy, direct
}

// BadEntry returns the first entry of the lists that is not valid. Only categories
// need the rule files, which open returns by name.
func (s Settings) BadEntry(open func(name string) ([]byte, error)) string {
	var used list
	for _, raw := range []string{s.Proxy, s.Direct} {
		l, bad := parseList(raw)
		if bad != "" {
			return bad
		}
		used.domains, used.ips = append(used.domains, l.domains...), append(used.ips, l.ips...)
	}
	for _, c := range []struct {
		prefix, file string
		entries      []string
	}{{"geosite:", "geosite.dat", used.domains}, {"geoip:", "geoip.dat", used.ips}} {
		var known map[string]bool
		for _, v := range c.entries {
			name, ok := strings.CutPrefix(v, c.prefix)
			if !ok {
				continue
			}
			if known == nil {
				file, err := open(c.file)
				if err != nil {
					return v
				}
				if known = categories(file); known == nil {
					return v
				}
			}
			name, _, _ = strings.Cut(name, "@")
			if !known[name] {
				return v
			}
		}
	}
	return ""
}

// categories lists the names in a rule file, in lower case.
func categories(file []byte) map[string]bool {
	names := map[string]bool{}
	err := fields(file, func(num uint64, entry []byte, _ uint64) error {
		if num != 1 {
			return nil
		}
		return fields(entry, func(num uint64, data []byte, _ uint64) error {
			if num == 1 {
				names[strings.ToLower(string(data))] = true
			}
			return nil
		})
	})
	if err != nil {
		return nil
	}
	return names
}

// KernelRanges returns the mainland ranges that the kernel may forward by itself in
// split mode. The kernel sees addresses only, so it must keep off as soon as a
// domain is sent to the proxy, wherever that domain may be hosted.
func (s Settings) KernelRanges(geoip []byte) ([]Range, error) {
	proxy, _ := s.lists()
	if s.Mode != "split" || len(proxy.domains) > 0 {
		return nil, nil
	}
	ranges, err := Ranges(geoip, "cn")
	for _, v := range proxy.ips {
		if err != nil {
			break
		}
		var cut []Range
		if name, ok := strings.CutPrefix(v, "geoip:"); ok {
			cut, err = Ranges(geoip, name)
		} else if p, e := netip.ParsePrefix(v); e == nil {
			cut = []Range{{p.Addr(), last(p)}}
		} else if a, e := netip.ParseAddr(v); e == nil {
			cut = []Range{{a, a}}
		}
		ranges = subtract(ranges, cut)
	}
	return ranges, err
}

func last(p netip.Prefix) netip.Addr {
	a := p.Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		a[i/8] |= 0x80 >> (i % 8)
	}
	return netip.AddrFrom4(a)
}

// subtract removes the ranges in cut. Both are sorted, and neither overlaps itself.
func subtract(from, cut []Range) (out []Range) {
	for _, r := range from {
		whole := true
		for _, c := range cut {
			if c.To.Compare(r.From) < 0 || c.From.Compare(r.To) > 0 {
				continue
			}
			if c.From.Compare(r.From) > 0 {
				out = append(out, Range{r.From, c.From.Prev()})
			}
			if c.To.Compare(r.To) >= 0 {
				whole = false
				break
			}
			r.From = c.To.Next()
		}
		if whole {
			out = append(out, r)
		}
	}
	return out
}

// Listed returns those of the names that belong to one of the categories. Only plain
// domains count, and none that is a whole top-level domain.
func Listed(geosite []byte, names, in []string) map[string]bool {
	found := map[string]bool{}
	_ = fields(geosite, func(num uint64, entry []byte, _ uint64) error {
		skip := num != 1
		return fields(entry, func(num uint64, data []byte, _ uint64) error {
			if num == 1 && !slices.Contains(in, strings.ToLower(string(data))) {
				skip = true
			}
			if num != 2 || skip {
				return nil
			}
			kind, value := uint64(0), ""
			err := fields(data, func(num uint64, data []byte, n uint64) error {
				switch num {
				case 1:
					kind = n
				case 2:
					value = string(data)
				}
				return nil
			})
			if !strings.Contains(value, ".") {
				return err
			}
			for _, name := range names {
				if (kind == 2 || kind == 3) && name == value || kind == 2 && strings.HasSuffix(name, "."+value) {
					found[name] = true
				}
			}
			return err
		})
	})
	return found
}
