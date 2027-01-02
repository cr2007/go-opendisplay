// Package fastpng reads the common kinds of PNG file with less work than
// image/png. It gives up on all others.
package fastpng

import (
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"runtime"
)

const (
	grey     = 0
	rgb      = 2
	paletted = 3
	rgba     = 6

	maxSide   = 65535
	maxPixels = 64 << 20
	maxRatio  = 1032
)

type header struct {
	width, height int
	kind          byte
	palette       color.Palette
	alpha         bool
	idat          [][]byte
}

// Decode gives the image in a whole PNG file, equal to the image of image/png.
// It gives false for a damaged file and for a kind that it does not read.
func Decode(file []byte) (image.Image, bool) {
	return decode(file, min(maxThreads, runtime.GOMAXPROCS(0)), maxBatch)
}

// decode is Decode with the number of threads that it can use. Two or more make
// the rows of a large picture in parts of at most batch bytes or one row. More than two
// need 12 parts, and IDAT chunks of 1/192 of a part (1 KB) on average.
func decode(file []byte, threads int, batch uint) (image.Image, bool) {
	h, ok := parse(file)
	if !ok {
		return nil, false
	}
	stored := 0
	for _, c := range h.idat {
		stored += len(c)
	}
	size := 1 + h.width*h.channels()
	raw := int64(h.height) * int64(size)
	if raw > int64(stored)*maxRatio {
		return nil, false
	}
	d := &decoder{reader: &reader{chunks: h.idat}, size: uint(size), left: uint(h.height)}
	helpersPay := raw > 12*int64(batch) && uint(stored) >= batch/192*uint(len(h.idat))
	if threads > 2 && helpersPay {
		d.crew.start(int(min(maxLists, raw/(2*int64(batch)))), max(2*listPad, batch/2))
	} else {
		threads = min(threads, 2)
	}
	batch = max(d.size, min(batch, max(minBatch, uint(raw/16))))
	d.outLim = min(window+batch, uint(raw))
	d.part = d.newPart()
	if threads > 1 && raw > 2*int64(batch) {
		ok = d.decodeMore(h, threads)
	} else {
		d.rows = h.blank()
		ok = d.blocks()
	}
	if !ok || d.rows.sum != d.sum {
		return nil, false
	}
	if p, ok := d.rows.img.(*image.Paletted); ok {
		p.Palette = longer(p.Palette, p.Pix)
	}
	return d.rows.img, true
}

// channels gives the bytes of a pixel in the file.
func (h *header) channels() int {
	switch h.kind {
	case rgb:
		return 3
	case rgba:
		return 4
	}
	return 1
}

// blank gives the rows of an empty image of the type that image/png uses.
func (h *header) blank() rows {
	r := image.Rect(0, 0, h.width, h.height)
	s := rows{height: h.height, channels: h.channels(), size: 1 + h.width*h.channels(), sum: 1}
	switch h.kind {
	case rgb:
		m := image.NewRGBA(r)
		s.img, s.pix, s.stride, s.alpha = m, m.Pix, m.Stride, 0xff<<24
	case rgba:
		m := image.NewNRGBA(r)
		s.img, s.pix, s.stride = m, m.Pix, m.Stride
	case paletted:
		m := image.NewPaletted(r, h.palette)
		s.img, s.pix, s.stride = m, m.Pix, m.Stride
	default:
		m := image.NewGray(r)
		s.img, s.pix, s.stride = m, m.Pix, m.Stride
	}
	s.up = make([]byte, s.stride)
	for i := 3; i < s.stride && h.kind == rgb; i += pixel {
		s.up[i] = 0xff
	}
	return s
}

// longer makes p longer when a pixel uses an entry after its end, as image/png
// does.
func longer(p color.Palette, pix []byte) color.Palette {
	if len(p) == cap(p) {
		return p
	}
	last := byte(0)
	for _, v := range pix {
		last = max(last, v)
	}
	return p[:max(len(p), int(last)+1)]
}

