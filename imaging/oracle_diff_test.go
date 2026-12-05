//go:build oracle

package imaging

import (
	"bytes"
	"compress/flate"
	"hash/adler32"
	"math/rand/v2"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/oracle"
)

func repeatData(r *rand.Rand) []byte {
	var b []byte
	size := r.IntN(6000)
	alpha := 1 + r.IntN(256)
	for len(b) < size {
		if len(b) < 3 || r.IntN(3) == 0 {
			for range 1 + r.IntN(40) {
				b = append(b, byte(r.IntN(alpha)))
			}
			continue
		}
		dist := []int{1 + r.IntN(len(b)), 480 + r.IntN(70), 511, 512, 513, 1 + r.IntN(1200)}[r.IntN(6)]
		dist = min(dist, len(b))
		for range 3 + r.IntN(300) {
			b = append(b, b[len(b)-dist])
		}
	}
	return b
}

func TestDiffInflate9Strict(t *testing.T) {
	w := oracle.Start(t)
	for _, dist := range []int{512, 513} {
		src := make([]byte, dist)
		rand.NewChaCha8([32]byte{}).Read(src)
		data := bytes.Repeat(src, 3)
		var fb bytes.Buffer
		fw, _ := flate.NewWriter(&fb, 6)
		fw.Write(data)
		fw.Close()
		s := adler32.Checksum(data)
		z := append(append([]byte{0x18, 31 - 0x1800%31}, fb.Bytes()...), byte(s>>24), byte(s>>16), byte(s>>8), byte(s))
		var got struct{ Error string }
		w.Call(t, map[string]any{"op": "inflate9", "data": z}, &got)
		if (got.Error != "") != (dist > 512) {
			t.Errorf("distance %d: error %q", dist, got.Error)
		}
	}
}

func TestDiffCompressInflate9(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 2000)
	for i := range n {
		data := repeatData(r)
		z := Compress(data)
		if bits, ok := ZlibWindowBits(z); !ok || bits != FirmwareWindowBits {
			t.Fatalf("case %d: header window %d bits", i, bits)
		}
		var got struct {
			Out   []byte
			Error string
		}
		w.Call(t, map[string]any{"op": "inflate9", "data": z}, &got)
		if got.Error != "" || !bytes.Equal(got.Out, data) {
			t.Fatalf("case %d (%d bytes): Python wbits=9 inflate: %s, equal %v", i, len(data), got.Error, bytes.Equal(got.Out, data))
		}
	}
}
