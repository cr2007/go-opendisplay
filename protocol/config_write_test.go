package protocol

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
)

// configSaves gives each config that a display saves from the frames of one
// write, and false when it refuses a frame. Firmware 2.x ends a write at the
// count of chunks, and firmware 3.x (v3) at the count of bytes.
func configSaves(frames [][]byte, v3 bool) (saved [][]byte, ok bool) {
	// Step 1: take the first frame.
	first := frames[0][2:]
	if len(first) <= 200 {
		return [][]byte{first}, len(first) > 0 && len(frames) == 1
	}
	total := int(binary.LittleEndian.Uint16(first))
	badTotal := v3 && (total <= 200 || total > 4000)
	if len(first) != 202 || badTotal {
		return nil, false
	}
	// Step 2: take the chunks. A chunk after the end of the write is refused.
	buf, chunks, open := bytes.Clone(first[2:]), 1, true
	for _, f := range frames[1:] {
		p := f[2:]
		refused := len(p) == 0 || len(p) > 200 || !open || chunks >= 20
		if refused {
			return saved, false
		}
		buf, chunks = append(buf, p...), chunks+1
		end := chunks >= (total+199)/200
		if v3 {
			end = len(buf) == total
		}
		if end {
			saved, open = append(saved, buf), false
		}
	}
	return saved, true
}

func TestConfigWriteAtEachSize(t *testing.T) {
	data := make([]byte, config.MaxConfigSize+250)
	for i := range data {
		data[i] = byte(i*7 + i/256)
	}
	for size := 1; size <= len(data); size++ {
		first, rest := ConfigWrite(data[:size])
		for _, v3 := range []bool{false, true} {
			saved, ok := configSaves(append([][]byte{first}, rest...), v3)
			whole := ok && len(saved) == 1 && bytes.Equal(saved[0], data[:size])
			refused := !ok && len(saved) == 0
			if size <= config.MaxConfigSize && !whole {
				t.Fatalf("%d bytes, firmware 3.x %v: the display does not save the whole config once: %d saves, all frames taken %v", size, v3, len(saved), ok)
			}
			if size > config.MaxConfigSize && !refused {
				t.Fatalf("%d bytes are above the limit, but the display (3.x %v) saves %d configs", size, v3, len(saved))
			}
		}
	}
}
