package fastpng

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"hash/adler32"
	"hash/crc32"
	"image/png"
	"io"
	"math/bits"
	"math/rand/v2"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
)

var kinds = []byte{grey, rgb, paletted, rgba}

// chunkBytes gives one chunk with its length and its CRC-32.
func chunkBytes(name string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(append(b, name...), data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// pngFile gives a file of w x h pixels whose zlib stream is in IDAT chunks of
// at most cut bytes. An odd cut gives a palette some alpha.
func pngFile(kind byte, w, h int, stream []byte, cut int) []byte {
	head := binary.BigEndian.AppendUint32(nil, uint32(w))
	head = append(binary.BigEndian.AppendUint32(head, uint32(h)), 8, kind, 0, 0, 0)
	b := append([]byte("\x89PNG\r\n\x1a\n"), chunkBytes("IHDR", head)...)
	if kind == paletted {
		colours := make([]byte, 3*(1+cut%256))
		for i := range colours {
			colours[i] = byte(i * 37)
		}
		b = append(b, chunkBytes("PLTE", colours)...)
		if cut%2 == 1 {
			b = append(b, chunkBytes("tRNS", colours[:1+cut%64])...)
		}
	}
	b = append(b, chunkBytes("tEXt", []byte("a\x00b"))...)
	for len(stream) > cut {
		b = append(b, chunkBytes("IDAT", stream[:cut])...)
		stream = stream[cut:]
	}
	b = append(b, chunkBytes("IDAT", stream)...)
	return append(append(b, chunkBytes("IEND", nil)...), "more"...)
}

// deflated gives the deflate stream of raw.
func deflated(raw []byte, level int) []byte {
	var b bytes.Buffer
	w, _ := flate.NewWriter(&b, level)
	w.Write(raw)
	w.Close()
	return b.Bytes()
}

// bitString gives the bytes of a deflate stream from its bits in their order.
func bitString(runs ...string) string {
	all := strings.ReplaceAll(strings.Join(runs, ""), " ", "")
	b := make([]byte, (len(all)+7)/8)
	for i, c := range all {
		b[i/8] |= byte(c-'0') << (i % 8)
	}
	return string(b)
}

// zlibStream puts a deflate stream between a header and the checksum of raw.
func zlibStream(deflate, raw []byte) []byte {
	b := append([]byte{0x78, 0x9c}, deflate...)
	return binary.BigEndian.AppendUint32(b, adler32.Checksum(raw))
}

// wrap puts a deflate stream in a file of a size that its bytes fill. Width 0
// gives one long row. An edge above 0 puts a stored block before the stream, so
// that the stream starts edge bytes after a place near the end of in.
func wrap(deflate []byte, kind byte, width, edge int) []byte {
	if edge > 0 {
		n := uint16(inSize - 2*inMargin + edge)
		block := binary.LittleEndian.AppendUint16([]byte{0}, n)
		block = binary.LittleEndian.AppendUint16(block, ^n)
		deflate = slices.Concat(block, make([]byte, n), deflate)
	}
	raw, _ := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(deflate)), 1<<20))
	channels := (&header{kind: kind}).channels()
	w := width
	if w == 0 {
		w = min(max(1, (len(raw)-1)/channels), maxSide)
	}
	h := min(max(1, len(raw)/(1+w*channels)), maxSide)
	return pngFile(kind, w, h, zlibStream(deflate, raw), 2+width*width)
}

// sameAsPNG fails when Decode takes file and gives another image than
// image/png, or when two threads and small parts change the result. It tells if
// Decode and image/png take the file.
func sameAsPNG(t *testing.T, file []byte) (fast, std bool) {
	t.Helper()
	c, err := png.DecodeConfig(bytes.NewReader(file))
	if err == nil && c.Width*c.Height > 1<<24 {
		return false, false
	}
	got, ok := Decode(file)
	want, err := png.Decode(bytes.NewReader(file))
	if ok && !reflect.DeepEqual(got, want) {
		t.Fatalf("the image is not the one of image/png (its error: %v)", err)
	}
	if two, same := decode(file, 2, 1); same != ok || !reflect.DeepEqual(two, got) {
		t.Fatalf("two threads take the file: %v, one: %v, or the images differ", same, ok)
	}
	return ok, err == nil
}

// rawRows gives rows with a filter each and bytes that are near, rare, far
// apart or equal, as the part of the picture asks for.
func rawRows(r *rand.Rand, size, h int, filter byte) []byte {
	raw := make([]byte, 0, size*h)
	for y := range h {
		f := filter
		if f > 4 {
			f = byte(r.IntN(5))
		}
		raw = append(raw, f)
		for range size - 1 {
			v := byte(bits.TrailingZeros32(r.Uint32()))
			back := 1 + r.IntN(1<<r.IntN(15))
			switch part := y * 4 / h; {
			case part == 1:
				v = byte(r.IntN(256))
			case part > 1 && len(raw) > back:
				v = raw[len(raw)-back]
			}
			raw = append(raw, v)
		}
	}
	return raw
}

