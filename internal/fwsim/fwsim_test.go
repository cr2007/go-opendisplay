package fwsim

import (
	"bytes"
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/sec2wire"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

func TestPipeStartACK(t *testing.T) {
	for _, c := range []struct {
		selective, partial bool
		want               byte
	}{{false, false, 0}, {true, false, 1}, {true, true, 3}, {false, true, 2}} {
		got := PipeStartACK(32, 8, 244, c.selective, c.partial)
		if want := []byte{0x00, 0x80, 1, 32, 8, 244, 0, c.want}; !bytes.Equal(got, want) {
			t.Errorf("PipeStartACK(%v, %v) = % x, want % x", c.selective, c.partial, got, want)
		}
	}
}

func TestEndEtag(t *testing.T) {
	old, end, none := []byte{9, 9, 9, 9}, []byte{0, 1, 2, 3, 4}, []byte{0}
	for _, c := range []struct {
		end  []byte
		ok   bool
		want []byte
	}{
		{end, true, end[1:]}, {end, false, nil}, {none, true, nil}, {none, false, old},
		{[]byte{0, 0, 0, 0, 0}, true, nil}, {nil, false, old},
	} {
		if got := EndEtag(old, c.end, c.ok); !bytes.Equal(got, c.want) {
			t.Errorf("EndEtag(end % x, ok %v) = % x, want % x", c.end, c.ok, got, c.want)
		}
	}
}

func TestFirmwareVersion(t *testing.T) {
	v, err := payload.ParseFirmwareVersion(FirmwareVersion(2, 27, 1))
	sameVersion := err == nil && v.Major == 2 && v.Minor == 27 && v.Patch == 1 && len(v.SHA) == 40
	if !sameVersion {
		t.Fatalf("ParseFirmwareVersion = %+v, %v; want 2.27.1 and a 40-character hash", v, err)
	}
}

func TestReplyShapes(t *testing.T) {
	for name, c := range map[string]struct{ got, want []byte }{
		"ACK":     {ACK(0x77), []byte{0x00, 0x77, 0x00, 0x00}},
		"DataACK": {DataACK(5, 0x01020304), []byte{0x00, 0x81, 5, 4, 3, 2, 1}},
		"NACK":    {DataNACK(DataNACKWindow, 5, 0x01020304), []byte{0xFF, 0x81, 4, 5, 4, 3, 2, 1}},
	} {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s = % x, want % x", name, c.got, c.want)
		}
	}
}

func TestConfigRead(t *testing.T) {
	cfg := bytes.Repeat([]byte{7}, 300)
	frames := ConfigRead(cfg)
	var lens []int
	for _, f := range frames {
		lens = append(lens, len(f))
	}
	if !slices.Equal(lens, []int{100, 100, 100, 18}) {
		t.Fatalf("frame lengths %v, want [100 100 100 18]", lens)
	}
	var r protocol.ConfigReader
	for i, f := range frames {
		done, err := r.Add(f)
		if err != nil || done != (i == len(frames)-1) {
			t.Fatalf("frame %d: done %v, err %v", i, done, err)
		}
	}
	if !bytes.Equal(r.Bytes(), cfg) {
		t.Fatal("the reader does not give the config back")
	}
	if got := ConfigRead(nil); len(got) != 1 || !bytes.Equal(got[0], []byte{0xFF, 0x40, 0x00, 0x00}) {
		t.Fatalf("a read with no config gives % x, want the refusal ff 40 00 00", got)
	}
}

func TestPanelBytesMatchTheEncoder(t *testing.T) {
	for s := imaging.SchemeMono; s <= imaging.SchemeSevenColor; s++ {
		p := Panel{W: 122, H: 9, Scheme: s}
		want, err := imaging.EncodeFrame(image.NewPaletted(image.Rect(0, 0, p.W, p.H), color.Palette{color.White, color.Black}), s, nil, [4]uint8{0, 1, 2, 3})
		if err != nil {
			t.Fatalf("scheme %d: %v", s, err)
		}
		if got := p.Bytes(); got != len(want) {
			t.Errorf("scheme %d: Bytes = %d, the encoder gives %d", s, got, len(want))
		}
	}
	if got := (Panel{W: 8, H: 8, Scheme: imaging.SchemeBWRY16}).Bytes(); got != 0 {
		t.Errorf("an unknown scheme gives %d bytes, want 0", got)
	}
}

func start(flags byte, total uint32, partial *protocol.PipePartial) []byte {
	b, err := protocol.PipeStart(flags&protocol.PipeFlagCompressed != 0, 32, 8, 244, total, partial)
	if err != nil {
		panic(err)
	}
	return b[2:]
}

