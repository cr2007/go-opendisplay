package opendisplay

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
)

func TestOldPlaneIsWhiteWhereThePanelIgnoresIt(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	p1 := monoFrame(image.Rectangle{})
	for i := range p1.Pix {
		p1.Pix[i] = uint8(r.IntN(2))
	}
	p2 := image.NewPaletted(p1.Rect, p1.Palette)
	copy(p2.Pix, p1.Pix)
	for y := 100; y < 140; y++ {
		for x := 5; x < 700; x++ {
			p2.SetColorIndex(x, y, uint8(r.IntN(2)))
		}
	}
	for _, c := range []struct {
		panel    uint16
		whiteOld bool
	}{{0x3B, true}, {0, false}, {0x14, false}, {0x27, false}} {
		for _, support := range []imaging.PartialUpdateSupport{imaging.PartialFullFrame, imaging.PartialRegions} {
			fw, d := pipeFake(t)
			var s imaging.PartialState
			o := UploadOptionsFor(config.DisplayConfig{PanelICType: c.panel})
			o.Pipe, o.Partial, o.Scheme = true, support, imaging.SchemeMono
			if _, err := d.Update(p1, frameOf(t, p1), &s, o); err != nil {
				t.Fatal(err)
			}
			if res, err := d.Update(p2, frameOf(t, p2), &s, o); err != nil || res != UpdatedPartial {
				t.Fatalf("panel 0x%02x: %v, %v", c.panel, res, err)
			}
			old, _ := imaging.EncodeSegmentWire(p1, fw.partialRect, o.Scheme)
			want, _ := imaging.EncodeSegmentWire(p2, fw.partialRect, o.Scheme)
			if c.whiteOld {
				old = bytes.Repeat([]byte{0xFF}, len(old))
			}
			if !bytes.Equal(fw.image, append(old, want...)) {
				t.Errorf("panel 0x%02x, %v: wrong planes", c.panel, support)
			}
		}
	}
}
