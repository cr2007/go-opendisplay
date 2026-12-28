package opendisplay

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/cr2007/go-opendisplay/protocol"
)

// wire writes frame to fw and gives all the replies that it queued.
func wire(fw *fakeFW, frame []byte) [][]byte {
	fw.t.Helper()
	if err := fw.Write(frame, true); err != nil {
		fw.t.Fatal(err)
	}
	var got [][]byte
	for {
		select {
		case n := <-fw.notes:
			got = append(got, n)
		default:
			return got
		}
	}
}

func TestFakeConfigRepliesHaveFourBytes(t *testing.T) {
	fw := newFakeFW(t)
	for op, status := range map[uint16]byte{protocol.CmdConfigWrite: 0x00, protocol.CmdConfigChunk: 0xFF} {
		want := []byte{status, byte(op), 0x00, 0x00}
		if got := wire(fw, protocol.Frame(op, []byte{1, 2, 3})); len(got) != 1 || !bytes.Equal(got[0], want) {
			t.Errorf("reply to 0x%04x is % x, want % x", op, got, want)
		}
	}
}

func TestFakeDataNACKCodeIsOneFirmwareCode(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe, fw.nackData = true, true
	start, _ := protocol.PipeStart(false, 32, 8, 244, 48000, nil)
	wire(fw, start)
	got := wire(fw, protocol.PipeData(0, []byte{1}))
	notPipeNACK := len(got) != 1 || len(got[0]) != 8 || got[0][0] != 0xFF || got[0][1] != 0x81 || got[0][2] < 0x02 || got[0][2] > 0x04
	if notPipeNACK {
		t.Fatalf("reply % x, want an 8-byte FF 81 NACK with code 02, 03 or 04", got)
	}
}

func TestFakeConfigReadFramesHaveAtMost100Bytes(t *testing.T) {
	fw := newFakeFW(t)
	fw.cfg = bytes.Repeat([]byte{7}, 300)
	got := wire(fw, protocol.Frame(protocol.CmdConfigRead))
	if len(got) != 4 {
		t.Fatalf("%d frames, want 4", len(got))
	}
	for i, f := range got {
		if len(f) > 100 {
			t.Errorf("frame %d has %d bytes, want at most 100", i, len(f))
		}
	}
}

func TestFakeStartIsCheckedLikeTheFirmware(t *testing.T) {
	good := protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10}
	for name, c := range map[string]struct {
		g     protocol.PipePartial
		total uint32
		want  byte
	}{
		"x not by 8":      {protocol.PipePartial{OldEtag: good.OldEtag, X: 9, Y: 4, W: 16, H: 10}, 40, protocol.PipeStartNACKRect},
		"past the right":  {protocol.PipePartial{OldEtag: good.OldEtag, X: 792, Y: 4, W: 16, H: 10}, 40, protocol.PipeStartNACKRect},
		"past the bottom": {protocol.PipePartial{OldEtag: good.OldEtag, X: 8, Y: 475, W: 16, H: 10}, 40, protocol.PipeStartNACKRect},
		"wrong size":      {good, 41, 0x03},
	} {
		fw := newFakeFW(t)
		fw.pipe, fw.etag = true, []byte{1, 2, 3, 4}
		start, _ := protocol.PipeStart(false, 32, 8, 244, c.total, &c.g)
		if got := wire(fw, start); len(got) != 1 || !bytes.HasPrefix(got[0], []byte{0xFF, 0x80, c.want}) {
			t.Errorf("%s: reply % x, want NACK %02x", name, got, c.want)
		}
		if fw.etag != nil {
			t.Errorf("%s: the display keeps the etag after the NACK", name)
		}
	}
	fw := newFakeFW(t)
	fw.pipe = true
	start, _ := protocol.PipeStart(false, 32, 8, 244, 47999, nil)
	if got := wire(fw, start); len(got) != 1 || !bytes.HasPrefix(got[0], []byte{0xFF, 0x80, 0x03}) {
		t.Errorf("a full START with a wrong size got % x, want the size NACK", got)
	}
}

func TestFakeDataOutOfTheWindowIsRefused(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	start, _ := protocol.PipeStart(true, 32, 8, 244, 48000, nil)
	wire(fw, start)
	wire(fw, protocol.PipeData(0, []byte{1}))
	got := wire(fw, protocol.PipeData(100, []byte{1}))
	if len(got) != 1 || !bytes.HasPrefix(got[0], []byte{0xFF, 0x81, 0x04}) {
		t.Fatalf("chunk 100 after chunk 0 got % x, want an 8-byte NACK with code 04", got)
	}
	if got := wire(fw, protocol.PipeData(1, []byte{1})); len(got) != 0 {
		t.Errorf("a frame after the NACK got % x, want silence", got)
	}
}

func TestFakeDirectStartWithAWrongSizeIsRefused(t *testing.T) {
	for total, want := range map[uint32][]byte{47999: {0xFF, 0x70}, 48000: {0x00, 0x70}} {
		fw := newFakeFW(t)
		got := wire(fw, protocol.Frame(protocol.CmdDirectWriteStart, binary.LittleEndian.AppendUint32(nil, total), []byte{1, 2}))
		if len(got) != 1 || !bytes.Equal(got[0], want) {
			t.Errorf("START with size %d got % x, want % x", total, got, want)
		}
	}
}

func TestFakePipeStartACKFlags(t *testing.T) {
	full, _ := protocol.PipeStart(false, 32, 8, 244, 48000, nil)
	part, _ := protocol.PipeStart(false, 32, 8, 244, 40, &protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10})
	for name, c := range map[string]struct {
		start []byte
		want  byte
	}{"full": {full, 0x01}, "partial": {part, 0x03}} {
		fw := newFakeFW(t)
		fw.pipe, fw.etag = true, []byte{1, 2, 3, 4}
		got := wire(fw, c.start)
		wrongACK := len(got) != 1 || len(got[0]) != 8 || got[0][7] != c.want
		if wrongACK {
			t.Errorf("%s START: reply % x, want an 8-byte ACK with flags %02x", name, got, c.want)
		}
	}
}

func TestFakeBrokenPartialStartKeepsEtag(t *testing.T) {
	start, _ := protocol.PipeStart(false, 32, 8, 244, 40, &protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10})
	flag := bytes.Clone(start)
	flag[3] |= 0x04
	for name, c := range map[string]struct {
		start []byte
		want  byte
	}{"short": {start[:len(start)-1], 0x01}, "unknown flag": {flag, 0x02}} {
		fw := newFakeFW(t)
		fw.pipe, fw.etag = true, []byte{1, 2, 3, 4}
		if got := wire(fw, c.start); len(got) != 1 || !bytes.HasPrefix(got[0], []byte{0xFF, 0x80, c.want}) {
			t.Errorf("%s: reply % x, want NACK %02x", name, got, c.want)
		}
		if !bytes.Equal(fw.etag, []byte{1, 2, 3, 4}) {
			t.Errorf("%s: the display dropped its etag after a header NACK", name)
		}
	}
}
