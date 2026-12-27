package imaging

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
)

// PartialUpdateSupport is the display.partial_update_support config value.
type PartialUpdateSupport int

// PartialUpdateSupport values.
const (
	PartialNone      PartialUpdateSupport = 0
	PartialRegions   PartialUpdateSupport = 1
	PartialFullFrame PartialUpdateSupport = 2 // the stream must cover the whole panel
)

// BoundingRect returns the changed pixels of two same-size frames as
// [x0, x1) x [y0, y1), relative to the frame origin. ok is false when the
// frames are identical or differ in size.
func BoundingRect(old, new *image.Paletted) (r image.Rectangle, ok bool) {
	r = image.Rectangle{Min: image.Pt(new.Rect.Dx(), new.Rect.Dy())}
	sameSize := changedRows(old, new, func(y int, o, n []uint8) {
		x0, x1 := 0, len(n)
		for o[x0] == n[x0] {
			x0++
		}
		for o[x1-1] == n[x1-1] {
			x1--
		}
		r.Min.X, r.Min.Y = min(r.Min.X, x0), min(r.Min.Y, y)
		r.Max.X, r.Max.Y = max(r.Max.X, x1), y+1
	})
	if !sameSize {
		return image.Rectangle{}, false
	}
	return r, r.Min.X < r.Max.X
}

// ChangedShare gives the share of the pixels of new whose index differs in
// old. It is 1 when old is nil or has another size; the origins can differ.
func ChangedShare(old, new *image.Paletted) float64 {
	n := 0
	sameSize := old != nil && changedRows(old, new, func(_ int, o, b []uint8) {
		for x := range b {
			if o[x] != b[x] {
				n++
			}
		}
	})
	if !sameSize {
		return 1
	}
	return float64(n) / (float64(new.Rect.Dx()) * float64(new.Rect.Dy()))
}

