package fastjpeg

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"testing"
)

// usual makes files that Decode takes: a file of each layout, and two with the
// encoder of image/jpeg.
func usual(t testing.TB) [][]byte {
	r := rand.New(rand.NewPCG(1, 2))
	files := [][]byte{
		randomFile(r, layout{w: 33, h: 17, luma: 0x22, most: 40, quant: 20}),
		randomFile(r, layout{w: 40, h: 9, luma: 0x21, most: 1023, quant: 255}),
		randomFile(r, layout{w: 17, h: 24, luma: 0x11, most: 3, quant: 60}),
		randomFile(r, layout{w: 161, h: 9, luma: 0x22, most: 2, quant: 9, restart: 1}),
		randomFile(r, layout{w: 50, h: 20, luma: 0x21, most: 20, quant: 30, restart: 3}),
		randomFile(r, layout{w: 50, h: 20, luma: 0x22, grey: true, most: 100, quant: 30, restart: 7}),
	}
	color, grey := image.NewRGBA(image.Rect(0, 0, 40, 30)), image.NewGray(image.Rect(0, 0, 20, 10))
	for i := range color.Pix {
		color.Pix[i] = uint8(i * i >> 7)
	}
	for i := range grey.Pix {
		grey.Pix[i] = uint8(i * 5)
	}
	for _, m := range []image.Image{color, grey} {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, m, nil); err != nil {
			t.Fatal(err)
		}
		files = append(files, b.Bytes())
	}
	return files
}

// rare makes two RGB files, one with the Adobe marker and one with the names R, G and
// B, and a file with 5 codes of 1 bit.
func rare(t testing.TB) [][]byte {
	file := usual(t)[0]
	adobe := append([]byte{0xff, app14, 0, 14}, "Adobe\x00\x64\x00\x00\x00\x00\x00"...)
	names := slices.Clone(file)
	frame, scan := bytes.Index(file, []byte{0xff, sof0}), bytes.Index(file, []byte{0xff, sos})
	for i, name := range []byte("RGB") {
		names[frame+10+3*i], names[scan+5+2*i] = name, name
	}
	codes := slices.Clone(file)
	counts := codes[bytes.Index(file, []byte{0xff, dht})+5:]
	counts[0], counts[2] = counts[2], counts[0]
	return [][]byte{slices.Insert(slices.Clone(file), 2, adobe...), names, codes}
}

// compare reports whether Decode takes file. It fails when the picture is not equal
// to the picture of image/jpeg.
func compare(t *testing.T, file []byte) bool {
	t.Helper()
	got, ok := Decode(file)
	if !ok {
		return false
	}
	want, err := jpeg.Decode(bytes.NewReader(file))
	if err != nil {
		t.Fatalf("took a file that image/jpeg refuses: %v\n%x", err, file)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the %T %v differs from the %T %v\n%x", got, got.Bounds(), want, want.Bounds(), file)
	}
	return true
}

func FuzzDecode(f *testing.F) {
	for _, file := range append(usual(f), rare(f)...) {
		f.Add(file)
	}
	f.Fuzz(func(t *testing.T, file []byte) { compare(t, file) })
}

// TestDecodeTakesUsualFiles reads random pictures of each layout and size. Only the
// large ones use the tables with two symbols.
func TestDecodeTakesUsualFiles(t *testing.T) {
	files, large := usual(t), rand.New(rand.NewPCG(5, 6))
	for most := range int32(12) {
		files = append(files, randomFile(large, layout{w: 260, h: 210, luma: 0x22, most: 1 + most/3, quant: 30}))
	}
	for i, file := range files {
		if !compare(t, file) {
			t.Errorf("refused the file %d", i)
		}
	}
	r := rand.New(rand.NewPCG(3, 4))
	for range 400 {
		l := layout{
			w: 1 + r.IntN(90), h: 1 + r.IntN(60), luma: []byte{0x11, 0x21, 0x22}[r.IntN(3)], grey: r.IntN(4) == 0,
			restart: max(0, r.IntN(40)-20), most: 1 + r.Int32N(1<<r.IntN(11)), quant: 1 + r.IntN(255),
		}
		if !compare(t, randomFile(r, l)) {
			t.Errorf("refused the layout %+v", l)
		}
	}
}

// TestDecodeOfDamage reads the rare files, files that end too early and files with a
// wrong byte in the headers or in the data.
func TestDecodeOfDamage(t *testing.T) {
	for _, file := range rare(t) {
		compare(t, file)
	}
	r := rand.New(rand.NewPCG(7, 8))
	taken := 0
	for _, file := range usual(t) {
		for i := range 300 {
			compare(t, file[:r.IntN(len(file))])
			wrong := slices.Clone(file)
			at := r.IntN(len(file))
			if i%2 == 0 {
				at = r.IntN(bytes.Index(file, []byte{0xff, sos}) + 14)
			}
			wrong[at] = byte(r.IntN(256))
			if compare(t, wrong) {
				taken++
			}
		}
	}
	if taken < 300 {
		t.Errorf("took %d files with a wrong byte, want 300 at least", taken)
	}
}

// TestDecodeAllocatesForTheData gives a small file with the size of a large picture.
func TestDecodeAllocatesForTheData(t *testing.T) {
	file := usual(t)[2]
	at := bytes.Index(file, []byte{0xff, sof0}) + 5
	copy(file[at:], []byte{0x10, 0, 0x10, 0})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, ok := Decode(file)
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; ok || got > 100_000 {
		t.Errorf("took %v and %d bytes for a file of %d bytes, want false and 100000 at most", ok, got, len(file))
	}
}
