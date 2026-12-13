package opendisplay

import (
	"bytes"
	"testing"

	"github.com/cr2007/go-opendisplay/protocol"
)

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

func TestFakeConfigACKsHaveFourBytes(t *testing.T) {
	fw := newFakeFW(t)
	for _, op := range []uint16{protocol.CmdConfigWrite, protocol.CmdConfigChunk} {
		want := []byte{0x00, byte(op), 0x00, 0x00}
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
	if len(got) != 1 || len(got[0]) != 8 || got[0][0] != 0xFF || got[0][1] != 0x81 || got[0][2] < 0x02 || got[0][2] > 0x04 {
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
