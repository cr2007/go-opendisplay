package opendisplay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

var updateShapes = []image.Rectangle{
	image.Rect(0, 0, 0, 0),
	image.Rect(8, 8, 40, 24),
	image.Rect(8, 8, 48, 24),
	image.Rect(64, 32, 120, 60),
}

func updateFrame(i int) *image.Paletted {
	p := image.NewPaletted(image.Rect(0, 0, 128, 64), color.Palette{color.White, color.Black})
	box := updateShapes[i%len(updateShapes)]
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			p.SetColorIndex(x, y, 1)
		}
	}
	return p
}

func samePixels(a, b *image.Paletted, skip image.Rectangle) bool {
	if a == nil || b == nil || a.Rect != b.Rect {
		return false
	}
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			if !image.Pt(x, y).In(skip) && a.ColorIndexAt(x, y) != b.ColorIndexAt(x, y) {
				return false
			}
		}
	}
	return true
}

type refusingFW struct {
	*fakeFW
	refuse bool
}

func (r *refusingFW) Write(frame []byte, withResponse bool) error {
	if r.refuse && !r.dropLink && protocol.Code(frame) == protocol.CmdPipeWriteData {
		r.refuse, r.etag = false, nil
		r.reply([]byte{0xFF, 0x81, 0x01, 0x00, 0, 0, 0, 0})
		return nil
	}
	return r.fakeFW.Write(frame, withResponse)
}

func reconnect(t *testing.T, old *fakeFW) (*refusingFW, *Device) {
	fw := &refusingFW{fakeFW: newFakeFW(t)}
	fw.pipe, fw.image, fw.etag, fw.partials = true, old.image, old.etag, old.partials
	d, err := Open(fw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return fw, d
}

func FuzzUpdateShowsTarget(f *testing.F) {
	f.Add(byte(0), []byte{0, 1, 2, 1, 0x40, 2, 0, 3})
	f.Add(byte(3), []byte{0, 1, 0x82, 2, 0, 3, 0xC0, 0, 0, 3})
	f.Add(byte(0), []byte{0, 1, 0xC0, 0, 0, 1, 0x41, 2})
	f.Fuzz(func(t *testing.T, fullAfter byte, ops []byte) {
		if len(ops) > 32 {
			return
		}
		fw, d := reconnect(t, newFakeFW(t))
		var s imaging.PartialState
		var shown *image.Paletted
		rebooted := false
		o := monoOpts
		o.FullAfter = int(fullAfter % 4)
		for i := 0; i+1 < len(ops); i += 2 {
			kind, arg := ops[i]>>6, int(ops[i]&0x3F)
			p := updateFrame(int(ops[i+1]))
			switch kind {
			case 3:
				fw.image, fw.etag, shown, rebooted = nil, nil, nil, true
				continue
			case 1:
				fw.refuse = true
			case 2:
				fw.drop = func(idx, _ int) bool {
					if idx == arg {
						fw.dropLink = true
					}
					return idx == arg
				}
			}
			partials, before, frame := fw.partials, shown, frameOf(t, p)
			o.Rebooted = rebooted
			res, err := d.Update(p, frame, &s, o)
			refusedPartial := kind == 1 && !fw.refuse && fw.partials > partials
			refusedFull := kind == 1 && !fw.refuse && fw.partials == partials
			fw.refuse, fw.drop = false, nil
			switch {
			case errors.Is(err, ErrDisconnected):
				fw, d = reconnect(t, fw.fakeFW)
			case err != nil && !refusedFull:
				t.Fatalf("step %d (kind %d, refused partial %v): %v, %v; want the frame or ErrDisconnected", i/2, kind, refusedPartial, res, err)
			case err == nil:
				checkShown(t, fw.fakeFW, res, before, p, frame)
				shown, rebooted = p, false
			}
			if s.Etag != 0 && (len(fw.etag) != 4 || binary.BigEndian.Uint32(fw.etag) != s.Etag || !samePixels(s.Last(), shown, image.Rectangle{})) {
				t.Fatalf("step %d: the state names a frame that the display does not show", i/2)
			}
		}
	})
}

func checkShown(t *testing.T, fw *fakeFW, res UpdateResult, before, p *image.Paletted, frame Frame) {
	t.Helper()
	switch res {
	case Unchanged:
		if !samePixels(before, p, image.Rectangle{}) {
			t.Fatal("unchanged, but the display does not show the frame")
		}
	case UpdatedFull:
		if !bytes.Equal(fw.image, frame.Data) {
			t.Fatal("full, but the display does not hold the frame")
		}
	case UpdatedPartial:
		r := fw.partialRect
		oldSeg, _ := imaging.EncodeSegmentWire(before, r, imaging.SchemeMono)
		newSeg, _ := imaging.EncodeSegmentWire(p, r, imaging.SchemeMono)
		if !samePixels(before, p, r) || !bytes.Equal(fw.image, append(oldSeg, newSeg...)) {
			t.Fatal("partial, but the display does not show the frame")
		}
	}
}
