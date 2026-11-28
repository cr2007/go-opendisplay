package imaging

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
)

// Partial update NACK error codes, as the firmware sends them.
const (
	ErrEtagMismatch       = 0x01
	ErrMixedData          = 0x02
	ErrRectOOB            = 0x03
	ErrRectAlign          = 0x04
	ErrPartialFlags       = 0x05
	ErrPartialStream      = 0x06
	ErrPartialUnsupported = 0x07

	NackPrefix            = 0xFF
	PartialFlagCompressed = 0x01 // bit 0 of the 0x76 flags: the stream is zlib data
)

// PartialUpdateSupport is the display.partial_update_support config value.
type PartialUpdateSupport int

// PartialUpdateSupport values.
const (
	PartialNone      PartialUpdateSupport = 0
	PartialRegions   PartialUpdateSupport = 1
	PartialFullFrame PartialUpdateSupport = 2 // the stream must cover the whole panel
)

// ParseNack returns the opcode and error code of a {0xFF, op, err, 0x00} NACK.
func ParseNack(resp []byte) (opcode, code byte, ok bool) {
	if len(resp) == 4 && resp[0] == NackPrefix && resp[3] == 0 {
		return resp[1], resp[2], true
	}
	return 0, 0, false
}

// BoundingRect returns the changed pixels of two same-size frames as
// [x0, x1) x [y0, y1), relative to the frame origin. ok is false when the
// frames are identical or differ in size.
func BoundingRect(old, new *image.Paletted) (r image.Rectangle, ok bool) {
	w, h := new.Rect.Dx(), new.Rect.Dy()
	if old.Rect.Size() != new.Rect.Size() {
		return image.Rectangle{}, false
	}
	r = image.Rectangle{Min: image.Pt(w, h)} // image.Rect would swap an empty start box
	for y := 0; y < h; y++ {
		o := old.Pix[old.PixOffset(old.Rect.Min.X, old.Rect.Min.Y+y):][:w]
		n := new.Pix[new.PixOffset(new.Rect.Min.X, new.Rect.Min.Y+y):][:w]
		for x := range n {
			if o[x] != n[x] {
				r.Min.X, r.Min.Y = min(r.Min.X, x), min(r.Min.Y, y)
				r.Max.X, r.Max.Y = max(r.Max.X, x+1), max(r.Max.Y, y+1)
			}
		}
	}
	return r, r.Min.X < r.Max.X
}

// AlignRect widens r horizontally to the packed-byte grid. ok is false when
// the aligned rectangle does not fit in displayWidth.
func AlignRect(r image.Rectangle, displayWidth, pixelsPerByte int) (image.Rectangle, bool) {
	x0 := r.Min.X - r.Min.X%pixelsPerByte
	x1 := r.Max.X + (pixelsPerByte-r.Max.X%pixelsPerByte)%pixelsPerByte
	if x1 > displayWidth {
		return image.Rectangle{}, false
	}
	return image.Rect(x0, r.Min.Y, x1, r.Max.Y), true
}

// PartialResult says how ComputePartialRegion wants the upload done.
type PartialResult int

// PartialResult values.
const (
	PartialFallbackFull PartialResult = iota // send a full frame
	PartialNoChange                          // nothing changed
	PartialRegion                            // send the returned rectangle
)

// ComputePartialRegion is the pure part of compute_partial_region. It
// compares p with the frame in state.
func ComputePartialRegion(p *image.Paletted, state *PartialState,
	support PartialUpdateSupport, scheme ColorScheme) (image.Rectangle, PartialResult) {
	width, height := p.Rect.Dx(), p.Rect.Dy()
	// Firmware allows partial refresh only for MONO, with 8-pixel x alignment.
	if support == PartialNone || scheme != SchemeMono {
		return image.Rectangle{}, PartialFallbackFull
	}
	if state.Etag == 0 || state.lastImage == nil || int(state.width) != width || int(state.height) != height ||
		len(state.lastImage) != width*height {
		return image.Rectangle{}, PartialFallbackFull
	}
	last := &image.Paletted{Pix: state.lastImage, Stride: width, Rect: image.Rect(0, 0, width, height)}
	bbox, changed := BoundingRect(last, p)
	if !changed {
		return image.Rectangle{}, PartialNoChange
	}
	if support == PartialFullFrame {
		if width%8 != 0 {
			return image.Rectangle{}, PartialFallbackFull
		}
		return image.Rect(0, 0, width, height), PartialRegion
	}
	r, ok := AlignRect(bbox, width, 8)
	if !ok {
		return image.Rectangle{}, PartialFallbackFull
	}
	return r, PartialRegion
}

