package opendisplay

import (
	"bytes"
	"image"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

type mtuLink struct {
	*fakeFW
	payload int
	frames  [][]byte
}

func (l *mtuLink) NotifyPayload() int { return l.payload }
func (l *mtuLink) MaxFrame() int      { return min(l.payload, protocol.DefaultMaxFrame) }

func (l *mtuLink) Write(frame []byte, withResponse bool) error {
	l.frames = append(l.frames, bytes.Clone(frame))
	return l.fakeFW.Write(frame, withResponse)
}

// longest gives the length of the longest frame that l got.
func (l *mtuLink) longest() (n int) {
	for _, f := range l.frames {
		n = max(n, len(f))
	}
	return n
}

// mtuOpen opens a fake display with key on a link of payload bytes, with the pipe on or off.
func mtuOpen(t *testing.T, payload int, key []byte, pipe bool) (*mtuLink, *Device) {
	t.Helper()
	fw := newFakeFW(t)
	fw.key, fw.pipe = key, pipe
	l := &mtuLink{fakeFW: fw, payload: payload}
	d, err := Open(l, key)
	if err != nil {
		t.Fatal(err)
	}
	return l, d
}

func TestSmallMTUConfigWrite(t *testing.T) {
	for _, c := range []struct {
		payload, size int
		fits          bool
	}{{20, 18, true}, {20, 19, false}, {20, 500, false}, {203, 500, false}, {204, 500, true}} {
		l, d := mtuOpen(t, c.payload, nil, false)
		err := d.WriteConfig(make([]byte, c.size))
		wrongResult := (err == nil) != c.fits || !c.fits && len(l.frames) > 0
		if wrongResult || l.longest() > c.payload {
			t.Errorf("payload %d, %d bytes: %d frames, longest %d, error %v", c.payload, c.size, len(l.frames), l.longest(), err)
		}
	}
}

func TestSmallMTUConfigRead(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, c := range []struct {
		payload int
		key     []byte
		fits    bool
	}{{20, nil, false}, {99, nil, false}, {100, nil, true}, {129, key, false}, {130, key, true}} {
		l, d := mtuOpen(t, c.payload, c.key, false)
		l.cfg = make([]byte, 300)
		sent := len(l.frames)
		_, err := d.ReadConfig()
		wrongResult := (err == nil) != c.fits || !c.fits && len(l.frames) > sent
		if wrongResult {
			t.Errorf("payload %d, session %v: %v", c.payload, c.key != nil, err)
		}
	}
}

func TestSmallMTUUpdate(t *testing.T) {
	l, d := mtuOpen(t, 20, nil, true)
	var s imaging.PartialState
	for _, r := range []image.Rectangle{image.Rect(0, 0, 8, 8), image.Rect(0, 0, 16, 8)} {
		p := monoFrame(r)
		if _, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil {
			t.Fatalf("update %v: %v", r, err)
		}
	}
	if n := l.longest(); n > 20 {
		t.Errorf("frame of %d bytes", n)
	}
}

func TestSmallMTUSessionUploadRefused(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, payload := range []int{34, 35} {
		for _, pipe := range []bool{false, true} {
			l, d := mtuOpen(t, payload, key, pipe)
			etag := uint32(1)
			err := d.Send(Frame{Data: panel(), Etag: &etag}, UploadOptions{Pipe: pipe})
			if err == nil || l.directStarts+l.pipeStarts > 0 {
				t.Errorf("payload %d, pipe %v: %d START frames, error %v", payload, pipe, l.directStarts+l.pipeStarts, err)
			}
		}
	}
}

func TestBuzzerSteps(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, c := range []struct {
		payload, want int
		key           []byte
	}{{20, 7, nil}, {244, 119, nil}, {517, 119, nil}, {36, 0, key}, {182, 73, key}, {244, 104, key}} {
		_, d := mtuOpen(t, c.payload, c.key, false)
		if got := d.BuzzerSteps(); got != c.want {
			t.Errorf("payload %d, session %v: %d steps, want %d", c.payload, c.key != nil, got, c.want)
		}
	}
}

func TestLargeMTUFramesDoNotChange(t *testing.T) {
	run := func(payload int, pipe bool) [][]byte {
		l, d := mtuOpen(t, payload, nil, pipe)
		etag := uint32(1)
		if err := d.Send(Frame{Data: panel(), Etag: &etag}, UploadOptions{Pipe: pipe}); err != nil {
			t.Fatal(err)
		}
		if err := d.WriteConfig(make([]byte, 500)); err != nil {
			t.Fatal(err)
		}
		l.cfg = make([]byte, 300)
		if _, err := d.ReadConfig(); err != nil {
			t.Fatal(err)
		}
		return l.frames
	}
	for _, pipe := range []bool{false, true} {
		fw := newFakeFW(t)
		fw.pipe = pipe
		want := run(244, pipe)
		for _, payload := range []int{247, 517} {
			if got := run(payload, pipe); !slices.EqualFunc(got, want, bytes.Equal) {
				t.Errorf("payload %d, pipe %v: %d frames differ from the %d of 244", payload, pipe, len(got), len(want))
			}
		}
		longest := 0
		for _, f := range want {
			longest = max(longest, len(f))
		}
		if wantLongest := map[bool]int{false: 232, true: 244}[pipe]; longest != wantLongest {
			t.Errorf("pipe %v: longest frame %d, want %d", pipe, longest, wantLongest)
		}
	}
}

func TestUploadAtTheRoomEdges(t *testing.T) {
	data := panel()
	etag := uint32(1)
	_, d := mtuOpen(t, 2+endRoom, nil, false)
	if err := d.Send(Frame{Data: data, Etag: &etag}, UploadOptions{}); err != nil {
		t.Errorf("direct write on a link of %d bytes: %v", 2+endRoom, err)
	}
	l, d := mtuOpen(t, 2+pipeStartRoom, nil, true)
	if err := d.Send(Frame{Data: data, Etag: &etag}, UploadOptions{Pipe: true}); err != nil || l.pipeStarts != 1 {
		t.Errorf("pipe on a link of %d bytes: %d pipe STARTs, %v; want 1", 2+pipeStartRoom, l.pipeStarts, err)
	}
	_, d = mtuOpen(t, 2+partialStartRoom, nil, true)
	var s imaging.PartialState
	for i, want := range []UpdateResult{UpdatedFull, UpdatedPartial} {
		p := monoFrame(image.Rect(0, 0, 8+8*i, 8))
		if res, err := d.Update(p, frameOf(t, p), &s, monoOpts); err != nil || res != want {
			t.Errorf("update %d on a link of %d bytes: %v, %v; want %v", i, 2+partialStartRoom, res, err, want)
		}
	}
	l, d = mtuOpen(t, 40, nil, false)
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, f := range l.frames {
		if protocol.Code(f) == protocol.CmdDirectWriteStart && len(f) != 40 {
			t.Errorf("compressed START of %d bytes on a link of 40, want it to fill the frame", len(f))
		}
	}
}