// FuzzDecode compares Decode with image/png for a file and for a deflate stream
// in a right file, and the fast ways to undo a filter with the plain ones. With bytes
// after the stream, image/png takes some files, and Decode none.
func FuzzDecode(f *testing.F) {
	r := rand.New(rand.NewPCG(1, 2))
	blocks := map[byte]bool{}
	for i, kind := range kinds {
		channels := (&header{kind: kind}).channels()
		for filter := range byte(6) {
			for _, level := range []int{0, flate.HuffmanOnly, 6} {
				for _, size := range [][2]int{{1, 1}, {2, 4}, {3, 5}, {150, 380}} {
					stream := deflated(rawRows(r, 1+size[0]*channels, size[1], filter), level)
					blocks[stream[0]>>1&3] = true
					f.Add(stream, byte(i), byte(size[0]))
				}
			}
		}
	}
	far := bitString("1 10 00110000 00110000", strings.Repeat("11000101 00000", 200),
		strings.Repeat("11000101 11101 1111111111111", 439), "0000000")
	f.Add([]byte(far), byte(0), byte(255))
	fixed := deflated(make([]byte, 300), 6)
	blocks[fixed[0]>>1&3] = true
	f.Add(fixed, byte(0), byte(0))
	var parts bytes.Buffer
	w, _ := flate.NewWriter(&parts, 6)
	for i := range 3 {
		w.Write(bytes.Repeat([]byte{byte(i)}, 300))
		w.Flush()
	}
	w.Write(rawRows(r, 1000, 1, 5))
	w.Close()
	f.Add(bytes.Repeat([]byte{255}, 2*adlerBlock), byte(0), byte(0))
	for edge := range 64 {
		f.Add(parts.Bytes(), byte(4*edge), byte(0))
	}
	tail := binary.BigEndian.AppendUint32(deflated(make([]byte, 11), 6), adler32.Checksum(make([]byte, 11)))
	f.Add(append(tail, 1, 2, 3), byte(0), byte(0))
	if len(blocks) != 3 {
		f.Fatal("the seeds do not have each kind of block")
	}
	f.Fuzz(func(t *testing.T, data []byte, kind, width byte) {
		sameAsPNG(t, data)
		file := func(stream []byte) []byte {
			return wrap(stream, kinds[int(kind)%len(kinds)], int(width), int(kind)/len(kinds))
		}
		rest := bytes.NewReader(data)
		io.Copy(io.Discard, io.LimitReader(flate.NewReader(rest), 1<<20))
		if rest.Len() > 0 {
			sameAsPNG(t, file(data))
		}
		if fast, std := sameAsPNG(t, file(data[:len(data)-rest.Len()])); fast != std {
			t.Fatalf("Decode takes the file: %v, image/png: %v", fast, std)
		}
		if got, want := adler(1, data), adler32.Checksum(data); got != want {
			t.Fatalf("the Adler-32 is %08x, want %08x", got, want)
		}
		for _, w := range []int{1, 2, 7, 8, 9, len(data) / 20} {
			sameRows(t, data, w, 3, 0xff<<24)
			sameRows(t, data, w, 4, 0)
		}
	})
}

// sameRows cuts data into the row above and four rows of w pixels. It compares
// the ways to undo a filter of more rows or pixels at once with the plain code.
func sameRows(t *testing.T, data []byte, w, channels int, alpha uint32) {
	t.Helper()
	size, stride := 1+channels*w, pixel*w
	if w < 1 || len(data) < stride+4*size+slack {
		return
	}
	blank, rows := make([]byte, 5*stride), data[stride:]
	for i := range w {
		binary.LittleEndian.PutUint32(blank[pixel*i:], binary.LittleEndian.Uint32(data[pixel*i:])|alpha)
	}
	want, pairs, four := bytes.Clone(blank), bytes.Clone(blank), bytes.Clone(blank)
	for i := range 4 {
		paeth(want[(i+1)*stride:][:stride], want[i*stride:], rows[i*size+1:], channels, alpha, 0)
	}
	for i := 0; i < 4; i += 2 {
		paethPair(pairs[(i+1)*stride:][:2*stride], pairs[i*stride:][:stride], rows[i*size+1:], rows[(i+1)*size+1:], channels, alpha)
	}
	wrongFour := paethFour(four, rows, size, channels, alpha) && !bytes.Equal(four, want)
	if wrongFour || !bytes.Equal(pairs, want) {
		t.Fatalf("two or four rows of %d pixels with %d channels at once differ", w, channels)
	}
	for filter := 1; filter < 4; filter++ {
		one, plain := make([]byte, stride), make([]byte, stride)
		undoRow(one, blank[:stride], rows[1:], filter, channels, alpha)
		plainRow(plain, blank[:stride], rows[1:], filter, channels, alpha)
		if !bytes.Equal(one, plain) {
			t.Fatalf("filter %d of a row of %d pixels with %d channels differs", filter, w, channels)
		}
	}
}

