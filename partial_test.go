package opendisplay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
)

// monoFrame gives a white 800x480 frame with box in black.
func monoFrame(box image.Rectangle) *image.Paletted {
	p := image.NewPaletted(image.Rect(0, 0, 800, 480), color.Palette{color.White, color.Black})
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			p.SetColorIndex(x, y, 1)
		}
	}
	return p
}

// frameOf encodes p as a mono frame with its compressed form.
func frameOf(t *testing.T, p *image.Paletted) Frame {
	t.Helper()
	data, err := imaging.EncodeImage(p, imaging.SchemeMono)
	if err != nil {
		t.Fatal(err)
	}
	return Frame{Data: data, Compressed: imaging.Compress(data)}
}

// pipeFake gives a fake with the pipe on and a device open on it.
func pipeFake(t *testing.T) (*fakeFW, *Device) {
	fw := newFakeFW(t)
	fw.pipe = true
	return fw, openFake(t, fw)
}

var monoOpts = UploadOptions{Pipe: true, Partial: imaging.PartialRegions, Scheme: imaging.SchemeMono}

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
	want := image.Rect(48, 10, 64, 50)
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

func TestUpdateTinyPartialSendsEnd(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1 := monoFrame(image.Rect(10, 10, 50, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	p2 := monoFrame(image.Rect(10, 10, 50, 50))
	p2.SetColorIndex(700, 400, 1)
	res, err := d.Update(p2, frameOf(t, p2), &s, monoOpts)
	if err != nil || res != UpdatedPartial || fw.compressed {
		t.Fatalf("one-pixel update: %v, %v, compressed %v; want an uncompressed partial", res, err, fw.compressed)
	}
	if fw.refresh != protocol.RefreshPartial || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatalf("refresh %d, device etag % x, state etag %08x", fw.refresh, fw.etag, s.Etag)
	}
}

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

func TestUpdateRebootedSendsUnchanged(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p := monoFrame(image.Rect(10, 10, 50, 50))
	if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.image, fw.etag = nil, nil
	o := monoOpts
	o.Rebooted = true
	if res, err := d.Update(p, frameOf(t, p), &s, o); err != nil || res != UpdatedFull {
		t.Fatalf("%v, %v; want a full frame", res, err)
	}
	if !bytes.Equal(fw.image, frameOf(t, p).Data) || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatal("the frame or its etag did not reach the device")
	}
}

func TestUpdateVerify(t *testing.T) {
	for _, support := range []imaging.PartialUpdateSupport{imaging.PartialRegions, imaging.PartialFullFrame} {
		fw, d := pipeFake(t)
		var s imaging.PartialState
		o := monoOpts
		o.Verify, o.Partial = true, support
		p := monoFrame(image.Rect(10, 10, 50, 50))
		update := func(want UpdateResult) {
			t.Helper()
			if res, err := d.Update(p, frameOf(t, p), &s, o); err != nil || res != want {
				t.Fatalf("support %d: %v, %v; want %v", support, res, err, want)
			}
			if len(fw.etag) != 4 || binary.BigEndian.Uint32(fw.etag) != s.Etag {
				t.Fatalf("support %d: the state and the display have other etags", support)
			}
		}
		update(UpdatedFull)
		s.Partials = 3
		partials := fw.partials
		update(Unchanged)
		if fw.partials != partials+1 || s.Partials != 3 {
			t.Fatalf("support %d: %d partials, count %d; want one check that does not count", support, fw.partials-partials, s.Partials)
		}
		if support == imaging.PartialRegions && fw.partialRect != image.Rect(0, 0, 8, 1) {
			t.Fatalf("check of %v, want 8x1", fw.partialRect)
		}
		fw.image, fw.etag = nil, nil
		update(UpdatedFull)
		if !bytes.Equal(fw.image, frameOf(t, p).Data) {
			t.Fatal("the display does not show the frame after the check")
		}
	}
}

func TestUpdateEtagMismatchGoesFull(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.etag = []byte{1, 2, 3, 4}
	res, err := d.Update(p2, frameOf(t, p2), &s, monoOpts)
	if err != nil || res != UpdatedFull {
		t.Fatalf("%v, %v; want a full frame", res, err)
	}
	if !bytes.Equal(fw.image, frameOf(t, p2).Data) || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatal("the full frame or its etag did not reach the device")
	}
}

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

