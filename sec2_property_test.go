package opendisplay

import (
	"bytes"
	"testing"
	"time"
)

type queueRW struct{ frames [][]byte }

func (q *queueRW) write([]byte, bool) error { return nil }
func (q *queueRW) read(time.Duration) ([]byte, error) {
	if len(q.frames) == 0 {
		return nil, ErrTimeout
	}
	f := q.frames[0]
	q.frames = q.frames[1:]
	return f, nil
}
func (q *queueRW) roundTrip(f []byte, d time.Duration) ([]byte, error) { return q.read(d) }

func FuzzSec2Exchange(f *testing.F) {
	f.Add(uint8(0), uint8(81), []byte("qd and nd"), []byte{4, 0, 0x55, 1, 0x80}, uint8(0))
	f.Add(uint8(224), uint8(18), []byte{1, 2, 3}, []byte{3, 0xFF, 0x55, 1}, uint8(1))
	f.Fuzz(func(t *testing.T, fm, sz uint8, body, junk []byte, at uint8) {
		const cmd, sub = byte(cmdSecClaim), byte(0x01)
		fragMax := sec2FragMin + int(fm)%(sec2FragMax-sec2FragMin+1)
		size := int(sz) % 100
		body = append(body, make([]byte, size)...)[:size]
		honest := sec2Fragments(cmd, sub, body, fragMax)

		got, err := sec2Exchange(&queueRW{frames: honest}, cmd, sub, nil, size, fragMax)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("honest split: %x, %v; want %x", got, err, body)
		}

		var extra [][]byte
		for len(junk) > 0 {
			n := min(int(junk[0]), len(junk)-1)
			extra, junk = append(extra, junk[1:1+n]), junk[1+n:]
		}
		i := min(int(at), len(honest))
		mixed := append(append(append([][]byte{}, honest[:i]...), extra...), honest[i:]...)
		got, err = sec2Exchange(&queueRW{frames: mixed}, cmd, sub, nil, size, fragMax)
		if err == nil && len(got) != size {
			t.Fatalf("mixed frames gave %d bytes, want %d", len(got), size)
		}
	})
}

func TestSec2SplitAtEachSize(t *testing.T) {
	const cmd, sub = byte(cmdSecAuth), byte(0x01)
	body := make([]byte, 200)
	for i := range body {
		body[i] = byte(i + 1)
	}
	for fragMax := sec2FragMin; fragMax <= sec2FragMax; fragMax++ {
		for size := range len(body) + 1 {
			frames := sec2Fragments(cmd, sub, body[:size], fragMax)
			for _, f := range frames {
				if len(f) > fragMax {
					t.Fatalf("%d bytes, fragment size %d: a frame of %d bytes", size, fragMax, len(f))
				}
			}
			got, err := sec2Exchange(&queueRW{frames: frames}, cmd, sub, nil, size, fragMax)
			if err != nil || !bytes.Equal(got, body[:size]) {
				t.Fatalf("%d bytes, fragment size %d: got %d bytes, %v", size, fragMax, len(got), err)
			}
		}
	}
}
