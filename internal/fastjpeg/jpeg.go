// Package fastjpeg reads the usual JPEG files faster than image/jpeg, with the
// same samples.
package fastjpeg

import (
	"bytes"
	"encoding/binary"
	"image"
	"runtime"
)

const (
	sof0  = 0xc0
	dht   = 0xc4
	rst0  = 0xd0
	soi   = 0xd8
	eoi   = 0xd9
	sos   = 0xda
	dqt   = 0xdb
	dri   = 0xdd
	app0  = 0xe0
	app14 = 0xee
	app15 = 0xef
	com   = 0xfe

	maxBlocks = 1 << 24
	maxBytes  = 1 << 27
)

type component struct {
	id, hv byte
	h, v   int
	tq     byte
	scale  [128]uint32
	dc, ac *table
	pairs  *acLookup
	pred   int32
	pix    []byte
	stride int
}

type decoder struct {
	w, h    int
	comps   []component
	quants  [4][64]byte
	tables  [4]table
	restart int
	rgb     bool

	threads, partBlocks int
}

// Decode gives the picture that image/jpeg gives for file. It takes baseline files of
// 8 bits: grey, 4:2:0, 4:2:2 and 4:4:4. It reports false for other files and for each
// fault: the caller then uses image/jpeg. It uses 4 threads at most. It allocates 280
// bytes at most for each byte of file, and 2 MB.
func Decode(file []byte) (image.Image, bool) {
	return decode(file, min(runtime.GOMAXPROCS(0), maxThreads), partBlocks)
}

// decode gives the picture with the given threads at most, and with parts of the given
// count of blocks.
func decode(file []byte, threads, partBlocks int) (image.Image, bool) {
	if !bytes.HasPrefix(file, []byte{0xff, soi}) {
		return nil, false
	}
	d := &decoder{threads: threads, partBlocks: partBlocks}
	for file = file[2:]; len(file) >= 4 && file[0] == 0xff; {
		marker, n := file[1], 2+int(binary.BigEndian.Uint16(file[2:]))
		if n < 4 || n > len(file) {
			return nil, false
		}
		body := file[4:n]
		file = file[n:]
		if marker == sos {
			if !d.scanHeader(body) {
				return nil, false
			}
			return d.scan(file)
		}
		if !d.segment(marker, body) {
			return nil, false
		}
	}
	return nil, false
}

// segment reads one segment before the scan.
func (d *decoder) segment(marker byte, body []byte) bool {
	switch marker {
	case sof0:
		return d.frame(body)
	case dht:
		return d.huffman(body)
	case dqt:
		return d.quantization(body)
	case dri:
		if len(body) != 2 {
			return false
		}
		d.restart = int(binary.BigEndian.Uint16(body))
		return true
	case app14:
		if len(body) >= 12 && string(body[:5]) == "Adobe" {
			d.rgb = body[11] == 0
		}
		return true
	}
	return app0 <= marker && marker <= app15 || marker == com
}

// frame reads the size and the components.
func (d *decoder) frame(body []byte) bool {
	firstOf8Bits := d.comps == nil && len(body) >= 6 && body[0] == 8
	if !firstOf8Bits {
		return false
	}
	d.h, d.w = int(binary.BigEndian.Uint16(body[1:])), int(binary.BigEndian.Uint16(body[3:]))
	n := int(body[5])
	knownCount := n == 1 || n == 3
	if !knownCount || len(body) != 6+3*n {
		return false
	}
	d.comps = make([]component, n)
	for i := range d.comps {
		spec := body[6+3*i:][:3]
		if spec[2] > 3 {
			return false
		}
		d.comps[i] = component{id: spec[0], hv: spec[1], h: 1, v: 1, tq: spec[2]}
	}
	return d.w > 0 && d.h > 0 && d.layout()
}

// layout sets the sampling of the components. It reports false for a layout that
// this package does not read.
func (d *decoder) layout() bool {
	y := &d.comps[0]
	usualLuma := y.hv == 0x11 || y.hv == 0x21 || y.hv == 0x22
	if !usualLuma || len(d.comps) == 1 {
		return usualLuma
	}
	y.h, y.v = int(y.hv>>4), int(y.hv&15)
	cb, cr := &d.comps[1], &d.comps[2]
	if cb.hv != 0x11 || cr.hv != 0x11 {
		return false
	}
	ids := string([]byte{y.id, cb.id, cr.id})
	repeated := y.id == cb.id || y.id == cr.id || cb.id == cr.id
	return !repeated && ids != "RGB"
}

// quantization reads tables of 8 bits.
func (d *decoder) quantization(body []byte) bool {
	for ; len(body) >= 65 && body[0] <= 3; body = body[65:] {
		copy(d.quants[body[0]][:], body[1:])
	}
	return len(body) == 0
}

// huffman reads the tables 0 and 1 of each class.
func (d *decoder) huffman(body []byte) bool {
	for len(body) >= 17 && body[0]&^0x11 == 0 {
		n := 0
		for _, c := range body[1:17] {
			n += int(c)
		}
		complete := 0 < n && n <= 256 && 17+n <= len(body)
		if !complete || !d.tables[body[0]>>3|body[0]&1].build(body[1:17], body[17:17+n], body[0]>>4 == 0) {
			return false
		}
		body = body[17+n:]
	}
	return len(body) == 0
}

// scanHeader takes only one scan with all components in their order.
func (d *decoder) scanHeader(body []byte) bool {
	n := len(d.comps)
	allComponents := n > 0 && len(body) == 4+2*n && int(body[0]) == n
	if !allComponents {
		return false
	}
	for i := range d.comps {
		id, t := body[1+2*i], body[2+2*i]
		if id != d.comps[i].id || t&^0x11 != 0 {
			return false
		}
		c := &d.comps[i]
		c.dc, c.ac = &d.tables[t>>4], &d.tables[2|t&1]
		if c.dc.lut == nil || c.ac.lut == nil {
			return false
		}
		for k, q := range d.quants[c.tq] {
			c.scale[k+1] = uint32(q)<<8 | uint32(place[k+1])
		}
	}
	return n == 1 || !d.rgb
}

// picture makes the image, with full blocks at the right and bottom edges.
func (d *decoder) picture(cols, rows int) image.Image {
	y, size := &d.comps[0], image.Rect(0, 0, d.w, d.h)
	full := image.Rect(0, 0, 8*y.h*cols, 8*y.v*rows)
	if len(d.comps) == 1 {
		m := image.NewGray(full).SubImage(size).(*image.Gray)
		y.pix, y.stride = m.Pix, m.Stride
		return m
	}
	ratio := image.YCbCrSubsampleRatio444
	switch y.hv {
	case 0x21:
		ratio = image.YCbCrSubsampleRatio422
	case 0x22:
		ratio = image.YCbCrSubsampleRatio420
	}
	m := image.NewYCbCr(full, ratio).SubImage(size).(*image.YCbCr)
	y.pix, y.stride = m.Y, m.YStride
	d.comps[1].pix, d.comps[1].stride = m.Cb, m.CStride
	d.comps[2].pix, d.comps[2].stride = m.Cr, m.CStride
	return m
}
