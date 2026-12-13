package fwsim

import (
	"bytes"
	"testing"
)

func TestPipeStartACK(t *testing.T) {
	for _, c := range []struct {
		selective, partial bool
		want               byte
	}{{false, false, 0}, {true, false, 1}, {true, true, 3}, {false, true, 2}} {
		got := PipeStartACK(32, 8, 244, c.selective, c.partial)
		if want := []byte{0x00, 0x80, 1, 32, 8, 244, 0, c.want}; !bytes.Equal(got, want) {
			t.Errorf("PipeStartACK(%v, %v) = % x, want % x", c.selective, c.partial, got, want)
		}
	}
}

func TestEndEtag(t *testing.T) {
	old, end, none := []byte{9, 9, 9, 9}, []byte{0, 1, 2, 3, 4}, []byte{0}
	for _, c := range []struct {
		end  []byte
		ok   bool
		want []byte
	}{
		{end, true, end[1:]}, {end, false, nil}, {none, true, nil}, {none, false, old},
		{[]byte{0, 0, 0, 0, 0}, true, nil}, {nil, false, old},
	} {
		if got := EndEtag(old, c.end, c.ok); !bytes.Equal(got, c.want) {
			t.Errorf("EndEtag(end % x, ok %v) = % x, want % x", c.end, c.ok, got, c.want)
		}
	}
}
