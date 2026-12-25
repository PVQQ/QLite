package engine

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"strings"
)

var errGeoIP = errors.New("geoip")

// Range is an inclusive range of addresses.
type Range struct{ From, To netip.Addr }

// fields calls fn for each field of a protobuf message. Length-delimited fields
// carry their bytes, varints their number.
func fields(b []byte, fn func(num uint64, data []byte, v uint64) error) error {
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return errGeoIP
		}
		b = b[n:]
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return errGeoIP
		}
		b = b[n:]
		var data []byte
		switch key & 7 {
		case 0:
		case 2:
			if v > uint64(len(b)) {
				return errGeoIP
			}
			data, b = b[:v], b[v:]
		default:
			return errGeoIP
		}
		if err := fn(key>>3, data, v); err != nil {
			return err
		}
	}
	return nil
}

// Ranges returns the merged IPv4 ranges of one category in a geoip.dat file.
// Xray uses the first entry with a matching code, so this does too.
func Ranges(file []byte, category string) ([]Range, error) {
	list, err := ranges(file, category, false)
	if err == nil && len(list) == 0 {
		err = errGeoIP
	}
	return list, err
}

// ranges does the same for either family. A category may have none.
func ranges(file []byte, category string, six bool) ([]Range, error) {
	size := 4
	if six {
		size = 16
	}
	var list []Range
	found := false
	err := fields(file, func(num uint64, entry []byte, _ uint64) error {
		if num != 1 || found {
			return nil
		}
		match, inverse := false, false
		var blocks [][]byte
		err := fields(entry, func(num uint64, data []byte, v uint64) error {
			switch num {
			case 1:
				match = strings.EqualFold(string(data), category)
			case 2:
				blocks = append(blocks, data)
			case 3:
				inverse = v != 0
			}
			return nil
		})
		if err != nil || !match {
			return err
		}
		if inverse {
			return errGeoIP
		}
		found = true
		for _, block := range blocks {
			var ip []byte
			var bits uint64
			err := fields(block, func(num uint64, data []byte, v uint64) error {
				switch num {
				case 1:
					ip = data
				case 2:
					bits = v
				}
				return nil
			})
			if err != nil {
				return err
			}
			a, ok := netip.AddrFromSlice(ip)
			if !ok || bits > uint64(a.BitLen()) {
				return errGeoIP
			}
			if len(ip) == size {
				p := netip.PrefixFrom(a, int(bits)).Masked()
				list = append(list, Range{p.Addr(), last(p)})
			}
		}
		return nil
	})
	if err != nil || !found {
		return nil, errGeoIP
	}
	slices.SortFunc(list, func(a, b Range) int { return a.From.Compare(b.From) })
	var merged []Range
	for _, r := range list {
		if n := len(merged); n > 0 {
			end := &merged[n-1].To
			if next := end.Next(); !next.IsValid() || r.From.Compare(next) <= 0 {
				if r.To.Compare(*end) > 0 {
					*end = r.To
				}
				continue
			}
		}
		merged = append(merged, r)
	}
	return merged, nil
}

// last returns the last address of p.
func last(p netip.Prefix) netip.Addr {
	a := p.Addr().AsSlice()
	for i := p.Bits(); i < len(a)*8; i++ {
		a[i/8] |= 0x80 >> (i % 8)
	}
	end, _ := netip.AddrFromSlice(a)
	return end
}
