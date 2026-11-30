package opendisplay

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

// monoFrame returns an 800x480 two-colour frame with a black box at box.
func monoFrame(box image.Rectangle) *image.Paletted {
	p := image.NewPaletted(image.Rect(0, 0, 800, 480), color.Palette{color.White, color.Black})
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			p.SetColorIndex(x, y, 1)
		}
	}
	return p
}

func frameOf(t *testing.T, p *image.Paletted) Frame {
	t.Helper()
	data, err := imaging.EncodeImage(p, imaging.SchemeMono)
	if err != nil {
		t.Fatal(err)
	}
	return Frame{Data: data, Compressed: imaging.Compress(data)}
}

func pipeFake(t *testing.T) (*fakeFW, *Device) {
	fw := newFakeFW(t)
	fw.pipe = true
	return fw, openFake(t, fw)
}

var monoOpts = UploadOptions{Pipe: true, Partial: imaging.PartialRegions, Scheme: imaging.SchemeMono}

// The first frame goes full with an etag; the next one goes partial against it.
func TestUpdateFullThenPartial(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1 := monoFrame(image.Rect(10, 10, 50, 50))
	res, err := d.Update(p1, frameOf(t, p1), &s, monoOpts)
	if err != nil || res != UpdatedFull {
		t.Fatalf("first update: %v, %v; want a full frame", res, err)
	}
	if s.Etag == 0 || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatalf("state etag %08x, device etag % x", s.Etag, fw.etag)
	}
	p2 := monoFrame(image.Rect(10, 10, 60, 50))
	res, err = d.Update(p2, frameOf(t, p2), &s, monoOpts)
	if err != nil || res != UpdatedPartial {
		t.Fatalf("second update: %v, %v; want partial", res, err)
	}
	want := image.Rect(48, 10, 64, 50) // the change is x 50 to 60, widened to the 8-pixel grid
	if fw.partialRect != want {
		t.Fatalf("partial rect %v, want %v", fw.partialRect, want)
	}
	oldSeg, _ := imaging.EncodeSegmentWire(p1, want, imaging.SchemeMono)
	newSeg, _ := imaging.EncodeSegmentWire(p2, want, imaging.SchemeMono)
	if !bytes.Equal(fw.image, append(oldSeg, newSeg...)) {
		t.Fatal("the stream is not the old rectangle then the new one")
	}
	if fw.refresh != protocol.RefreshPartial || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatalf("refresh %d, device etag % x, state etag %08x", fw.refresh, fw.etag, s.Etag)
	}
}

// A display that needs the whole panel in a partial gets the whole panel.
func TestUpdatePartialFullFrame(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	o := monoOpts
	o.Partial = imaging.PartialFullFrame
	p1, p2 := monoFrame(image.Rect(0, 0, 8, 8)), monoFrame(image.Rect(0, 0, 16, 8))
	if _, err := d.Update(p1, frameOf(t, p1), &s, o); err != nil {
		t.Fatal(err)
	}
	if res, err := d.Update(p2, frameOf(t, p2), &s, o); err != nil || res != UpdatedPartial {
		t.Fatalf("%v, %v", res, err)
	}
	if fw.partialRect != image.Rect(0, 0, 800, 480) {
		t.Fatalf("partial rect %v, want the whole panel", fw.partialRect)
	}
}

// The same frame again sends nothing.
func TestUpdateUnchanged(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p := monoFrame(image.Rect(10, 10, 50, 50))
	if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	starts := fw.pipeStarts
	if res, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil || res != Unchanged {
		t.Fatalf("%v, %v; want unchanged", res, err)
	}
	if fw.pipeStarts != starts {
		t.Fatal("an unchanged frame was sent")
	}
}

// After a reboot the panel shows the boot screen, so an unchanged frame
// must go again (spec/tla/State.tla, State.cfg).
func TestUpdateRebootedSendsUnchanged(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p := monoFrame(image.Rect(10, 10, 50, 50))
	if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.image, fw.etag = nil, nil // a boot: the boot screen, no etag
	o := monoOpts
	o.Rebooted = true
	if res, err := d.Update(p, frameOf(t, p), &s, o); err != nil || res != UpdatedFull {
		t.Fatalf("%v, %v; want a full frame", res, err)
	}
	if !bytes.Equal(fw.image, frameOf(t, p).Data) || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatal("the frame or its etag did not reach the device")
	}
}

// A display that shows another frame refuses the partial; the frame goes full.
func TestUpdateEtagMismatchGoesFull(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.etag = []byte{1, 2, 3, 4} // another client changed the panel
	res, err := d.Update(p2, frameOf(t, p2), &s, monoOpts)
	if err != nil || res != UpdatedFull {
		t.Fatalf("%v, %v; want a full frame", res, err)
	}
	if !bytes.Equal(fw.image, frameOf(t, p2).Data) || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatal("the full frame or its etag did not reach the device")
	}
}

// Without pipe write or on a colour panel, every frame goes full.
func TestUpdateNoPartialSupport(t *testing.T) {
	for _, o := range []UploadOptions{
		{Partial: imaging.PartialRegions, Scheme: imaging.SchemeMono},
		{Pipe: true, Partial: imaging.PartialNone, Scheme: imaging.SchemeMono},
		{Pipe: true, Partial: imaging.PartialRegions, Scheme: imaging.SchemeBWR},
	} {
		fw, d := pipeFake(t)
		var s imaging.PartialState
		p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
		for _, p := range []*image.Paletted{p1, p2} {
			if res, err := d.Update(p, frameOf(t, p), &s, o); err != nil || res != UpdatedFull {
				t.Fatalf("%+v: %v, %v; want a full frame", o, res, err)
			}
		}
		if fw.partials != 0 {
			t.Fatalf("%+v: %d partial starts", o, fw.partials)
		}
	}
}

// With FullAfter, a chain of partial refreshes ends in a full one: partials
// leave a ghost and fade the black on e-paper. The count lives in the state.
func TestUpdateFullAfter(t *testing.T) {
	_, d := pipeFake(t)
	var s imaging.PartialState
	o := monoOpts
	o.FullAfter = 2
	var got []UpdateResult
	for i := range 6 {
		p := monoFrame(image.Rect(10, 10, 20+8*i, 50))
		res, err := d.Update(p, frameOf(t, p), &s, o)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, res)
	}
	want := []UpdateResult{UpdatedFull, UpdatedPartial, UpdatedPartial, UpdatedFull, UpdatedPartial, UpdatedPartial}
	if !slices.Equal(got, want) {
		t.Fatalf("results %v, want %v", got, want)
	}
	if s.Partials != 2 {
		t.Fatalf("state counts %d partials, want 2", s.Partials)
	}
}
