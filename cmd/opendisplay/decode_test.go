package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/icc"
)

func p3Profile(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../icc/testdata/displayp3.icc")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func pngFile(t *testing.T, img image.Image, profile []byte) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	f := b.Bytes()
	if profile != nil {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(profile)
		w.Close()
		data := append([]byte("p\x00\x00"), z.Bytes()...)
		c := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
		c = append(append(c, "iCCP"...), data...)
		c = binary.BigEndian.AppendUint32(c, crc32.ChecksumIEEE(c[4:]))
		const afterIHDR = 8 + 25
		f = append(append(append([]byte(nil), f[:afterIHDR]...), c...), f[afterIHDR:]...)
	}
	file := filepath.Join(t.TempDir(), "in.png")
	if err := os.WriteFile(file, f, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func decodeWarnings(t *testing.T, file string) (image.Image, string) {
	t.Helper()
	var e bytes.Buffer
	stderr = &e
	t.Cleanup(func() { stderr = os.Stderr })
	img, _, err := decodeImage(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	return img, e.String()
}

func onePixel(c color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, c)
	return img
}

func TestDecodeImageConvertsProfile(t *testing.T) {
	src := color.NRGBA{120, 200, 100, 255}
	img, warn := decodeWarnings(t, pngFile(t, onePixel(src), p3Profile(t)))
	want := image.NewRGBA(image.Rect(0, 0, 1, 1))
	copy(want.Pix, []uint8{120, 200, 100, 255})
	p, err := icc.Parse(p3Profile(t))
	if err != nil {
		t.Fatal(err)
	}
	p.ToSRGB(want)
	unchanged := want.Pix[0] == 120 && want.Pix[1] == 200 && want.Pix[2] == 100
	if unchanged {
		t.Fatal("test pixel does not change under the profile")
	}
	if got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA); got != (color.NRGBA{want.Pix[0], want.Pix[1], want.Pix[2], 255}) {
		t.Fatalf("got %v, want %v", got, want.Pix[:4])
	}
	if warn != "" {
		t.Fatalf("unexpected warning %q", warn)
	}
}

func TestDecodeImageProfileFromHead(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range src.Pix {
		src.Pix[i] = uint8(i*7 + i/3)
	}
	file := pngFile(t, src, p3Profile(t))
	full, _ := decodeWarnings(t, file)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	old := profileHeadBytes
	profileHeadBytes = bytes.Index(b, []byte("IDAT")) + 16
	t.Cleanup(func() { profileHeadBytes = old })
	if profileHeadBytes >= len(b) {
		t.Fatal("the head holds the whole file")
	}
	head, warn := decodeWarnings(t, file)
	if warn != "" {
		t.Fatalf("warning %q", warn)
	}
	if !bytes.Equal(full.(*image.RGBA).Pix, head.(*image.RGBA).Pix) {
		t.Fatal("the image from the head differs from the image from the whole file")
	}
}

func TestDecodeImageFlattensBeforeConverting(t *testing.T) {
	img, _ := decodeWarnings(t, pngFile(t, onePixel(color.NRGBA{0, 0, 0, 0}), p3Profile(t)))
	got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	notWhite := got.A != 255 || got.R < 254 || got.G < 254 || got.B < 254
	if notWhite {
		t.Fatalf("got %v, want opaque white", got)
	}
}

func TestDecodeImageLeavesPixelsAlone(t *testing.T) {
	srgbNamed := bytes.Replace(p3Profile(t), utf16("Display P3"), utf16("sRGB      "), 1)
	if bytes.Equal(srgbNamed, p3Profile(t)) {
		t.Fatal("test profile description not found")
	}
	gray := image.NewGray(image.Rect(0, 0, 1, 1))
	gray.Pix[0] = 100
	for name, c := range map[string]struct {
		img     image.Image
		profile []byte
		warning bool
	}{
		"no profile":     {onePixel(color.NRGBA{120, 200, 100, 255}), nil, false},
		"sRGB name":      {onePixel(color.NRGBA{120, 200, 100, 255}), srgbNamed, false},
		"gray image":     {gray, p3Profile(t), false},
		"broken profile": {onePixel(color.NRGBA{120, 200, 100, 255}), []byte("not a profile"), true},
		"short profile":  {onePixel(color.NRGBA{120, 200, 100, 255}), append([]byte(nil), p3Profile(t)[:100]...), true},
	} {
		img, warn := decodeWarnings(t, pngFile(t, c.img, c.profile))
		if got, want := color.NRGBAModel.Convert(img.At(0, 0)), color.NRGBAModel.Convert(c.img.At(0, 0)); got != want {
			t.Errorf("%s: pixel %v changed to %v", name, want, got)
		}
		if c.warning {
			if strings.Count(warn, "\n") != 1 || !strings.Contains(warn, "colour profile") {
				t.Errorf("%s: want one warning line about the colour profile, got %q", name, warn)
			}
		} else if warn != "" {
			t.Errorf("%s: unexpected warning %q", name, warn)
		}
	}
}

func utf16(s string) []byte {
	var b []byte
	for _, r := range s {
		b = binary.BigEndian.AppendUint16(b, uint16(r))
	}
	return b
}

// TestDecodeImageKeepsGIFScreen checks a GIF whose first frame is smaller than its screen.
func TestDecodeImageKeepsGIFScreen(t *testing.T) {
	frame := image.NewPaletted(image.Rect(2, 1, 3, 2), color.Palette{color.Black})
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}, Config: image.Config{Width: 8, Height: 4}}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "in.gif")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	img, _ := decodeWarnings(t, file)
	if got := img.Bounds(); got != image.Rect(0, 0, 8, 4) {
		t.Fatalf("bounds %v, want the 8x4 screen", got)
	}
	for p, want := range map[image.Point]color.Color{{2, 1}: color.Black, {0, 0}: color.White, {3, 1}: color.White} {
		r, g, bl, a := img.At(p.X, p.Y).RGBA()
		wr, wg, wb, wa := want.RGBA()
		differs := r != wr || g != wg || bl != wb || a != wa
		if differs {
			t.Errorf("pixel %v = %v, want %v", p, img.At(p.X, p.Y), want)
		}
	}
}
