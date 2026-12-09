package imaging

import (
	"image"
	"math/rand/v2"
	"testing"
)

func noiseRGBA(w, h int, seed uint64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rand.NewChaCha8([32]byte{byte(seed)}).Read(img.Pix)
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	return img
}

func BenchmarkFit(b *testing.B) {
	src := noiseRGBA(1600, 1200, 1)
	for _, c := range []struct {
		name string
		mode FitMode
	}{{"cover", FitCover}, {"contain", FitContain}, {"stretch", FitStretch}} {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				if _, err := Fit(src, 800, 480, c.mode); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
