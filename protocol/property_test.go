package protocol

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

func FuzzConfigReaderAnyOrder(f *testing.F) {
	f.Add([]byte("0123456789abcdefghijklmnopqrstuvwxyz"), uint64(1), uint64(2))
	f.Add(bytes.Repeat([]byte{7}, 900), uint64(3), uint64(4))
	f.Fuzz(func(t *testing.T, cfg []byte, cut, order uint64) {
		if len(cfg) == 0 || len(cfg) > 4000 {
			return
		}
		r := rand.New(rand.NewPCG(cut, order))
		var frames [][]byte
		for i, rest := 0, cfg; len(rest) > 0; i++ {
			n := min(len(rest), 1+r.IntN(240))
			f := binary.LittleEndian.AppendUint16([]byte{0x00, 0x40}, uint16(i))
			if i == 0 {
				f = binary.LittleEndian.AppendUint16(f, uint16(len(cfg)))
			}
			frames, rest = append(frames, append(f, rest[:n]...)), rest[n:]
		}
		if len(frames) > maxConfigChunks {
			return
		}
		r.Shuffle(len(frames), func(i, j int) { frames[i], frames[j] = frames[j], frames[i] })
		var cr ConfigReader
		for i, f := range frames {
			done, err := cr.Add(f)
			if err != nil {
				t.Fatalf("chunk %d of %d: %v", i+1, len(frames), err)
			}
			if done != (i == len(frames)-1) {
				t.Fatalf("done %v after %d of %d chunks", done, i+1, len(frames))
			}
		}
		if !bytes.Equal(cr.Bytes(), cfg) {
			t.Fatalf("got %d bytes, want the %d bytes sent", len(cr.Bytes()), len(cfg))
		}
	})
}

func FuzzConfigReaderStrayChunk(f *testing.F) {
	f.Add([]byte("0123456789abcdefghijklmnopqrstuvwxyz"), uint64(1), uint64(2))
	f.Add(bytes.Repeat([]byte{7}, 900), uint64(3), uint64(4))
	f.Fuzz(func(t *testing.T, cfg []byte, cut, order uint64) {
		if len(cfg) == 0 || len(cfg) > 4000 {
			return
		}
		r := rand.New(rand.NewPCG(cut, order))
		var frames [][]byte
		for i, rest := 0, cfg; len(rest) > 0; i++ {
			n := min(len(rest), 1+r.IntN(240))
			f := binary.LittleEndian.AppendUint16([]byte{0x00, 0x40}, uint16(i))
			if i == 0 {
				f = binary.LittleEndian.AppendUint16(f, uint16(len(cfg)))
			}
			frames, rest = append(frames, append(f, rest[:n]...)), rest[n:]
		}
		if len(frames)+8 > maxConfigChunks {
			return
		}
		for _, k := range r.Perm(4)[:1+r.IntN(3)] {
			frames = append(frames, append(binary.LittleEndian.AppendUint16([]byte{0x00, 0x40}, uint16(len(frames)+k)), "STRAY"...))
		}
		r.Shuffle(len(frames), func(i, j int) { frames[i], frames[j] = frames[j], frames[i] })
		var cr ConfigReader
		for _, f := range frames {
			done, err := cr.Add(f)
			if err != nil {
				return
			}
			if done && !bytes.Equal(cr.Bytes(), cfg) {
				t.Fatalf("done with %d bytes, want the %d bytes sent", len(cr.Bytes()), len(cfg))
			}
		}
	})
}
