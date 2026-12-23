package engine

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"strings"
)

var errGeoIP = errors.New("geoip")

// Range is an inclusive IPv4 range.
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
			if len(ip) == 16 {
				continue
			}
			if len(ip) != 4 || bits > 32 {
				return errGeoIP
			}
			first := binary.BigEndian.Uint32(ip) &^ uint32(1<<(32-bits)-1)
			list = append(list, Range{v4(first), v4(first | uint32(1<<(32-bits)-1))})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errGeoIP
	}
	slices.SortFunc(list, func(a, b Range) int { return a.From.Compare(b.From) })
	merged := list[:1]
	for _, r := range list[1:] {
		last := &merged[len(merged)-1]
		if next := last.To.Next(); next.IsValid() && r.From.Compare(next) > 0 {
			merged = append(merged, r)
		} else if r.To.Compare(last.To) > 0 {
			last.To = r.To
		}
	}
	return merged, nil
}

func v4(n uint32) netip.Addr {
	return netip.AddrFrom4([4]byte(binary.BigEndian.AppendUint32(nil, n)))
}
