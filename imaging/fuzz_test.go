package imaging

import (
	"bytes"
	"testing"
)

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
		ComputePartialRegion(paletted(16, 2, nil), &s, PartialRegions, SchemeMono)
		ComputePartialRegion(paletted(16, 2, nil), &s, PartialFullFrame, SchemeMono)
		out, err := s.MarshalBinary()
		if err != nil || !bytes.Equal(out, data[:len(out)]) {
			t.Fatalf("round trip: %x, %x, %v", out, data, err)
		}
	})
}