// EncodeSegmentWire packs rectangle r of p for the partial stream. Unlike the
// full-frame encoders, it packs flat across rows with no row padding.
func EncodeSegmentWire(p *image.Paletted, r image.Rectangle, scheme ColorScheme) ([]byte, error) {
	sub, ok := p.SubImage(r).(*image.Paletted)
	if !ok || sub.Rect != r {
		return nil, fmt.Errorf("imaging: segment %v is outside the image", r)
	}
	var flat []byte
	rows(sub, func(row []uint8) { flat = append(flat, row...) })
	var ppb int
	var val func(v uint8) uint8
	switch scheme {
	case SchemeMono:
		ppb, val = 8, func(v uint8) uint8 { return uint8(btoi(v > 0)) }
	case SchemeBWRY, SchemeGray4:
		ppb, val = 4, func(v uint8) uint8 { return v & 3 }
	case SchemeBWGBRY:
		ppb, val = 2, func(v uint8) uint8 { return bwgbryLUT[v&0x0F] }
	case SchemeGray16:
		ppb, val = 2, func(v uint8) uint8 { return v & 0x0F }
	default:
		return EncodeImage(sub, scheme)
	}
	bits := 8 / ppb
	out := make([]byte, (len(flat)+ppb-1)/ppb)
	for i, v := range flat {
		out[i/ppb] |= val(v) << (8 - bits*(i%ppb+1))
	}
	return out, nil
}

// GenerateEtag returns a random non-zero 32-bit etag.
func GenerateEtag() uint32 {
	var b [4]byte
	for {
		_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
		if v := binary.BigEndian.Uint32(b[:]); v != 0 {
			return v
		}
	}
}

// PartialState is the caller-owned record of the frame the device shows.
// Etag is the etag of that frame; 0 means unknown. Persist the state with
// MarshalBinary and UnmarshalBinary.
type PartialState struct {
	Etag          uint32
	lastImage     []byte // one palette index per pixel, row by row
	width, height uint32
	bytesPerPixel uint32
	// Partials counts the partial refreshes since the last full one.
	Partials uint32
}

var (
	partialMagic = []byte("PDST")
	// countMagic starts a trailer after the image with Partials. Python
	// from_bytes reads only up to the image, so it ignores the trailer.
	countMagic = []byte("NPRT")
)

const (
	partialVersion    = 1
	partialHeaderSize = 21
)

// Commit records p as the frame the device now shows under etag. It
// stores a copy of the pixels.
func (s *PartialState) Commit(etag uint32, p *image.Paletted) {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	pix := make([]byte, 0, w*h)
	rows(p, func(row []uint8) { pix = append(pix, row...) })
	*s = PartialState{Etag: etag, lastImage: pix, width: uint32(w), height: uint32(h), bytesPerPixel: 1}
}

// Last returns the frame in s as palette indices, or nil when s has none.
func (s *PartialState) Last() *image.Paletted {
	w, h := int(s.width), int(s.height)
	if s.lastImage == nil || len(s.lastImage) != w*h {
		return nil
	}
	return &image.Paletted{Pix: s.lastImage, Stride: w, Rect: image.Rect(0, 0, w, h)}
}

// Invalidate forgets the frame, so the next upload is a full one.
func (s *PartialState) Invalidate() {
	s.Etag, s.lastImage = 0, nil
}

// MarshalBinary uses the py-opendisplay format: "PDST", version, etag,
// width, height, bpp (all big endian), then a length-prefixed image.
func (s *PartialState) MarshalBinary() ([]byte, error) {
	out := append([]byte(nil), partialMagic...)
	out = append(out, partialVersion)
	for _, v := range []uint32{s.Etag, s.width, s.height, s.bytesPerPixel, uint32(len(s.lastImage))} {
		out = binary.BigEndian.AppendUint32(out, v)
	}
	out = append(out, s.lastImage...)
	if s.Partials == 0 { // the same bytes as Python to_bytes
		return out, nil
	}
	return binary.BigEndian.AppendUint32(append(out, countMagic...), s.Partials), nil
}

// UnmarshalBinary reads data written by MarshalBinary or by Python to_bytes.
func (s *PartialState) UnmarshalBinary(data []byte) error {
	if len(data) < partialHeaderSize+4 {
		return fmt.Errorf("imaging: partial state too short: %d bytes", len(data))
	}
	if !bytes.Equal(data[:4], partialMagic) {
		return errors.New("imaging: partial state magic mismatch")
	}
	if data[4] != partialVersion {
		return fmt.Errorf("imaging: partial state version %d unsupported", data[4])
	}
	u := func(off int) uint32 { return binary.BigEndian.Uint32(data[off:]) }
	n := u(partialHeaderSize)
	if uint64(len(data)) < uint64(partialHeaderSize+4)+uint64(n) {
		return errors.New("imaging: partial state image truncated")
	}
	*s = PartialState{Etag: u(5), width: u(9), height: u(13), bytesPerPixel: u(17)}
	end := partialHeaderSize + 4 + int(n)
	if n > 0 {
		s.lastImage = append([]byte(nil), data[partialHeaderSize+4:end]...)
	}
	if t := data[end:]; len(t) >= 8 && bytes.Equal(t[:4], countMagic) {
		s.Partials = binary.BigEndian.Uint32(t[4:])
	}
	return nil
}
