package opendisplay_test

import (
	"image"
	"sync"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/internal/benchcase"
)

var benchPhoto = sync.OnceValues(func() (image.Image, error) { return benchcase.Load(benchcase.Photo) })

// BenchmarkPrepare times the full Prepare pipeline on the shared cases.
// The Python benchmark runs the same case names.
func BenchmarkPrepare(b *testing.B) {
	src, err := benchPhoto()
	if err != nil {
		b.Fatal(err)
	}
	for _, c := range benchcase.Cases {
		b.Run(c.Name, func(b *testing.B) {
			t, o := c.Target(), c.Options()
			for b.Loop() {
				if _, _, err := opendisplay.Prepare(src, t, o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
