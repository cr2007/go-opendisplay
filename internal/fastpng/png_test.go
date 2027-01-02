package fastpng

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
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

// field gives the n bits of v, the low one first.
func field(v, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = '0' + byte(v>>i&1)
	}
	return string(b)
}

// dynamicBlocks compresses raw into blocks with a code of their own. The counts give the
// symbols of each block in turn. All blocks have the same code: 7 to 9 bits for a
// literal or a length, and 4 or 5 bits for a distance.
func dynamicBlocks(raw []byte, counts ...int) []byte {
	// Step 1: the code lengths, where 01 repeats the last one 3 to 6 times
	head := "01 10111 10111 0001" + "010 000 000 000 010 110 110 000 000 110 000 110"
	code := map[int]string{8: "00", 4: "100", 5: "101", 7: "110", 9: "111"}
	for _, run := range [][2]int{{8, 144}, {9, 113}, {7, 23}, {8, 1}, {7, 4}, {9, 1}, {4, 2}, {5, 28}} {
		head += code[run[0]]
		n := run[1] - 1
		for ; n >= 3; n -= min(n, 6) {
			head += "01" + field(min(n, 6)-3, 2)
		}
		head += strings.Repeat(code[run[0]], n)
	}
	// Step 2: the blocks, with a match where 3 bytes come again
	var s strings.Builder
	last := map[string]int{}
	for at, i := 0, 0; at < len(raw); i++ {
		var body strings.Builder
		for n := counts[i%len(counts)]; n > 0 && at < len(raw); n-- {
			key := string(raw[at:min(at+3, len(raw))])
			from, again := last[key]
			last[key] = at
			usable := again && len(key) == 3 && at-from <= window
			if !usable {
				body.WriteString(literalCode(raw[at]))
				at++
				continue
			}
			size := 3
			for size < 10 && at+size < len(raw) && raw[from+size] == raw[at+size] {
				size++
			}
			body.WriteString(matchCode(size, at-from))
			at += size
		}
		final := "0"
		if at == len(raw) {
			final = "1"
		}
		s.WriteString(final + head + body.String() + "111111110")
	}
	return []byte(bitString(s.String()))
}

// literalCode gives the code of a literal in dynamicBlocks.
func literalCode(v byte) string {
	if v < 144 {
		return fmt.Sprintf("%08b", 54+int(v))
	}
	return fmt.Sprintf("%09b", 398+int(v)-144)
}

