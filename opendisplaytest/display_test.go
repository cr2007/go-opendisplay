package opendisplaytest_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/opendisplaytest"
	"github.com/cr2007/go-opendisplay/protocol"
)

var opts = opendisplay.UploadOptions{Pipe: true, Partial: imaging.PartialRegions, Scheme: imaging.SchemeMono}

func panel(t *testing.T) (*opendisplaytest.Display, *opendisplay.Device) {
	t.Helper()
	fd, err := opendisplaytest.New(&config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
		Displays: []config.DisplayConfig{{PixelWidth: 800, PixelHeight: 480}}})
	if err != nil {
		t.Fatal(err)
	}
	return fd, open(t, fd)
}

func open(t *testing.T, fd *opendisplaytest.Display) *opendisplay.Device {
	t.Helper()
	d, err := opendisplay.Open(fd.Connect(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func box(r image.Rectangle) (*image.Paletted, opendisplay.Frame) {
	p := image.NewPaletted(image.Rect(0, 0, 800, 480), color.Palette{color.White, color.Black})
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			p.SetColorIndex(x, y, 1)
		}
	}
	data, _ := imaging.EncodeImage(p, imaging.SchemeMono)
	return p, opendisplay.Frame{Data: data, Compressed: imaging.Compress(data)}
}

func update(t *testing.T, d *opendisplay.Device, s *imaging.PartialState, r image.Rectangle) (opendisplay.UpdateResult, error) {
	t.Helper()
	p, f := box(r)
	return d.Update(p, f, s, opts)
}

func TestFullThenPartialThenUnchanged(t *testing.T) {
	fd, d := panel(t)
	var s imaging.PartialState
	for i, want := range []opendisplay.UpdateResult{opendisplay.UpdatedFull, opendisplay.UpdatedPartial, opendisplay.Unchanged} {
		r := image.Rect(10, 10, 50, 50)
		if i > 0 {
			r.Max.X = 60
		}
		if res, err := update(t, d, &s, r); err != nil || res != want {
			t.Fatalf("update %d: %v, %v; want %v", i, res, err, want)
		}
	}
	u := fd.Uploads()
	if len(u) != 2 || u[0].Partial || !u[1].Partial || !u[0].Pipe || !u[0].Shown || !u[1].Shown {
		t.Fatalf("uploads %+v, want one full and one partial pipe upload", u)
	}
	if u[1].Rect != image.Rect(48, 10, 64, 50) || u[1].WireBytes >= u[0].WireBytes || u[1].Frames < 3 {
		t.Fatalf("partial upload %+v", u[1])
	}
}

func TestFaults(t *testing.T) {
	for _, c := range []struct {
		f     opendisplaytest.Fault
		err   error
		shown bool
	}{
		{opendisplaytest.LinkDrop, opendisplay.ErrDisconnected, false},
		{opendisplaytest.LostEndACK, opendisplay.ErrDisconnected, true},
		{opendisplaytest.RefreshError, opendisplay.ErrRefreshTimeout, true},
		{opendisplaytest.PanelBusy, opendisplay.ErrPanelBusy, false},
	} {
		fd, d := panel(t)
		fd.Fail(1, c.f)
		var s imaging.PartialState
		if _, err := update(t, d, &s, image.Rect(0, 0, 40, 40)); !errors.Is(err, c.err) {
			t.Fatalf("fault %d gave %v, want %v", c.f, err, c.err)
		}
		if u := fd.Uploads(); len(u) != 1 || u[0].Shown != c.shown || u[0].Fault != c.f {
			t.Fatalf("fault %d: uploads %+v", c.f, u)
		}
	}
}

func TestReconnectAfterLostEndACKSendsFull(t *testing.T) {
	fd, d := panel(t)
	fd.Fail(2, opendisplaytest.LostEndACK)
	var s imaging.PartialState
	update(t, d, &s, image.Rect(0, 0, 40, 40))
	if _, err := update(t, d, &s, image.Rect(0, 0, 80, 40)); err == nil {
		t.Fatal("lost END ack gave no error")
	}
	if res, err := update(t, open(t, fd), &s, image.Rect(0, 0, 80, 60)); err != nil || res != opendisplay.UpdatedFull {
		t.Fatalf("update after reconnect: %v, %v; want full", res, err)
	}
}

func TestDirectWrite(t *testing.T) {
	fd, d := panel(t)
	_, f := box(image.Rect(0, 0, 40, 40))
	if err := d.Send(f, opendisplay.UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if u := fd.Uploads(); len(u) != 1 || u[0].Pipe || !u[0].Shown || u[0].Frames != 2 || !u[0].Compressed || u[0].Refresh != 0 {
		t.Fatalf("uploads %+v, want one shown direct write", u)
	}
}

func exchange(t *testing.T, l opendisplay.Transport, frame []byte) [][]byte {
	t.Helper()
	if err := l.Write(frame, true); err != nil {
		t.Fatal(err)
	}
	var got [][]byte
	for {
		select {
		case n := <-l.Notifications():
			got = append(got, n)
		default:
			return got
		}
	}
}

func TestPipeStartSetsSelectiveRepeat(t *testing.T) {
	fd, _ := panel(t)
	start, err := protocol.PipeStart(false, 32, 8, 244, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := exchange(t, fd.Connect(), start)
	if len(got) != 1 || len(got[0]) != 8 || got[0][7]&0x01 == 0 {
		t.Fatalf("START reply % x, want 8 bytes with flags bit 0 set", got)
	}
}

func fullUpload(t *testing.T, l opendisplay.Transport, etag uint32) [][]byte {
	t.Helper()
	start, _ := protocol.PipeStart(true, 32, 8, 244, 48000, nil)
	got := exchange(t, l, start)
	got = append(got, exchange(t, l, protocol.PipeData(0, []byte{1}))...)
	return append(got, exchange(t, l, protocol.PipeEnd(protocol.RefreshFull, &etag))...)
}

func partialStart(t *testing.T, l opendisplay.Transport, etag uint32) []byte {
	t.Helper()
	start, err := protocol.PipeStart(false, 32, 8, 244, 16, &protocol.PipePartial{OldEtag: etag, W: 8, H: 1})
	if err != nil {
		t.Fatal(err)
	}
	return exchange(t, l, start)[0]
}

func TestFailedRefreshClearsEtag(t *testing.T) {
	for _, c := range []struct {
		fault opendisplaytest.Fault
		want  []byte
	}{{opendisplaytest.NoFault, []byte{0x00, 0x80}}, {opendisplaytest.RefreshError, []byte{0xFF, 0x80, protocol.PipeStartNACKEtag}}} {
		fd, _ := panel(t)
		fd.Fail(1, c.fault)
		l := fd.Connect()
		fullUpload(t, l, 0x01020304)
		if got := partialStart(t, l, 0x01020304); !bytes.HasPrefix(got, c.want) {
			t.Errorf("fault %d: partial START reply % x, want prefix % x", c.fault, got, c.want)
		}
	}
}

func TestCommandACKsHaveFourBytes(t *testing.T) {
	fd, _ := panel(t)
	l := fd.Connect()
	for _, op := range []uint16{protocol.CmdConfigWrite, protocol.CmdConfigChunk, protocol.CmdConfigClear, protocol.CmdBuzzer} {
		want := []byte{0x00, byte(op), 0x00, 0x00}
		if got := exchange(t, l, protocol.Frame(op, []byte{1, 2, 3})); len(got) != 1 || !bytes.Equal(got[0], want) {
			t.Errorf("reply to 0x%04x is % x, want % x", op, got, want)
		}
	}
}

func TestUnknownOpcodeGetsNoReply(t *testing.T) {
	fd, _ := panel(t)
	if got := exchange(t, fd.Connect(), protocol.Frame(0x7777)); len(got) != 0 {
		t.Fatalf("reply % x to an unknown opcode, want none", got)
	}
}

func TestConfigReadFramesHaveAtMost100Bytes(t *testing.T) {
	fd, _ := panel(t)
	got := exchange(t, fd.Connect(), protocol.Frame(protocol.CmdConfigRead))
	if len(got) < 2 {
		t.Fatalf("%d frames, want the config in 2 or more", len(got))
	}
	for i, f := range got {
		if len(f) > 100 {
			t.Errorf("frame %d has %d bytes, want at most 100", i, len(f))
		}
	}
}

func TestDirectWriteEndsAtTheLastChunk(t *testing.T) {
	fd, d := panel(t)
	data, _ := box(image.Rect(0, 0, 40, 40))
	enc, _ := imaging.EncodeImage(data, imaging.SchemeMono)
	if err := d.Send(opendisplay.Frame{Data: enc, Refresh: protocol.RefreshFast}, opendisplay.UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if u := fd.Uploads(); len(u) != 1 || !u[0].Shown || u[0].Compressed || u[0].Refresh != -1 {
		t.Fatalf("uploads %+v, want one shown direct write that the display ended", u)
	}
}

func TestEndWithNoUploadGetsNoReplyOnDirectWrite(t *testing.T) {
	fd, _ := panel(t)
	l := fd.Connect()
	if got := exchange(t, l, protocol.DirectWriteEnd(protocol.RefreshFull, nil)); len(got) != 0 {
		t.Errorf("reply % x to a direct write END with no upload, want none", got)
	}
	if got := exchange(t, l, protocol.PipeEnd(protocol.RefreshFull, nil)); len(got) != 1 || !bytes.Equal(got[0], []byte{0xFF, 0x82}) {
		t.Errorf("reply % x to a pipe END with no upload, want FF 82", got)
	}
}
