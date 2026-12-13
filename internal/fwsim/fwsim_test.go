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