// parse reads the chunks of file and checks their CRC-32 and their order.
func parse(file []byte) (*header, bool) {
	const signature = "\x89PNG\r\n\x1a\n"
	if len(file) < len(signature) || string(file[:len(signature)]) != signature {
		return nil, false
	}
	name, data, file, ok := chunk(file[len(signature):])
	if !ok || name != "IHDR" {
		return nil, false
	}
	h, ok := parseHeader(data)
	for last := name; ok; last = name {
		name, data, file, ok = chunk(file)
		if name == "IEND" {
			return h, ok && len(data) == 0 && len(h.idat) > 0
		}
		ok = ok && h.add(name, last, data)
	}
	return nil, false
}

// chunk gives the name and the data of the first chunk of file, and the bytes
// after it. It gives false for a cut chunk or a wrong CRC-32.
func chunk(file []byte) (name string, data, rest []byte, ok bool) {
	const frame = 12
	if len(file) < frame {
		return "", nil, nil, false
	}
	n := binary.BigEndian.Uint32(file)
	if uint64(n) > uint64(len(file)-frame) {
		return "", nil, nil, false
	}
	end := 8 + int(n)
	sum := binary.BigEndian.Uint32(file[end:])
	return string(file[4:8]), file[8:end], file[end+4:], sum == crc32.ChecksumIEEE(file[4:end])
}

// parseHeader reads the data of IHDR. It takes 8 bits for each channel and no
// interlace.
func parseHeader(data []byte) (*header, bool) {
	common := len(data) == 13 && data[8] == 8 && string(data[10:]) == "\x00\x00\x00"
	if !common {
		return nil, false
	}
	w, h, kind := binary.BigEndian.Uint32(data), binary.BigEndian.Uint32(data[4:]), data[9]
	usual := min(w, h) > 0 && max(w, h) <= maxSide && uint64(w)*uint64(h) <= maxPixels
	if !usual {
		return nil, false
	}
	switch kind {
	case grey, rgb, paletted, rgba:
		return &header{width: int(w), height: int(h), kind: kind}, true
	}
	return nil, false
}

// add keeps the data of one chunk between IHDR and IEND. It gives false for a
// chunk that is out of order or that changes how the pixels look.
func (h *header) add(name, last string, data []byte) bool {
	switch name {
	case "IDAT":
		missing := h.kind == paletted && h.palette == nil
		apart := len(h.idat) > 0 && last != "IDAT"
		h.idat = append(h.idat, data)
		return !missing && !apart
	case "PLTE":
		extra := h.kind != paletted || h.palette != nil
		return !extra && h.setPalette(data)
	case "tRNS":
		extra := h.palette == nil || h.alpha || len(h.idat) > 0
		return !extra && h.setAlpha(data)
	}
	return name != "IHDR"
}

// setPalette reads PLTE. The palette has room for 256 entries: the ones after
// the end are black.
func (h *header) setPalette(data []byte) bool {
	n := len(data) / 3
	whole := len(data)%3 == 0 && n > 0 && n <= 256
	if !whole {
		return false
	}
	h.palette = make(color.Palette, 256)
	for i := range h.palette {
		c := color.RGBA{A: 0xff}
		if i < n {
			c.R, c.G, c.B = data[3*i], data[3*i+1], data[3*i+2]
		}
		h.palette[i] = c
	}
	h.palette = h.palette[:n]
	return true
}

// setAlpha reads tRNS of a palette image.
func (h *header) setAlpha(data []byte) bool {
	if len(data) > 256 {
		return false
	}
	h.alpha = true
	h.palette = h.palette[:max(len(h.palette), len(data))]
	for i, a := range data {
		c := h.palette[i].(color.RGBA)
		h.palette[i] = color.NRGBA{c.R, c.G, c.B, a}
	}
	return true
}