func TestPipeStartNACK(t *testing.T) {
	pn, etag := Panel{W: 800, H: 480}, []byte{1, 2, 3, 4}
	good := &protocol.PipePartial{OldEtag: 0x01020304, X: 8, Y: 4, W: 16, H: 10}
	with := func(f func(*protocol.PipePartial)) *protocol.PipePartial {
		c := *good
		f(&c)
		return &c
	}
	for name, c := range map[string]struct {
		pn   Panel
		p    []byte
		etag []byte
		want byte
	}{
		"full":                             {pn, start(0, 48000, nil), nil, 0},
		"full, wrong size":                 {pn, start(0, 47999, nil), nil, protocol.PipeStartNACKSize},
		"full, unknown panel":              {Panel{}, start(0, 5, nil), nil, 0},
		"partial":                          {pn, start(0, 40, good), etag, 0},
		"partial, bad etag":                {pn, start(0, 40, good), []byte{9, 9, 9, 9}, protocol.PipeStartNACKEtag},
		"partial, no etag":                 {pn, start(0, 40, good), nil, protocol.PipeStartNACKEtag},
		"partial, x not by 8":              {pn, start(0, 40, with(func(g *protocol.PipePartial) { g.X = 9 })), etag, protocol.PipeStartNACKRect},
		"partial, w not by 8":              {pn, start(0, 40, with(func(g *protocol.PipePartial) { g.W = 12 })), etag, protocol.PipeStartNACKRect},
		"partial, empty":                   {pn, start(0, 0, with(func(g *protocol.PipePartial) { g.H = 0 })), etag, protocol.PipeStartNACKRect},
		"partial, past right":              {pn, start(0, 40, with(func(g *protocol.PipePartial) { g.X = 792 })), etag, protocol.PipeStartNACKRect},
		"partial, past bottom":             {pn, start(0, 40, with(func(g *protocol.PipePartial) { g.Y = 475 })), etag, protocol.PipeStartNACKRect},
		"partial, wrong size":              {pn, start(0, 41, good), etag, protocol.PipeStartNACKSize},
		"partial, colour":                  {Panel{W: 800, H: 480, Scheme: imaging.SchemeBWR}, start(0, 40, good), etag, protocol.PipeStartNACKPartial},
		"partial, unknown panel, not by 8": {Panel{}, start(0, 40, with(func(g *protocol.PipePartial) { g.X = 9 })), etag, protocol.PipeStartNACKRect},
	} {
		if got := c.pn.PipeStartNACK(c.p, c.etag); got != c.want {
			t.Errorf("%s: NACK %02x, want %02x", name, got, c.want)
		}
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		seq      byte
		expected int
		w        int
		want     Verdict
		idx      int
	}{
		{5, 5, 8, InOrder, 5}, {12, 5, 8, Ahead, 12}, {13, 5, 8, Violation, 0}, {4, 5, 8, Duplicate, 0},
		{255, 261, 8, Duplicate, 0}, {4, 258, 8, Ahead, 260}, {20, 5, 8, Violation, 0}, {200, 5, 8, Violation, 0},
		{2, 258, 8, InOrder, 258},
	} {
		v, idx := Classify(c.seq, c.expected, c.w)
		wrongAnswer := v != c.want || c.want == Ahead && idx != c.idx
		if wrongAnswer {
			t.Errorf("Classify(%d, %d, %d) = %d, %d; want %d", c.seq, c.expected, c.w, v, idx, c.want)
		}
	}
}

func TestStartNACKClearsEtag(t *testing.T) {
	for code, want := range map[byte]bool{0x01: false, 0x02: false, 0x03: true, 0x05: true, 0x06: true, 0x07: true} {
		if got := StartNACKClearsEtag(code); got != want {
			t.Errorf("START NACK 0x%02x clears the etag: %v, want %v (firmware 2.27.1 display_service.cpp:2837-2903)", code, got, want)
		}
	}
}

func TestAbortWithNoHello(t *testing.T) {
	notes := make(chan []byte, 1)
	abort := []byte{0x00, sec2wire.CmdClaim, 0x04, sec2wire.FragLast}
	if _, err := (&SEC2{State: sec2wire.StateClaimed}).Write(notes, abort); err != nil {
		t.Fatal(err)
	}
	if got := <-notes; !bytes.Equal(got, abort) {
		t.Errorf("reply % x, want % x", got, abort)
	}
}
