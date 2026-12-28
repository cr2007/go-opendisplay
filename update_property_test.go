package opendisplay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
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
	otherShape := a == nil || b == nil || a.Rect != b.Rect
	if otherShape {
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
	refuseData := r.refuse && !r.dropLink && protocol.Code(frame) == protocol.CmdPipeWriteData
	if refuseData {
		r.refuse, r.etag = false, nil
		r.reply([]byte{0xFF, 0x81, 0x01, 0x00, 0, 0, 0, 0})
		return nil
	}
	return r.fakeFW.Write(frame, withResponse)
}

func reconnect(t *testing.T, old *fakeFW) (*refusingFW, *Device) {
	fw := &refusingFW{fakeFW: newFakeFW(t)}
	fw.panel = fwsim.Panel{W: 128, H: 64}
	fw.pipe, fw.image, fw.etag, fw.partials = true, old.image, old.etag, old.partials
	d, err := Open(fw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return fw, d
}

type panelRun struct {
	fw              *refusingFW
	d               *Device
	s               imaging.PartialState
	shown           *image.Paletted
	rebooted, stale bool
}

func FuzzUpdateShowsTarget(f *testing.F) {
	f.Add(byte(0), []byte{0, 1, 0, 2, 1, 0, 0x40, 2, 0, 0, 3, 0})
	f.Add(byte(3), []byte{0, 1, 0, 0x82, 2, 0, 0, 3, 0, 0xC0, 0, 0, 0, 3, 0})
	f.Add(byte(0), []byte{0, 1, 0, 0xC0, 0, 0, 0, 1, 0, 0x41, 2, 0})
	f.Add(byte(0), []byte{0, 1, 0, 0, 3, 3, 0, 2, 0})
	f.Add(byte(8), []byte{0, 1, 8, 0, 2, 0x18})
	f.Add(byte(0), []byte{0, 1, 0, 0, 3, 7})
	f.Fuzz(func(t *testing.T, opt byte, ops []byte) {
		if len(ops) > 48 {
			return
		}
		o := monoOpts
		o.FullAfter = int(opt % 4)
		o.FullShare = []float64{0, 0.02, 0.2, 0.5}[opt>>2%4]
		o.Verify = opt&16 != 0
		var runs [2]*panelRun
		for k := range runs {
			fw, d := reconnect(t, newFakeFW(t))
			runs[k] = &panelRun{fw: fw, d: d}
		}
		for i := 0; i+2 < len(ops); i += 3 {
			res0, err0 := runs[0].step(t, o, ops[i:i+3], false)
			res1, err1 := runs[1].step(t, o, ops[i:i+3], true)
			a, b := runs[0].fw, runs[1].fw
			originMatters := res0 != res1 || (err0 == nil) != (err1 == nil) || !bytes.Equal(a.image, b.image) || (a.etag == nil) != (b.etag == nil)
			if originMatters {
				t.Fatalf("step %d: the frame gives %v, %v; the same frame at another origin gives %v, %v", i/3, res0, err0, res1, err1)
			}
		}
	})
}

// step runs one upload of op on r and checks that an etag on the display that
// the state names belongs to the frame that the panel shows.
func (r *panelRun) step(t *testing.T, o UploadOptions, op []byte, shift bool) (UpdateResult, error) {
	t.Helper()
	// Step 1: Reboot the display, or set the faults of the upload.
	fault, arg, flags, fw := op[0]>>6, int(op[0]&0x3F), op[2], r.fw
	if fault == 3 {
		fw.image, fw.etag, r.shown, r.rebooted = nil, nil, nil, true
		return Unchanged, nil
	}
	fw.refuse = fault == 1
	if fault == 2 {
		fw.drop = func(idx, _ int) bool {
			if idx == arg {
				fw.dropLink = true
			}
			return idx == arg
		}
	}
	if flags&2 != 0 && fault != 2 {
		fw.refreshFails = 1
	}
	// Step 2: Send or update the frame, at another origin when shift is set.
	p, at := updateFrame(int(op[1])), updateFrame(int(op[1]))
	if shift && flags&8 != 0 {
		at.Rect = at.Rect.Add(image.Pt(1+7*int(flags>>4), 1+3*int(flags>>4)))
	}
	frame := frameOf(t, at)
	if flags&4 != 0 {
		frame.Compressed = nil
	}
	partials, before, send := fw.partials, r.shown, flags&1 != 0
	o.Rebooted = r.rebooted
	res := UpdatedFull
	var err error
	if send {
		err = r.d.Send(frame, o)
	} else {
		res, err = r.d.Update(at, frame, &r.s, o)
	}
	refusedFull := fault == 1 && !fw.refuse && fw.partials == partials
	fw.refuse, fw.drop, fw.refreshFails = false, nil, 0
	// Step 3: Record what the panel shows.
	timedOut := errors.Is(err, ErrRefreshTimeout) && flags&2 != 0
	switch {
	case errors.Is(err, ErrDisconnected):
		r.fw, r.d = reconnect(t, fw.fakeFW)
	case err == nil && !send:
		mustShow := res != Unchanged || !r.stale || o.Verify
		if mustShow {
			checkShown(t, fw.fakeFW, res, before, p, frame)
			r.shown = p
		}
		r.rebooted = false
	case err == nil, timedOut:
		if send && !bytes.Equal(fw.image, frame.Data) {
			t.Fatalf("send: %v, but the display does not hold the frame", err)
		}
		r.shown, r.rebooted = p, r.rebooted && err != nil
	case !refusedFull:
		t.Fatalf("step (fault %d, flags %#x): %v, %v; want the frame or ErrDisconnected", fault, flags, res, err)
	}
	r.stale = send || r.stale && res == Unchanged
	// Step 4: Check the etag of the state against the display.
	takes := r.s.Etag != 0 && len(r.fw.etag) == 4 && binary.BigEndian.Uint32(r.fw.etag) == r.s.Etag
	gone := r.s.Etag != 0 && !r.stale && !takes
	wrongFrame := takes && !samePixels(r.s.Last(), r.shown, image.Rectangle{})
	etagWrong := gone || wrongFrame
	if etagWrong {
		t.Fatalf("step (fault %d, flags %#x, %v, %v): the display takes the state etag, but it shows another frame, or the state etag is gone", fault, flags, res, err)
	}
	return res, err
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
