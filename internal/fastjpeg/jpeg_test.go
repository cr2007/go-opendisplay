package fastjpeg

import (
	"bytes"
	"hash/crc32"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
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

// compare reports whether Decode takes file. It fails when the picture is not equal to the picture
// of image/jpeg, when threads with small parts change the result, and when Decode allocates more
// than its doc says.
func compare(t *testing.T, file []byte) bool {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, ok := Decode(file)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 2<<20+280*uint64(len(file)) {
		t.Fatalf("a file of %d bytes: %d bytes allocated\n%x", len(file), n, file)
	}
	for _, blocks := range []int{1, 12, 50} {
		if same, taken := decode(file, 3, blocks); taken != ok {
			t.Fatalf("parts of %d blocks: took the file %v, and one thread %v\n%x", blocks, taken, ok, file)
		} else if ok && !reflect.DeepEqual(got, same) {
			t.Fatalf("parts of %d blocks give another picture than one thread\n%x", blocks, file)
		}
	}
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

// FuzzDecode reads file. For a seed above 0, seed and file select a random file with 3 wrong bytes at
// most, and Decode must take it when no byte is wrong. It starts with usual and rare files, and a
// small file with the size of a large picture.
func FuzzDecode(f *testing.F) {
	large := usual(f)[2]
	copy(large[bytes.Index(large, []byte{0xff, sof0})+5:], []byte{0x10, 0, 0x10, 0})
	for _, file := range append(append(usual(f), rare(f)...), large) {
		f.Add(file, uint64(0), uint8(0))
	}
	f.Add([]byte(nil), uint64(1), uint8(0))
	f.Fuzz(func(t *testing.T, file []byte, seed uint64, wrong uint8) {
		if seed > 0 {
			r := rand.New(rand.NewPCG(seed, uint64(crc32.ChecksumIEEE(file))))
			file = anyFile(r)
			for range wrong % 4 {
				file[r.IntN(len(file))] = byte(r.IntN(256))
			}
		}
		taken, right := compare(t, file), seed > 0 && wrong%4 == 0
		if right && !taken {
			t.Fatalf("refused a right file\n%x", file)
		}
	})
}

// anyFile makes a small file with the writer, or with the encoder of image/jpeg.
func anyFile(r *rand.Rand) []byte {
	if r.IntN(4) > 0 {
		return randomFile(r, anyLayout(r))
	}
	m, noise := image.NewRGBA(image.Rect(0, 0, 1+r.IntN(90), 1+r.IntN(60))), 1+r.IntN(256)
	for i := range m.Pix {
		m.Pix[i] = uint8(i*i>>7 + r.IntN(noise))
	}
	var b bytes.Buffer
	jpeg.Encode(&b, m, &jpeg.Options{Quality: 1 + r.IntN(100)})
	return b.Bytes()
}

// anyLayout gives the layout of a small file.
func anyLayout(r *rand.Rand) layout {
	return layout{
		w: 1 + r.IntN(90), h: 1 + r.IntN(60), luma: []byte{0x11, 0x21, 0x22}[r.IntN(3)], grey: r.IntN(4) == 0,
		restart: max(0, r.IntN(40)-20), most: 1 + r.Int32N(1<<r.IntN(11)), quant: 1 + r.IntN(255),
	}
}

// TestDecodeTakesUsualFiles reads random pictures of each layout and size. The large
// ones have parts of the usual size.
func TestDecodeTakesUsualFiles(t *testing.T) {
	files, large := usual(t), rand.New(rand.NewPCG(5, 6))
	for most := range int32(12) {
		files = append(files, randomFile(large, layout{w: 260, h: 210 + 40*int(most), luma: 0x22, most: 1 + most/3, quant: 30}))
	}
	for i, file := range files {
		if !compare(t, file) {
			t.Errorf("refused the file %d", i)
		}
	}
	r := rand.New(rand.NewPCG(3, 4))
	for range 400 {
		l := anyLayout(r)
		if !compare(t, randomFile(r, l)) {
			t.Errorf("refused the layout %+v", l)
		}
	}
}

// TestDecodeOfDamage reads the rare files, files that end too early or too late and files
// with a wrong byte in the headers or in the data. A thread that stays after its call fails it.
func TestDecodeOfDamage(t *testing.T) { synctest.Test(t, decodeDamage) }

func decodeDamage(t *testing.T) {
	for _, file := range rare(t) {
		compare(t, file)
	}
	r := rand.New(rand.NewPCG(7, 8))
	for range 40 {
		file := randomFile(r, layout{w: 50, h: 20, luma: 0x22, most: 20, quant: 30})
		compare(t, slices.Insert(file, len(file)-2, 0))
	}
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

// TestDecodeAllocatesForTheData gives a small file with the size of a large picture, a
// grey picture with the data of 400,000 more blocks, and a file of 3,640 small tables.
func TestDecodeAllocatesForTheData(t *testing.T) {
	file := usual(t)[2]
	at := bytes.Index(file, []byte{0xff, sof0}) + 5
	copy(file[at:], []byte{0x10, 0, 0x10, 0})
	var white bytes.Buffer
	if err := jpeg.Encode(&white, image.NewGray(image.Rect(0, 0, 400, 400)), nil); err != nil {
		t.Fatal(err)
	}
	long := white.Bytes()
	long = slices.Insert(long, len(long)-300, bytes.Repeat(long[len(long)-300:len(long)-297], 100_000)...)
	tables := append([]byte{0xff, soi, 0xff, dht, 0xff, 0xf2}, bytes.Repeat(append([]byte{0x10, 1}, make([]byte, 16)...), 3640)...)
	for _, c := range []struct {
		file []byte
		most uint64
	}{{file, 100_000}, {long, 3_000_000}, {tables, 100_000}} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, ok := decode(c.file, maxThreads, partBlocks)
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; ok || got > c.most {
			t.Errorf("took %v and %d bytes for a file of %d bytes, want false and %d at most", ok, got, len(c.file), c.most)
		}
	}
}
