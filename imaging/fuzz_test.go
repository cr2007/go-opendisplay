package imaging

import (
	"bytes"
	"testing"
)

func FuzzParseNack(f *testing.F) {
	f.Add([]byte{0xFF, 0x76, ErrRectAlign, 0})
	f.Add([]byte{0xFF, 0x76, ErrRectAlign, 1})
	f.Add([]byte{0x00, 0x76})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, resp []byte) {
		op, code, ok := ParseNack(resp)
		if ok && (len(resp) != 4 || op != resp[1] || code != resp[2]) {
			t.Fatalf("ParseNack(%x) = %x %x", resp, op, code)
		}
	})
}

func FuzzPartialStateUnmarshal(f *testing.F) {
	var s PartialState
	s.Commit(0xDEADBEEF, paletted(16, 2, make([]byte, 32)))
	seed, _ := s.MarshalBinary()
	f.Add(seed)
	f.Add(seed[:len(seed)-1])
	for _, c := range loadGolden(f).Partial {
		if c.Kind == "state" {
			f.Add(c.Out)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var s PartialState
		if err := s.UnmarshalBinary(data); err != nil {
			return
		}
		// A state from a file can name any size. Use must fall back, not panic.
		ComputePartialRegion(paletted(16, 2, nil), &s, PartialRegions, SchemeMono)
		ComputePartialRegion(paletted(16, 2, nil), &s, PartialFullFrame, SchemeMono)
		out, err := s.MarshalBinary()
		if err != nil || !bytes.Equal(out, data[:len(out)]) {
			t.Fatalf("round trip: %x, %x, %v", out, data, err)
		}
	})
}