func TestUpdateFullShare(t *testing.T) {
	_, d := pipeFake(t)
	var s imaging.PartialState
	o := monoOpts
	o.FullShare = 0.2
	frames := []image.Rectangle{image.Rect(10, 10, 50, 50), image.Rect(10, 10, 60, 50), image.Rect(0, 0, 800, 200), image.Rect(0, 0, 800, 260)}
	var got []UpdateResult
	for _, r := range frames {
		p := monoFrame(r)
		res, err := d.Update(p, frameOf(t, p), &s, o)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, res)
	}
	want := []UpdateResult{UpdatedFull, UpdatedPartial, UpdatedFull, UpdatedPartial}
	if !slices.Equal(got, want) {
		t.Fatalf("results %v, want %v", got, want)
	}
	o.FullShare = 0
	p := monoFrame(image.Rect(0, 0, 10, 10))
	if res, err := d.Update(p, frameOf(t, p), &s, o); err != nil || res != UpdatedPartial {
		t.Fatalf("FullShare 0 and a large change: %v, %v; want a partial refresh", res, err)
	}
}

func TestUpdateFullShareOrigin(t *testing.T) {
	_, d := pipeFake(t)
	var s imaging.PartialState
	o := monoOpts
	o.FullShare = 0.2
	for i, want := range []UpdateResult{UpdatedFull, UpdatedPartial} {
		p := monoFrame(image.Rect(10, 10, 50+10*i, 50))
		p.Rect = p.Rect.Add(image.Pt(100, 50))
		if res, err := d.Update(p, frameOf(t, p), &s, o); err != nil || res != want {
			t.Fatalf("update %d of a frame with origin (100,50): %v, %v; want %v", i, res, err, want)
		}
	}
}

func TestUpdateFailedPartialStreamGoesFull(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.nackData = true
	res, err := d.Update(p2, frameOf(t, p2), &s, monoOpts)
	if err != nil || res != UpdatedFull {
		t.Fatalf("%v, %v; want a full frame after the refused stream", res, err)
	}
	if fw.partials != 1 || !bytes.Equal(fw.image, frameOf(t, p2).Data) || binary.BigEndian.Uint32(fw.etag) != s.Etag {
		t.Fatal("the full frame or its etag did not reach the device")
	}
}

func TestUpdateLostLinkDoesNotGoFull(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	starts := fw.pipeStarts + fw.directStarts
	fw.drop = func(int, int) bool { fw.dropLink = true; return true }
	if _, err := d.Update(p2, frameOf(t, p2), &s, monoOpts); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("error %v, want ErrDisconnected", err)
	}
	if n := fw.pipeStarts + fw.directStarts - starts; n != 1 || fw.partials != 1 || s.Etag != 0 {
		t.Fatalf("%d more STARTs, %d partials, state etag %08x; want only the partial START and no state", n, fw.partials, s.Etag)
	}
}

func TestUpdateAfterTimedOutSendGoesFull(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2, p3 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(400, 200, 500, 300)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.refreshFails = 1
	if err := d.Send(frameOf(t, p2), monoOpts); !errors.Is(err, ErrRefreshTimeout) {
		t.Fatalf("send: %v, want ErrRefreshTimeout", err)
	}
	fw.refreshFails = 0
	if res, err := d.Update(p3, frameOf(t, p3), &s, monoOpts); err != nil || res != UpdatedFull {
		t.Fatalf("update on a panel that shows another frame: %v, %v; want a full frame", res, err)
	}
}

func TestBytesSentCountsEachUpdate(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	var sent [2]uint64
	for i, box := range []image.Rectangle{image.Rect(10, 10, 50, 50), image.Rect(10, 10, 60, 50)} {
		p := monoFrame(box)
		before, wire := d.BytesSent(), fw.wireBytes
		if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
			t.Fatal(err)
		}
		sent[i] = d.BytesSent() - before
		if want := uint64(fw.wireBytes - wire); sent[i] != want {
			t.Fatalf("update %d: BytesSent grew by %d, the transport got %d", i, sent[i], want)
		}
	}
	if sent[1] == 0 || sent[1] >= sent[0] {
		t.Fatalf("partial sent %d bytes, full sent %d; want 0 < partial < full", sent[1], sent[0])
	}
}

