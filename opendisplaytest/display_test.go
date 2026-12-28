package opendisplaytest_test

import (
	"bytes"
	"encoding/binary"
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

func newPanel(t *testing.T) *opendisplaytest.Display {
	t.Helper()
	fd, err := opendisplaytest.New(&config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
		Displays: []config.DisplayConfig{{PixelWidth: 800, PixelHeight: 480}}})
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

func panel(t *testing.T) (*opendisplaytest.Display, *opendisplay.Device) {
	t.Helper()
	fd := newPanel(t)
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
	notFullThenPartial := len(u) != 2 || u[0].Partial || !u[1].Partial || !u[0].Pipe || !u[0].Shown || !u[1].Shown
	if notFullThenPartial {
		t.Fatalf("uploads %+v, want one full and one partial pipe upload", u)
	}
	notSmallPartial := u[1].Rect != image.Rect(48, 10, 64, 50) || u[1].WireBytes >= u[0].WireBytes || u[1].Frames < 3
	if notSmallPartial {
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
		u := fd.Uploads()
		notOneFaultedUpload := len(u) != 1 || u[0].Shown != c.shown || u[0].Fault != c.f
		if notOneFaultedUpload {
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
	u := fd.Uploads()
	notShownDirectWrite := len(u) != 1 || u[0].Pipe || !u[0].Shown || u[0].Frames != 2 || !u[0].Compressed || u[0].Refresh != 0
	if notShownDirectWrite {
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
	fd := newPanel(t)
	start, err := protocol.PipeStart(false, 32, 8, 244, 48000, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := exchange(t, fd.Connect(), start)
	notFlaggedStartReply := len(got) != 1 || len(got[0]) != 8 || got[0][7]&0x01 == 0
	if notFlaggedStartReply {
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

func partialStart(t *testing.T, l opendisplay.Transport, total uint32, g protocol.PipePartial) []byte {
	t.Helper()
	start, err := protocol.PipeStart(false, 32, 8, 244, total, &g)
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
		fd := newPanel(t)
		fd.Fail(1, c.fault)
		l := fd.Connect()
		fullUpload(t, l, 0x01020304)
		if got := partialStart(t, l, 2, protocol.PipePartial{OldEtag: 0x01020304, W: 8, H: 1}); !bytes.HasPrefix(got, c.want) {
			t.Errorf("fault %d: partial START reply % x, want prefix % x", c.fault, got, c.want)
		}
	}
}

func TestCommandRepliesHaveFourBytes(t *testing.T) {
	fd := newPanel(t)
	l := fd.Connect()
	for op, status := range map[uint16]byte{protocol.CmdConfigWrite: 0x00, protocol.CmdConfigChunk: 0xFF, protocol.CmdConfigClear: 0x00, protocol.CmdBuzzer: 0x00} {
		want := []byte{status, byte(op), 0x00, 0x00}
		if got := exchange(t, l, protocol.Frame(op, []byte{1, 2, 3})); len(got) != 1 || !bytes.Equal(got[0], want) {
			t.Errorf("reply to 0x%04x is % x, want % x", op, got, want)
		}
	}
}

func TestUnknownOpcodeGetsNoReply(t *testing.T) {
	fd := newPanel(t)
	if got := exchange(t, fd.Connect(), protocol.Frame(0x7777)); len(got) != 0 {
		t.Fatalf("reply % x to an unknown opcode, want none", got)
	}
}

func TestConfigReadFramesHaveAtMost100Bytes(t *testing.T) {
	fd := newPanel(t)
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
	u := fd.Uploads()
	notSelfEndedWrite := len(u) != 1 || !u[0].Shown || u[0].Compressed || u[0].Refresh != -1
	if notSelfEndedWrite {
		t.Fatalf("uploads %+v, want one shown direct write that the display ended", u)
	}
}

func TestEndWithNoUploadGetsNoReplyOnDirectWrite(t *testing.T) {
	fd := newPanel(t)
	l := fd.Connect()
	if got := exchange(t, l, protocol.DirectWriteEnd(protocol.RefreshFull, nil)); len(got) != 0 {
		t.Errorf("reply % x to a direct write END with no upload, want none", got)
	}
	if got := exchange(t, l, protocol.PipeEnd(protocol.RefreshFull, nil)); len(got) != 1 || !bytes.Equal(got[0], []byte{0xFF, 0x82}) {
		t.Errorf("reply % x to a pipe END with no upload, want FF 82", got)
	}
}

func TestStartIsCheckedLikeTheFirmware(t *testing.T) {
	good := protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10}
	for name, c := range map[string]struct {
		g     protocol.PipePartial
		total uint32
		want  byte
	}{
		"x not by 8":      {protocol.PipePartial{OldEtag: good.OldEtag, X: 9, Y: 4, W: 16, H: 10}, 40, protocol.PipeStartNACKRect},
		"width not by 8":  {protocol.PipePartial{OldEtag: good.OldEtag, X: 8, Y: 4, W: 12, H: 10}, 40, protocol.PipeStartNACKRect},
		"past the right":  {protocol.PipePartial{OldEtag: good.OldEtag, X: 792, Y: 4, W: 16, H: 10}, 40, protocol.PipeStartNACKRect},
		"past the bottom": {protocol.PipePartial{OldEtag: good.OldEtag, X: 8, Y: 475, W: 16, H: 10}, 40, protocol.PipeStartNACKRect},
		"wrong size":      {good, 41, 0x03},
	} {
		fd := newPanel(t)
		l := fd.Connect()
		fullUpload(t, l, good.OldEtag)
		if got := partialStart(t, l, c.total, c.g); !bytes.HasPrefix(got, []byte{0xFF, 0x80, c.want}) {
			t.Errorf("%s: reply % x, want NACK %02x", name, got, c.want)
		}
		if got := partialStart(t, l, 40, good); !bytes.HasPrefix(got, []byte{0xFF, 0x80, protocol.PipeStartNACKEtag}) {
			t.Errorf("%s: a good START after the NACK got % x, want the etag NACK", name, got)
		}
	}
	start, _ := protocol.PipeStart(true, 32, 8, 244, 47999, nil)
	if got := exchange(t, newPanel(t).Connect(), start); len(got) != 1 || !bytes.HasPrefix(got[0], []byte{0xFF, 0x80, 0x03}) {
		t.Errorf("a full START with a wrong size got % x, want the size NACK", got)
	}
}

func TestDataOutOfTheWindowIsRefused(t *testing.T) {
	fd := newPanel(t)
	l := fd.Connect()
	start, _ := protocol.PipeStart(true, 32, 8, 244, 48000, nil)
	exchange(t, l, start)
	exchange(t, l, protocol.PipeData(0, []byte{1}))
	got := exchange(t, l, protocol.PipeData(100, []byte{1}))
	if want := []byte{0xFF, 0x81, 0x04, 0x00, 0xFF, 0xFF, 0xFF, 0xFF}; len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("chunk 100 after chunk 0 got % x, want the NACK % x: code 04, last chunk 0", got, want)
	}
	if got := exchange(t, l, protocol.PipeData(1, []byte{1})); len(got) != 0 {
		t.Errorf("a frame after the NACK got % x, want silence", got)
	}
}

func TestDirectStartWithAWrongSizeIsRefused(t *testing.T) {
	fd := newPanel(t)
	l := fd.Connect()
	for total, want := range map[uint32][]byte{47999: {0xFF, 0x70}, 48000: {0x00, 0x70}} {
		got := exchange(t, l, protocol.Frame(protocol.CmdDirectWriteStart, binary.LittleEndian.AppendUint32(nil, total), []byte{1, 2}))
		if len(got) != 1 || !bytes.Equal(got[0], want) {
			t.Errorf("START with size %d got % x, want % x", total, got, want)
		}
	}
}

func TestBadPartialStartHeaderKeepsEtag(t *testing.T) {
	g := protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10}
	for name, c := range map[string]struct {
		at        int
		val, code byte
	}{
		"bad version":  {2, protocol.PipeVersion + 1, 0x01},
		"unknown flag": {3, protocol.PipeFlagPartial | 0x04, 0x02},
	} {
		l := newPanel(t).Connect()
		fullUpload(t, l, g.OldEtag)
		start, err := protocol.PipeStart(false, 32, 8, 244, 40, &g)
		if err != nil {
			t.Fatal(err)
		}
		start[c.at] = c.val
		if got := exchange(t, l, start); len(got) != 1 || !bytes.HasPrefix(got[0], []byte{0xFF, 0x80, c.code}) {
			t.Fatalf("%s: reply % x, want NACK %02x", name, got, c.code)
		}
		if got := partialStart(t, l, 40, g); !bytes.HasPrefix(got, []byte{0x00, 0x80}) {
			t.Errorf("%s: a good START after the NACK got % x, want the START ACK", name, got)
		}
	}
}

func TestRawPartialUploadWaitsForEnd(t *testing.T) {
	l := newPanel(t).Connect()
	g := protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10}
	fullUpload(t, l, g.OldEtag)
	partialStart(t, l, 40, g)
	if got := exchange(t, l, protocol.PipeData(0, make([]byte, 40))); len(got) != 0 {
		t.Fatalf("the last chunk of a raw partial upload got % x, want no reply before END", got)
	}
	got := exchange(t, l, protocol.PipeEnd(protocol.RefreshFast, nil))
	n := len(got)
	noEndReplies := n < 2 || !bytes.Equal(got[n-2], []byte{0x00, 0x82}) || !bytes.Equal(got[n-1], []byte{0x00, 0x73})
	if noEndReplies {
		t.Fatalf("END got % x, want the END ack and the refresh reply", got)
	}
}

func TestDuplicateDataGetsTheLastACK(t *testing.T) {
	l := newPanel(t).Connect()
	start, _ := protocol.PipeStart(true, 32, 8, 244, 48000, nil)
	exchange(t, l, start)
	exchange(t, l, protocol.PipeData(0, []byte{1}))
	got := exchange(t, l, protocol.PipeData(0, []byte{1}))
	if want := []byte{0x00, 0x81, 0x00, 0xFF, 0xFF, 0xFF, 0xFF}; len(got) != 1 || !bytes.Equal(got[0], want) {
		t.Fatalf("chunk 0 again got % x, want the ACK % x of chunk 0", got, want)
	}
}

func TestConfigWriteIsReadBack(t *testing.T) {
	fd, d := panel(t)
	for _, n := range []int{protocol.ConfigChunkSize, protocol.ConfigChunkSize + 1, 500} {
		data := bytes.Repeat([]byte{byte(n)}, n)
		if err := d.WriteConfig(data); err != nil {
			t.Fatal(err)
		}
		if got, err := d.ReadConfig(); err != nil || !bytes.Equal(got, data) {
			t.Errorf("config of %d bytes read back as %d bytes, %v", n, len(got), err)
		}
	}
	exchange(t, fd.Connect(), protocol.Frame(protocol.CmdConfigChunk, []byte{9, 9, 9}))
	if got, err := d.ReadConfig(); err != nil || len(got) != 500 {
		t.Errorf("a config chunk with no open write changed the config to %d bytes, %v", len(got), err)
	}
}
