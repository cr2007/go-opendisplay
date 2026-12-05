package opendisplay

import (
	"bytes"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

type smallLink struct {
	*fakeFW
	max  int
	over []int
}

func (l *smallLink) MaxFrame() int { return l.max }

func (l *smallLink) Write(frame []byte, withResponse bool) error {
	if len(frame) > l.max {
		l.over = append(l.over, len(frame))
	}
	return l.fakeFW.Write(frame, withResponse)
}

func FuzzFramesFitTheLink(f *testing.F) {
	f.Add(uint8(200), uint16(3000), true, false, false)
	f.Add(uint8(100), uint16(500), false, true, true)
	f.Fuzz(func(t *testing.T, max uint8, size uint16, keyed, pipe, compress bool) {
		fw := newFakeFW(t)
		if keyed {
			fw.key = bytes.Repeat([]byte{3}, 16)
		}
		fw.pipe = pipe
		l := &smallLink{fakeFW: fw, max: 64 + int(max)%181}
		d, err := Open(l, fw.key)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		data := bytes.Repeat([]byte{size8(size), 0x55, 0xAA}, 1+int(size)%6000)
		fr := Frame{Data: data, Refresh: protocol.RefreshFast}
		if compress {
			fr.Compressed = imaging.Compress(data)
		}
		err = d.Send(fr, UploadOptions{Pipe: pipe})
		if len(l.over) > 0 {
			t.Fatalf("max frame %d, session %v, pipe %v, compressed %v: wrote frames of %v bytes (send error: %v)", l.max, keyed, pipe, compress, l.over[:min(len(l.over), 4)], err)
		}
	})
}

func size8(n uint16) byte { return byte(n) }