// TestDecodeRefusesDamage gives files with one fault to Decode. image/png
// refuses each of them too.
func TestDecodeRefusesDamage(t *testing.T) {
	raw := rawRows(rand.New(rand.NewPCG(3, 4)), 1+3*9, 7, 5)
	stream := zlibStream(deflated(raw, 6), raw)
	good := pngFile(rgb, 9, 7, stream, 100)
	if fast, std := sameAsPNG(t, good); !fast || !std {
		t.Fatal("the file without a fault is refused")
	}
	change := func(b []byte, at int) []byte {
		b = bytes.Clone(b)
		b[(at+len(b))%len(b)] ^= 1
		return b
	}
	row := func(deflate string, raw ...byte) []byte {
		return pngFile(grey, 1, 1, zlibStream([]byte(deflate), raw), 100)
	}
	zeros := func(w int, codes ...string) []byte {
		stream := []byte(bitString("1 10", strings.Join(codes, "")))
		return pngFile(grey, w, 1, zlibStream(stream, make([]byte, 1+w)), 100)
	}
	tooMany := bitString("1 01 00000 00000 0111",
		"000 000 010 000 000 000 000 000 000 000 000 000 000 010 000 010 000 010",
		"00 10 11 1111111 11 0001011 01 01 00", "0 0 11")
	tooFew := bitString("1 01 00000 00000 0111",
		"000 000 010 000 000 000 000 000 000 000 000 000 000 010 000 010 000 010",
		"00 11 1111111 11 0101011 01 00", "0 0 10")
	noFirst := bitString("1 01 00000 00000 0111", "010 000 010", strings.Repeat("000", 14), "100",
		"10 00 0 11 1111111 11 1110011 0 0", "0 0 1")
	moreBack := bitString("1 01 00000 01111 0111", "010 000 010", strings.Repeat("000", 14), "100",
		"0 11 1111111 11 0101011 0 0 11 1100100", "0 0 1")
	at := func(file []byte, name string) int { return bytes.LastIndex(file, []byte(name)) - 4 }
	with := func(file []byte, before, name string, data []byte) []byte {
		return slices.Insert(bytes.Clone(file), at(file, before), chunkBytes(name, data)...)
	}
	colours := pngFile(paletted, 27, 7, stream, 100)
	if fast, std := sameAsPNG(t, colours); !fast || !std {
		t.Fatal("the palette file without a fault is refused")
	}
	files := map[string][]byte{
		"incomplete code":     row(tooFew, 0, 0),
		"repeat of nothing":   row(noFirst, 3, 3),
		"31 distances":        row(moreBack, 0, 0),
		"cut stored block":    row("\x01\x32\x00\xcd\xff\x00\x00"),
		"chunk between IDAT":  with(good, "IDAT", "tEXt", nil),
		"no palette":          slices.Delete(bytes.Clone(colours), at(colours, "PLTE"), at(colours, "tEXt")),
		"two palettes":        with(colours, "tEXt", "PLTE", make([]byte, 3)),
		"alpha two times":     with(with(colours, "tEXt", "tRNS", []byte{1}), "tEXt", "tRNS", []byte{1}),
		"two headers":         with(good, "tEXt", "IHDR", make([]byte, 13)),
		"CRC-32 of IHDR":      change(good, 8+8+13),
		"CRC-32 of IDAT":      change(good, len(good)-len("more")-12-1),
		"Adler-32":            pngFile(rgb, 9, 7, change(stream, -1), 100),
		"zlib header":         pngFile(rgb, 9, 7, change(stream, 1), 100),
		"one row less":        pngFile(rgb, 9, 8, stream, 100),
		"one row more":        pngFile(rgb, 9, 6, stream, 100),
		"distance too far":    zeros(2, "0000001 00000 0000000"),
		"distance code 30":    zeros(10, strings.Repeat("00110000", 8), "0000001 11110 0000000"),
		"over-subscribed":     row(tooMany, 0, 0),
		"bytes after the sum": pngFile(rgb, 9, 7, append(bytes.Clone(stream), make([]byte, 5000)...), 1<<16),
		"block of kind 3":     row("\x07\x00\x00\x00"),
		"length of a stored":  row("\x01\x02\x00\xfe\xff\x00\x00"),
		"no end of the block": row("\x63\x00\x00\x00"),
	}
	for i := range len(good) - len("more") {
		files["cut"] = good[:i]
		for name, file := range files {
			if fast, std := sameAsPNG(t, file); fast || std {
				t.Fatalf("%s (%d bytes): Decode takes it: %v, image/png: %v", name, len(file), fast, std)
			}
		}
		clear(files)
	}
}