// changedRows calls f with the index and the two rows of each row that
// differs in old and new. It returns false when the sizes differ.
func changedRows(old, new *image.Paletted, f func(y int, o, n []uint8)) bool {
	if old.Rect.Size() != new.Rect.Size() {
		return false
	}
	w := new.Rect.Dx()
	for y := range new.Rect.Dy() {
		o := old.Pix[old.PixOffset(old.Rect.Min.X, old.Rect.Min.Y+y):][:w]
		n := new.Pix[new.PixOffset(new.Rect.Min.X, new.Rect.Min.Y+y):][:w]
		if !bytes.Equal(o, n) {
			f(y, o, n)
		}
	}
	return true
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
	if support == PartialNone || scheme != SchemeMono {
		return image.Rectangle{}, PartialFallbackFull
	}
	noMatchingLastImage := state.Etag == 0 || state.lastImage == nil ||
		int(state.width) != width || int(state.height) != height || len(state.lastImage) != width*height
	if noMatchingLastImage {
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

// EncodeSegmentWire packs rectangle r of p, relative to the frame origin as
// [BoundingRect] gives it, for the partial stream. Mono, BWRY, Gray4, BWGBRY
// and Gray16 pack flat across rows with no row padding. The other schemes use
// [EncodeImage].
func EncodeSegmentWire(p *image.Paletted, r image.Rectangle, scheme ColorScheme) ([]byte, error) {
	abs := r.Add(p.Rect.Min)
	sub := p.SubImage(abs).(*image.Paletted)
	if sub.Rect != abs {
		return nil, fmt.Errorf("imaging: segment %v is outside the image", r)
	}
	// Step 1: Map each palette index to its code.
	var bpp uint
	var val func(v uint8) uint8
	switch scheme {
	case SchemeMono:
		bpp, val = 1, func(v uint8) uint8 { return uint8(btoi(v > 0)) }
	case SchemeBWRY, SchemeGray4:
		bpp, val = 2, func(v uint8) uint8 { return v & 3 }
	case SchemeBWGBRY:
		bpp, val = 4, func(v uint8) uint8 { return bwgbryLUT[v&0x0F] }
	case SchemeGray16:
		bpp, val = 4, func(v uint8) uint8 { return v & 0x0F }
	default:
		return EncodeImage(sub, scheme)
	}
	var code [256]uint8
	for v := range code {
		code[v] = val(uint8(v))
	}
	// Step 2: Pack the codes flat across rows, MSB first.
	ppb := 8 / bpp
	out := make([]byte, 0, (int64(r.Dx())*int64(r.Dy())+int64(ppb)-1)/int64(ppb))
	var acc, n uint
	for y := sub.Rect.Min.Y; y < sub.Rect.Max.Y; y++ {
		for _, v := range sub.Pix[sub.PixOffset(sub.Rect.Min.X, y):][:sub.Rect.Dx()] {
			acc, n = acc<<(bpp&7)|uint(code[v]), n+1
			if n == ppb {
				out, acc, n = append(out, byte(acc)), 0, 0
			}
		}
	}
	if n > 0 {
		out = append(out, byte(acc<<((bpp*(ppb-n))&7)))
	}
	return out, nil
}

// GenerateEtag returns a random non-zero 32-bit etag.
func GenerateEtag() uint32 {
	var b [4]byte
	for {
		_, _ = rand.Read(b[:])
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
	lastImage     []byte
	width, height uint32
	bytesPerPixel uint32
	// Partials counts the partial refreshes since the last full one.
	Partials uint32
}

var (
	partialMagic = []byte("PDST")
	countMagic   = []byte("NPRT")
)

const (
	partialVersion    = 1
	partialKeyVersion = 2
	partialHeaderSize = 21
)

// Commit records p as the frame the device now shows under etag. It
// copies the pixels into the buffer of the last frame when it fits.
func (s *PartialState) Commit(etag uint32, p *image.Paletted) {
	w, h := p.Rect.Dx(), p.Rect.Dy()
	pix := s.lastImage[:0]
	if cap(pix) < w*h {
		pix = make([]byte, 0, w*h)
	}
	rows(p, func(row []uint8) { pix = append(pix, row...) })
	*s = PartialState{Etag: etag, lastImage: pix, width: uint32(w), height: uint32(h), bytesPerPixel: 1}
}

// Last returns the frame in s as palette indices, or nil when s has none.
// The frame shares the memory of s: the next Commit overwrites it.
func (s *PartialState) Last() *image.Paletted {
	hasFrame := s.lastImage != nil && s.width > 0 && s.height > 0
	sizeMatches := uint64(s.width)*uint64(s.height) == uint64(len(s.lastImage))
	if !hasFrame || !sizeMatches {
		return nil
	}
	w, h := int(s.width), int(s.height)
	return &image.Paletted{Pix: s.lastImage, Stride: w, Rect: image.Rect(0, 0, w, h)}
}

// Invalidate forgets the frame, so the next upload is a full one.
func (s *PartialState) Invalidate() {
	s.Etag, s.lastImage = 0, nil
}

// MarshalBinary uses the py-opendisplay format: "PDST", version, etag,
// width, height, bpp (all big endian), then a length-prefixed image. When
// Partials is above 0, "NPRT" and the count follow.
func (s *PartialState) MarshalBinary() ([]byte, error) {
	out := append([]byte(nil), partialMagic...)
	out = append(out, partialVersion)
	for _, v := range []uint32{s.Etag, s.width, s.height, s.bytesPerPixel, uint32(len(s.lastImage))} {
		out = binary.BigEndian.AppendUint32(out, v)
	}
	out = append(out, s.lastImage...)
	if s.Partials == 0 {
		return out, nil
	}
	return binary.BigEndian.AppendUint32(append(out, countMagic...), s.Partials), nil
}

// UnmarshalBinary reads data written by MarshalBinary or by Python to_bytes. A
// frame that Python wrote in drive mode gives an empty state.
func (s *PartialState) UnmarshalBinary(data []byte) error {
	if len(data) < partialHeaderSize+4 {
		return fmt.Errorf("imaging: partial state too short: %d bytes", len(data))
	}
	if !bytes.Equal(data[:4], partialMagic) {
		return errors.New("imaging: partial state magic mismatch")
	}
	if data[4] != partialVersion && data[4] != partialKeyVersion {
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
	if data[4] == partialKeyVersion {
		return s.readFrameKey(data[end:])
	}
	if t := data[end:]; len(t) >= 8 && bytes.Equal(t[:4], countMagic) {
		s.Partials = binary.BigEndian.Uint32(t[4:])
	}
	return nil
}

// readFrameKey reads the frame key at the start of t. A key that is not empty
// names a frame that is not a palette image, so it clears the state.
func (s *PartialState) readFrameKey(t []byte) error {
	if len(t) < 2 || len(t) < 2+int(binary.BigEndian.Uint16(t)) {
		*s = PartialState{}
		return errors.New("imaging: partial state frame key truncated")
	}
	if binary.BigEndian.Uint16(t) > 0 {
		*s = PartialState{}
	}
	return nil
}
