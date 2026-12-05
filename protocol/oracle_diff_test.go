//go:build oracle

package protocol

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/oracle"
)

func randomBytes(r *rand.Rand, max int) []byte {
	b := make([]byte, r.IntN(max+1))
	for i := range b {
		b[i] = byte(r.IntN(256))
	}
	return b
}

func randomFrame(r *rand.Rand) (req map[string]any, got [][]byte) {
	u32 := func() int64 { return []int64{0, 1, 0xFFFFFFFF, int64(r.Uint32())}[r.IntN(4)] }
	u16 := func() int { return []int{0, 1, 0xFFFF, r.IntN(0x10000)}[r.IntN(4)] }
	data := randomBytes(r, []int{0, 20, 300, 1500}[r.IntN(4)])
	etag := func(v int64) *uint32 {
		if v < 0 {
			return nil
		}
		u := uint32(v)
		return &u
	}
	req = map[string]any{"op": "frame", "data": data}
	switch r.IntN(8) {
	case 0:
		s := []int{0, 1, 60, 65535, r.IntN(0x10000)}[r.IntN(5)]
		req["name"], req["args"] = "deep_sleep", []int{s}
		got = [][]byte{DeepSleep(s)}
	case 1:
		first, rest := ConfigWrite(data)
		req["name"], req["args"] = "config_write", []int{}
		got = append([][]byte{first}, rest...)
	case 2:
		size, mx := r.IntN(1<<20), []int{MaxStartPayload, 154, 20 + r.IntN(300)}[r.IntN(3)]
		s, rest := DirectWriteStartCompressed(size, data, mx)
		req["name"], req["args"] = "dw_start_compressed", []int{size, mx}
		got = [][]byte{s, rest}
	case 3, 4:
		refresh, e := r.IntN(256), []int64{-1, u32()}[r.IntN(2)]
		name := []string{"dw_end", "pipe_end"}[r.IntN(2)]
		req["name"], req["args"] = name, []int64{int64(refresh), e}
		if name == "dw_end" {
			got = [][]byte{DirectWriteEnd(byte(refresh), etag(e))}
		} else {
			got = [][]byte{PipeEnd(byte(refresh), etag(e))}
		}
	case 5:
		old, nw, flags := u32(), u32(), r.IntN(256)
		x, y, w, h := u16(), u16(), u16(), u16()
		mx := []int{MaxStartPayload, 154, 20 + r.IntN(300)}[r.IntN(3)]
		s, rest := PartialStart(uint32(old), uint32(nw), byte(flags), uint16(x), uint16(y), uint16(w), uint16(h), data, mx)
		req["name"], req["args"] = "partial_start", []int64{old, nw, int64(flags), int64(x), int64(y), int64(w), int64(h), int64(mx)}
		got = [][]byte{s, rest}
	case 6:
		comp, win, ack, mf, total := r.IntN(2), r.IntN(256), r.IntN(256), u16(), u32()
		args := []int64{int64(comp), int64(win), int64(ack), int64(mf), total}
		var p *PipePartial
		if r.IntN(2) == 0 {
			p = &PipePartial{uint32([]int64{0, u32()}[min(r.IntN(8), 1)]), uint16(u16()), uint16(u16()), uint16(u16()), uint16(u16())}
			args = append(args, int64(p.OldEtag), int64(p.X), int64(p.Y), int64(p.W), int64(p.H))
		}
		req["name"], req["args"] = "pipe_start", args
		if b, err := PipeStart(comp == 1, byte(win), byte(ack), uint16(mf), uint32(total), p); err == nil {
			got = [][]byte{b}
		}
	default:
		seq := r.IntN(256)
		req["name"], req["args"] = "pipe_data", []int{seq}
		got = [][]byte{PipeData(byte(seq), data)}
	}
	return req, got
}

func TestDiffFrames(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 5000)
	for i := range n {
		req, got := randomFrame(r)
		var py struct {
			Parts [][]byte
			Error string
		}
		w.Call(t, req, &py)
		if (got == nil) != (py.Error != "") || !slices.EqualFunc(got, py.Parts, bytes.Equal) {
			t.Errorf("case %d %v %v (%d data bytes):\n Go %x\n Py %x %s", i, req["name"], req["args"], len(req["data"].([]byte)), got, py.Parts, py.Error)
		}
	}
}

func TestDiffAckedIndexes(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 5000)
	for range n {
		hs, mask, base := r.IntN(256), []uint32{0, 1, 0xFFFFFFFF, r.Uint32()}[r.IntN(4)], r.IntN(600)
		got := []int{}
		AckedIndexes(byte(hs), mask, base, func(i int) { got = append(got, i) })
		slices.Sort(got)
		got = slices.Compact(got)
		var py struct{ Acked []int }
		w.Call(t, map[string]any{"op": "acks", "hs": hs, "mask": mask, "base": base}, &py)
		if !slices.Equal(got, py.Acked) && (len(got) > 0 || len(py.Acked) > 0) {
			t.Errorf("hs %d mask %#x base %d: Go %v, Python %v", hs, mask, base, got, py.Acked)
		}
	}
}