// TestFixedTablesAreKept reads empty fixed blocks, and looks if the second one makes the
// tables again. After a dynamic block they are made again.
func TestFixedTablesAreKept(t *testing.T) {
	d := &decoder{reader: &reader{chunks: [][]byte{make([]byte, 99)}}, outLim: 1}
	d.part = d.newPart()
	if !d.block(1) {
		t.Fatal("the first fixed block is refused")
	}
	d.lit[litMask] = 0
	if d.block(1); d.lit[litMask] != 0 {
		t.Error("the second fixed block makes the tables again")
	}
	var stream bytes.Buffer
	w, _ := flate.NewWriter(&stream, 6)
	found := []byte{}
	for _, raw := range [][]byte{make([]byte, 300), rawRows(rand.New(rand.NewPCG(9, 9)), 100, 60, 5), make([]byte, 300)} {
		at := stream.Len()
		w.Write(raw)
		w.Flush()
		found = append(found, stream.Bytes()[at]>>1&3)
	}
	w.Close()
	if !bytes.Equal(found, []byte{1, 2, 1}) {
		t.Fatalf("the blocks have the kinds %d, want 1, 2 and 1", found)
	}
	if fast, std := sameAsPNG(t, wrap(stream.Bytes(), grey, 99, 0)); !fast || !std {
		t.Errorf("Decode takes the file: %v, image/png: %v", fast, std)
	}
}

// TestPartsEndAtEachByte ends the parts at each byte of a row, with a good file
// and with one fault at a time. No goroutine stays in the bubble.
func TestPartsEndAtEachByte(t *testing.T) {
	const w, h, size = 9, 1400, 1 + 3*9
	raw := rawRows(rand.New(rand.NewPCG(7, 8)), size, h, 5)
	file := func(raw []byte, level int) []byte {
		return pngFile(rgb, w, h, zlibStream(deflated(raw, level), raw), 1<<16)
	}
	filter := func(row int) []byte {
		b := bytes.Clone(raw)
		b[row*size] = 5
		return b
	}
	for _, level := range []int{0, 6} {
		good := file(raw, level)
		want, err := png.Decode(bytes.NewReader(good))
		if err != nil {
			t.Fatal(err)
		}
		bad := map[string][]byte{
			"first filter":           file(filter(0), level),
			"filter before the last": file(filter(h-2), level),
			"last filter":            file(filter(h-1), level),
			"one byte less":          file(raw[:len(raw)-1], level),
			"one row less":           file(raw[:len(raw)-size], level),
			"one byte more":          file(append(bytes.Clone(raw), 0), level),
			"one row more":           file(append(bytes.Clone(raw), raw[:size]...), level),
			"checksum":               pngFile(rgb, w, h, zlibStream(deflated(raw, level), raw[1:]), 1<<16),
		}
		synctest.Test(t, func(t *testing.T) {
			for part := uint(size); part <= 2*size; part += 7 {
				if got, ok := decode(good, 2, part); !ok || !reflect.DeepEqual(got, want) {
					t.Fatalf("level %d, part of %d: two threads take the file: %v, or the images differ", level, part, ok)
				}
				for name, file := range bad {
					if _, ok := decode(file, 2, part); ok {
						t.Fatalf("level %d, part of %d: two threads take a file with a fault: %s", level, part, name)
					}
				}
			}
		})
	}
}

// TestDecodeTakesTheWidestRows reads rows that fill out to its limit.
func TestDecodeTakesTheWidestRows(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for _, kind := range kinds {
		raw := rawRows(r, 1+maxSide*(&header{kind: kind}).channels(), 3, 5)
		for _, level := range []int{0, 6} {
			file := pngFile(kind, maxSide, 3, zlibStream(deflated(raw, level), raw), 1<<16)
			if fast, std := sameAsPNG(t, file); !fast || !std {
				t.Errorf("kind %d, level %d: Decode takes the file: %v, image/png: %v", kind, level, fast, std)
			}
		}
	}
}

// TestDecodeAllocatesForTheData gives a small file with a large picture in its
// header. Decode refuses it before it allocates the pixels.
func TestDecodeAllocatesForTheData(t *testing.T) {
	file := pngFile(rgba, 8000, 8000, zlibStream([]byte("\x03\x00"), nil), 100)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, ok := Decode(file)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; ok || n > 1<<20 {
		t.Fatalf("Decode took the file: %v, and allocated %d bytes", ok, n)
	}
}
