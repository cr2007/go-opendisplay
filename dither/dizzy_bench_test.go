package dither_test

import (
	"image"
	"math/rand/v2"
	"testing"

	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/palettes"
)

func gradientNoise(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewPCG(1, 2))
	for y := range h {
		for x := range w {
			i := img.PixOffset(x, y)
			v := uint8((x*255/w + y*255/h) / 2)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = v, v+uint8(r.IntN(8)), v, 255
		}
	}
	return img
}

func BenchmarkModes(b *testing.B) {
	pal, err := palettes.Load("ideal_mono.json")
	if err != nil {
		b.Fatal(err)
	}
	img := gradientNoise(800, 480)
	for _, m := range []struct {
		name string
		mode dither.Mode
	}{{"dizzy", dither.Dizzy}, {"burkes", dither.Burkes}, {"floyd", dither.FloydSteinberg}} {
		b.Run(m.name, func(b *testing.B) {
			o := dither.DefaultOptions()
			o.Mode = m.mode
			for b.Loop() {
				if _, err := dither.Dither(img, pal, o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