func TestUpdateRefreshErrorAfterFrameSendsFullNext(t *testing.T) {
	fw, d := pipeFake(t)
	var s imaging.PartialState
	p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
	if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
		t.Fatal(err)
	}
	fw.refreshFails = 1
	if _, err := d.Update(p2, frameOf(t, p2), &s, monoOpts); !errors.Is(err, ErrRefreshTimeout) {
		t.Fatalf("error %v, want ErrRefreshTimeout", err)
	}
	if fw.partials != 1 || s.Etag != 0 || fw.etag != nil {
		t.Fatalf("%d partials, state etag %08x, device etag % x; want the frame on the display, no state and no etag", fw.partials, s.Etag, fw.etag)
	}
	fw.refreshFails = 0
	if res, err := d.Update(p2, frameOf(t, p2), &s, monoOpts); err != nil || res != UpdatedFull {
		t.Fatalf("resend gave %v, %v; want a full frame", res, err)
	}
}

type wideLink struct{ *fakeFW }

func (wideLink) MaxFrame() int { return protocol.DefaultMaxFrame + 1 }

func TestUpdatePartialFollowsPipeRule(t *testing.T) {
	for name, setup := range map[string]func(fw *fakeFW) *Device{
		"wide link": func(fw *fakeFW) *Device {
			d, err := Open(wideLink{fw}, nil)
			if err != nil {
				t.Fatal(err)
			}
			return d
		},
		"pipe off": func(fw *fakeFW) *Device {
			d := openFake(t, fw)
			d.noPipe = true
			return d
		},
	} {
		t.Run(name, func(t *testing.T) {
			fw := newFakeFW(t)
			fw.pipe = true
			d := setup(fw)
			var s imaging.PartialState
			p1, p2 := monoFrame(image.Rect(10, 10, 50, 50)), monoFrame(image.Rect(10, 10, 60, 50))
			if _, err := d.Update(p1, frameOf(t, p1), &s, monoOpts); err != nil {
				t.Fatal(err)
			}
			res, err := d.Update(p2, frameOf(t, p2), &s, monoOpts)
			if err != nil || res != UpdatedFull || fw.pipeStarts != 0 {
				t.Fatalf("%v, %v, %d pipe starts; want a full direct write and none", res, err, fw.pipeStarts)
			}
		})
	}
}

func TestUpdateNeverSendsAStartTheFirmwareRefuses(t *testing.T) {
	for _, size := range []image.Point{{800, 480}, {122, 250}, {250, 122}, {296, 128}, {7, 9}, {8, 8}} {
		fw, d := pipeFake(t)
		fw.panel = fwsim.Panel{W: size.X, H: size.Y}
		var s imaging.PartialState
		var prev *image.Paletted
		for i, box := range []image.Rectangle{
			image.Rect(0, 0, 3, 3), image.Rect(1, 1, 6, 7), image.Rect(size.X-3, size.Y-3, size.X, size.Y),
			image.Rect(size.X/2-2, 0, size.X/2+3, size.Y), image.Rect(0, 0, size.X, size.Y),
		} {
			// Step 1: Invert box in a copy of the last frame.
			p := image.NewPaletted(image.Rect(0, 0, size.X, size.Y), color.Palette{color.White, color.Black})
			if prev != nil {
				copy(p.Pix, prev.Pix)
			}
			for y := box.Min.Y; y < box.Max.Y; y++ {
				for x := box.Min.X; x < box.Max.X; x++ {
					p.SetColorIndex(x, y, uint8(1-p.ColorIndexAt(x, y)))
				}
			}
			// Step 2: Send the frame with Update.
			data, err := imaging.EncodeImage(p, imaging.SchemeMono)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.Update(p, Frame{Data: data, Compressed: imaging.Compress(data)}, &s, monoOpts); err != nil {
				t.Fatalf("%v update %d: %v", size, i, err)
			}
			prev = p
		}
		if fw.startNACKs != 0 {
			t.Errorf("%v: the display refused %d START frames", size, fw.startNACKs)
		}
	}
}

func TestSendPartialTellsIfPartialDataWentOut(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*fakeFW)
		ok   bool
	}{
		{"sent", func(*fakeFW) {}, true},
		{"no pipe", func(fw *fakeFW) { fw.pipe = false }, false},
		{"data NACK", func(fw *fakeFW) { fw.nackData = true }, true},
	} {
		synctest.Test(t, func(t *testing.T) {
			fw, d := pipeFake(t)
			var s imaging.PartialState
			p := monoFrame(image.Rect(10, 10, 50, 50))
			if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
				t.Fatal(err)
			}
			c.set(fw)
			if ok, err := d.sendPartial(p, image.Rect(0, 0, 8, 8), &s, monoOpts); ok != c.ok {
				t.Errorf("%s: ok %v, %v; want %v", c.name, ok, err, c.ok)
			}
		})
	}
}
