package fwsim

import (
	"bytes"
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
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
	if len(ConfigRead(nil)) != 0 {
		t.Fatal("an empty config gets a reply; the firmware sends none")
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