// matchCode gives the codes of a match of 3 to 10 bytes in dynamicBlocks.
func matchCode(size, back int) string {
	s := 0
	for s < 29 && int(distValues[s+1]>>baseShift) <= back {
		s++
	}
	far := fmt.Sprintf("%05b", s+2)
	if s < 2 {
		far = fmt.Sprintf("%04b", s)
	}
	base, extra := int(distValues[s]>>baseShift), int(distValues[s]&sizeBits)
	return fmt.Sprintf("%07b", size-3) + far + field(back-base, extra)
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
// image/png, when two threads and small parts change the result, or when it allocates
// more than the data can fill. It tells if Decode and image/png take the file.
func sameAsPNG(t *testing.T, file []byte) (fast, std bool) {
	t.Helper()
	c, err := png.DecodeConfig(bytes.NewReader(file))
	if err == nil && c.Width*c.Height > 1<<24 {
		return false, false
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, ok := Decode(file)
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > 8<<20+maxRatio*4/3*uint64(len(file)) {
		t.Fatalf("a file of %d bytes: %d bytes allocated", len(file), n)
	}
	want, err := png.Decode(bytes.NewReader(file))
	if ok && !reflect.DeepEqual(got, want) {
		t.Fatalf("the image is not the one of image/png (its error: %v)", err)
	}
	for _, way := range [][2]int{{2, 1}, {3, 1}, {4, 1}, {4, 9000}} {
		if more, same := decode(file, way[0], uint(way[1])); same != ok || !reflect.DeepEqual(more, got) {
			t.Fatalf("%d threads with parts of %d take the file: %v, Decode: %v, or the images differ", way[0], way[1], same, ok)
		}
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

// FuzzDecode compares Decode with image/png for a file, and for a deflate stream or compressed rows
// in a right file. It compares the fast ways to undo a filter with the plain ones. With bytes after
// the stream, image/png takes some files, and Decode none.
func FuzzDecode(f *testing.F) {
	r := rand.New(rand.NewPCG(1, 2))
	blocks := map[byte]bool{}
	for i, kind := range kinds {
		channels := (&header{kind: kind}).channels()
		for filter := range byte(6) {
			sizes := [][2]int{{1, 1}, {2, 4}, {3, 5}, {40, 30}}
			if filter > 3 {
				sizes = append(sizes, [2]int{150, 380})
			}
			for _, level := range []int{0, flate.HuffmanOnly, 6} {
				for _, size := range sizes {
					stream := deflated(rawRows(r, 1+size[0]*channels, size[1], filter), level)
					blocks[stream[0]>>1&3] = true
					f.Add(stream, byte(i), byte(size[0]), byte(0))
				}
			}
		}
	}
	far := bitString("1 10 00110000 00110000", strings.Repeat("11000101 00000", 200),
		strings.Repeat("11000101 11101 1111111111111", 439), "0000000")
	f.Add([]byte(far), byte(0), byte(255), byte(0))
	fixed := deflated(make([]byte, 300), 6)
	blocks[fixed[0]>>1&3] = true
	f.Add(fixed, byte(0), byte(0), byte(0))
	var parts bytes.Buffer
	w, _ := flate.NewWriter(&parts, 6)
	for i := range 3 {
		w.Write(bytes.Repeat([]byte{byte(i)}, 300))
		w.Flush()
	}
	w.Write(rawRows(r, 1000, 1, 5))
	w.Close()
	f.Add(bytes.Repeat([]byte{255}, 2*adlerBlock), byte(0), byte(0), byte(0))
	for edge := range 64 {
		f.Add(parts.Bytes(), byte(4*edge), byte(0), byte(0))
	}
	for _, n := range []int{5, 700, 1300, 5000} {
		f.Add(dynamicBlocks(rawRows(r, 100, 150, 5), n), byte(0), byte(99), byte(0))
	}
	tail := binary.BigEndian.AppendUint32(deflated(make([]byte, 11), 6), adler32.Checksum(make([]byte, 11)))
	f.Add(append(tail, 1, 2, 3), byte(0), byte(0), byte(0))
	f.Add(pngFile(rgba, 2000, 2000, zlibStream([]byte("\x03\x00"), nil), 100), byte(0), byte(0), byte(0))
	if len(blocks) != 3 {
		f.Fatal("the seeds do not have each kind of block")
	}
	f.Add(rawRows(r, 64, 40, 5), byte(0), byte(21), byte(200))
	f.Add(rawRows(r, 64, 4, 5), byte(0), byte(21), byte(80))
	f.Fuzz(func(t *testing.T, data []byte, kind, width, level byte) {
		if level == 0 {
			sameAsPNG(t, data)
		} else {
			kind %= byte(len(kinds))
			data = compressed(data, kinds[kind], int(width), int(level))
		}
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

// compressed gives the deflate stream of whole rows from raw, with a right filter for each row. A
// level below 128 selects one of compress/flate and repeats a short raw, for long matches. A level
// above it gives blocks of level-127 symbols.
func compressed(raw []byte, kind byte, width, level int) []byte {
	times := 1
	if level < 128 && len(raw) < 1<<12 {
		times += level / 12
	}
	raw = bytes.Repeat(raw, times)
	channels := (&header{kind: kind}).channels()
	if width == 0 {
		width = max(1, (len(raw)-1)/channels)
	}
	size := 1 + width*channels
	raw = append(raw, make([]byte, size)...)[:max(1, len(raw)/size)*size]
	for i := 0; i < len(raw); i += size {
		raw[i] %= 5
	}
	if level >= 128 {
		return dynamicBlocks(raw, level-127)
	}
	return deflated(raw, level%12-2)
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

// blockFile gives a grey picture in dynamic blocks with the given counts of symbols, its
// decoder for 4 threads, and its header.
func blockFile(t *testing.T, counts ...int) ([]byte, *decoder, *header) {
	t.Helper()
	const w, h = 199, 500
	r := rand.New(rand.NewPCG(9, 10))
	raw := make([]byte, (1+w)*h)
	for i := range raw {
		if i%(1+w) > 0 {
			raw[i] = byte(r.IntN(40))
		}
	}
	file := pngFile(grey, w, h, zlibStream(dynamicBlocks(raw, counts...), raw), 777)
	head, ok := parse(file)
	if !ok {
		t.Fatal("the file is refused")
	}
	d := &decoder{reader: &reader{chunks: head.idat}, size: 1 + w, left: h, outLim: window + 9000}
	d.part = d.newPart()
	d.crew.start(maxLists, 4*listPad)
	return file, d, head
}

// TestBlocksAheadAreUsed counts the blocks that were read before their turn. A search
// that starts at a wrong block costs one new start, and no wrong pixel.
func TestBlocksAheadAreUsed(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		file, d, h := blockFile(t, 1300)
		want, err := png.Decode(bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		if wrong {
			r, b := &reader{chunks: h.idat}, &block{list: make([]byte, 4*listPad)}
			d.crew.next.bit, d.crew.going = 16, true
			if !d.crew.claim(r, b) || !d.crew.going {
				t.Fatal("the first block has no end")
			}
		}
		if !d.decodeMore(h, 4) || !reflect.DeepEqual(d.rows.img, want) {
			t.Fatalf("search from a wrong block: %v: the image is not the one of image/png", wrong)
		}
		if d.crew.score <= trust {
			t.Errorf("search from a wrong block: %v: the score is %d, want more than %d", wrong, d.crew.score, trust)
		}
	}
}

// TestSearchGivesUp reads a picture in stored blocks, where no block can be read ahead.
func TestSearchGivesUp(t *testing.T) {
	raw := make([]byte, 200*3000)
	file := pngFile(grey, 199, 3000, zlibStream(deflated(raw, 0), raw), 1<<16)
	h, _ := parse(file)
	d := &decoder{reader: &reader{chunks: h.idat}, size: 200, left: 3000, outLim: window + 9000}
	d.part = d.newPart()
	d.crew.start(maxLists, 4*listPad)
	if !d.decodeMore(h, 4) || d.crew.score > 0 {
		t.Errorf("the score is %d after stored blocks only, want 0 or less", d.crew.score)
	}
}

// TestDecodeReadsDynamicBlocks compares pictures with blocks of many sizes with
// image/png. Then it turns bits over, and the checksum is the one of the wrong data.
func TestDecodeReadsDynamicBlocks(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	for _, counts := range [][]int{{1300}, {20}, {5000, 1200, 1200}, {1200, 1100, 1300, 300}, {1 << 20}} {
		file, _, _ := blockFile(t, counts...)
		if fast, std := sameAsPNG(t, file); !fast || !std {
			t.Errorf("blocks of %d symbols: Decode takes the file: %v, image/png: %v", counts, fast, std)
		}
	}
	raw := rawRows(r, 200, 100, 5)
	stream := dynamicBlocks(raw, 1300, 1200)
	for range 60 {
		b := bytes.Clone(stream)
		b[r.IntN(len(b))] ^= 1 << r.IntN(8)
		file := wrap(b, grey, 199, 0)
		if fast, std := sameAsPNG(t, file); fast != std {
			t.Fatalf("Decode takes the file: %v, image/png: %v", fast, std)
		}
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
	const w, h, size, blocks = 9, 1400, 1 + 3*9, 10
	raw := rawRows(rand.New(rand.NewPCG(7, 8)), size, h, 5)
	deflate := func(raw []byte, level int) []byte {
		if level == blocks {
			return dynamicBlocks(raw, 900)
		}
		return deflated(raw, level)
	}
	file := func(raw []byte, level int) []byte {
		return pngFile(rgb, w, h, zlibStream(deflate(raw, level), raw), 1<<16)
	}
	filter := func(row int) []byte {
		b := bytes.Clone(raw)
		b[row*size] = 5
		return b
	}
	for _, level := range []int{0, 6, blocks} {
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
			"checksum":               pngFile(rgb, w, h, zlibStream(deflate(raw, level), raw[1:]), 1<<16),
		}
		synctest.Test(t, func(t *testing.T) {
			for part := uint(size); part <= 2*size; part += 7 {
				for threads := 2; threads <= maxThreads; threads += 2 {
					if got, ok := decode(good, threads, part); !ok || !reflect.DeepEqual(got, want) {
						t.Fatalf("level %d, part of %d: %d threads take the file: %v, or the images differ", level, part, threads, ok)
					}
					for name, file := range bad {
						if _, ok := decode(file, threads, part); ok {
							t.Fatalf("level %d, part of %d: %d threads take a file with a fault: %s", level, part, threads, name)
						}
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

// TestSmallChunksNeedNoHelpers looks for the lists and readers of the helpers. For a
// file with IDAT chunks of 100 bytes they only read the same chunks many times.
func TestSmallChunksNeedNoHelpers(t *testing.T) {
	raw := rawRows(rand.New(rand.NewPCG(3, 3)), 1+4*1000, 700, 1)
	for cut, want := range map[int]bool{100: false, 8 << 10: true} {
		file := pngFile(rgba, 1000, 700, zlibStream(deflated(raw, 6), raw), cut)
		var at [3]runtime.MemStats
		for i := range 2 {
			runtime.ReadMemStats(&at[i])
			if _, ok := decode(file, 2+2*i, maxBatch); !ok {
				t.Fatal("decode refuses the file")
			}
		}
		runtime.ReadMemStats(&at[2])
		two, four := at[1].TotalAlloc-at[0].TotalAlloc, at[2].TotalAlloc-at[1].TotalAlloc
		if got := four > two+64<<10; got != want {
			t.Errorf("chunks of %d bytes: %d bytes of memory with four threads, %d with two", cut, four, two)
		}
	}
}
