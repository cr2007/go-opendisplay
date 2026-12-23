package opendisplay

import (
	"bytes"
	"image"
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
	f.Add(uint8(14), uint16(3000), true, false, false)
	f.Add(uint8(0), uint16(500), false, true, false)
	f.Fuzz(func(t *testing.T, max uint8, size uint16, keyed, pipe, compress bool) {
		fw := newFakeFW(t)
		if keyed {
			fw.key = bytes.Repeat([]byte{3}, 16)
		}
		fw.pipe = pipe
		l := &smallLink{fakeFW: fw, max: 20 + int(max)%225}
		d, err := Open(l, fw.key)
		refused := keyed && l.max < 34
		if (err != nil) != refused {
			t.Fatalf("max frame %d: open: %v", l.max, err)
		}
		if refused {
			return
		}
		data := bytes.Repeat([]byte{size8(size), 0x55, 0xAA}, 1+int(size)%6000)
		etag := uint32(1)
		fr := Frame{Data: data, Refresh: protocol.RefreshFast, Etag: &etag}
		if compress {
			fr.Compressed = imaging.Compress(data)
		}
		err = d.Send(fr, UploadOptions{Pipe: pipe})
		starts := fw.directStarts + fw.pipeStarts
		startedDoomed := err != nil && keyed && l.max < 36 && starts > 0
		if startedDoomed {
			t.Fatalf("max frame %d: %d START frames of an upload that cannot end: %v", l.max, starts, err)
		}
		if pipe && !keyed {
			updates(t, d)
		}
		if werr := d.WriteConfig(data[:int(size)%600]); werr == nil && !bytes.Equal(written(fw.cfgFrames), data[:int(size)%600]) {
			t.Fatalf("max frame %d: the config did not arrive", l.max)
		}
		if len(l.over) > 0 {
			t.Fatalf("max frame %d, session %v, pipe %v, compressed %v: wrote frames of %v bytes (send error: %v)", l.max, keyed, pipe, compress, l.over[:min(len(l.over), 4)], err)
		}
	})
}

// updates sends a full and then a partial update on a pipe display; a plaintext link of each size carries both.
func updates(t *testing.T, d *Device) {
	var s imaging.PartialState
	for _, r := range []image.Rectangle{image.Rect(0, 0, 8, 8), image.Rect(0, 0, 16, 8)} {
		p := monoFrame(r)
		if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
			t.Fatalf("max frame %d: update %v: %v", d.t.MaxFrame(), r, err)
		}
	}
}

// written gives the config data of the frames of one config write.
func written(frames [][]byte) []byte {
	if len(frames) == 1 {
		return frames[0][2:]
	}
	data := bytes.Clone(frames[0][4:])
	for _, f := range frames[1:] {
		data = append(data, f[2:]...)
	}
	return data
}

func size8(n uint16) byte { return byte(n) }
