//go:build oracle

package opendisplay

import (
	"bytes"
	"encoding/json"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/oracle"
)

type prepareCase struct {
	Op         string  `json:"op"`
	Mode       string  `json:"mode"`
	W          int     `json:"w"`
	H          int     `json:"h"`
	Pixels     []byte  `json:"pixels"`
	PW         int     `json:"pw"`
	PH         int     `json:"ph"`
	Scheme     int     `json:"scheme"`
	CapsRot    int     `json:"caps_rotation"`
	BWRYCodes  *[4]int `json:"bwry_codes"`
	PanelIC    *int    `json:"panel_ic"`
	Ideal      bool    `json:"ideal"`
	Dither     string  `json:"dither"`
	Exposure   float64 `json:"exposure"`
	Saturation float64 `json:"saturation"`
	Shadows    float64 `json:"shadows"`
	Highlights float64 `json:"highlights"`
	Tone       float64 `json:"tone"`
	Gamut      float64 `json:"gamut"`
	Fit        int     `json:"fit"`
	Rotate     int     `json:"rotate"`
}

func pick[T any](r *rand.Rand, v ...T) T { return v[r.IntN(len(v))] }

func randomPrepare(r *rand.Rand) prepareCase {
	c := prepareCase{Op: "prepare", Mode: pick(r, "RGB", "RGBA"), W: 1 + r.IntN(pick(r, 8, 200)), H: 1 + r.IntN(pick(r, 8, 200)),
		PW: 1 + r.IntN(pick(r, 8, 120)), PH: 1 + r.IntN(pick(r, 8, 120)), Scheme: r.IntN(9),
		CapsRot: pick(r, 0, 90, 180, 270), Ideal: r.IntN(4) == 0,
		Dither:   pick(r, "burkes", "none", "ordered", "floyd_steinberg", "atkinson", "stucki", "sierra", "sierra_lite", "jarvis_judice_ninke", "dizzy"),
		Exposure: pick(r, 1, 0.5+r.Float64()), Saturation: pick(r, 1, 2*r.Float64()),
		Shadows: pick(r, 0, r.Float64()), Highlights: pick(r, 0, r.Float64()),
		Tone: pick(r, 0, 1, r.Float64()), Gamut: pick(r, 0, 1, r.Float64()),
		Fit: r.IntN(4), Rotate: pick(r, 0, 90, 180, 270)}
	if r.IntN(4) == 0 {
		p := r.Perm(4)
		c.BWRYCodes = &[4]int{p[0], p[1], p[2], p[3]}
	}
	if r.IntN(2) == 0 {
		ic := pick(r, 0x3B, 0x08, r.IntN(0x100))
		c.PanelIC = &ic
	}
	bands := map[string]int{"RGB": 3, "RGBA": 4}[c.Mode]
	c.Pixels = make([]byte, c.W*c.H*bands)
	palette := make([]byte, 1+r.IntN(8)*bands)
	for i := range palette {
		palette[i] = pick(r, 0, 255, byte(r.IntN(256)))
	}
	for i := range c.Pixels {
		switch r.IntN(3) {
		case 0:
			c.Pixels[i] = byte(r.IntN(256))
		case 1:
			c.Pixels[i] = palette[i%len(palette)]
		default:
			c.Pixels[i] = byte((i/bands%c.W + i/bands/c.W) * 255 / (c.W + c.H))
		}
	}
	return c
}

func (c prepareCase) image() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, c.W, c.H))
	bands := len(c.Pixels) / (c.W * c.H)
	for i := range c.W * c.H {
		copy(img.Pix[i*4:i*4+3], c.Pixels[i*bands:])
		img.Pix[i*4+3] = 255
		if bands == 4 {
			img.Pix[i*4+3] = c.Pixels[i*4+3]
		}
	}
	return img
}

func (c prepareCase) run() ([]byte, []byte, error) {
	mode, err := dither.ParseMode(c.Dither)
	if err != nil {
		return nil, nil, err
	}
	o := dither.DefaultOptions()
	o.Mode, o.Exposure, o.Saturation, o.Shadows, o.Highlights, o.Tone, o.Gamut =
		mode, c.Exposure, c.Saturation, c.Shadows, c.Highlights, c.Tone, c.Gamut
	t := Target{Width: c.PW, Height: c.PH, ColorScheme: c.Scheme, Rotation: c.CapsRot, PanelIC: -1, BWRYCodes: c.BWRYCodes}
	if c.PanelIC != nil {
		t.PanelIC = *c.PanelIC
	}
	data, idx, err := Prepare(c.image(), t, PrepareOptions{Fit: imaging.FitMode(c.Fit), Rotate: c.Rotate, Dither: o, Ideal: c.Ideal})
	if err != nil {
		return nil, nil, err
	}
	return data, idx.Pix, nil
}

func TestDiffPrepare(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 300)
	errs := 0
	defer func() { t.Logf("%d of %d cases are errors on both sides", errs, n) }()
	for i := range n {
		c := randomPrepare(r)
		data, idx, err := c.run()
		var py struct {
			Data, Idx []byte
			Error     string
		}
		w.Call(t, c, &py)
		if err != nil {
			errs++
		}
		mismatch := (err != nil) != (py.Error != "") || !bytes.Equal(data, py.Data) || !bytes.Equal(idx, py.Idx)
		if mismatch {
			c.Pixels = nil
			js, _ := json.Marshal(c)
			t.Errorf("case %d %s: Go err %v, Python err %q, data equal %v, idx equal %v",
				i, js, err, py.Error, bytes.Equal(data, py.Data), bytes.Equal(idx, py.Idx))
		}
	}
}
