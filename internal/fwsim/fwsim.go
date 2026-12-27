// Package fwsim holds firmware rules that the fake displays share. The rules
// come from firmware 2.27.1 (src/display_service.cpp, src/communication.cpp).
package fwsim

import (
	"encoding/binary"
	"slices"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

// PipeStartACK gives the 0x80 START reply: the limits of the display and the
// flags, bit 0 for selective repeat and bit 1 for an accepted partial START.
func PipeStartACK(maxW, maxN byte, maxFrame uint16, selective, partial bool) []byte {
	var flags byte
	if selective {
		flags |= 0x01
	}
	if partial {
		flags |= protocol.PipeFlagPartial
	}
	return append(binary.LittleEndian.AppendUint16([]byte{0x00, 0x80, protocol.PipeVersion, maxW, maxN}, maxFrame), flags)
}

// EndEtag gives the etag on the display after an END with the tail end
// [refresh][etag:4 BE]. A good refresh keeps the etag of the END, or none when
// it is absent or 0. A failed refresh clears the etag only when the END has one.
func EndEtag(old, end []byte, refreshOK bool) []byte {
	has := len(end) >= 5
	switch {
	case has && refreshOK && binary.BigEndian.Uint32(end[1:]) != 0:
		return slices.Clone(end[1:5])
	case has || refreshOK:
		return nil
	}
	return old
}

// MaxChunk is the most data bytes in a pipe DATA frame that the display takes.
const MaxChunk = 248

// Codes of a pipe DATA NACK. Every such NACK ends the transfer.
const (
	DataNACKStream = 0x02 // the zlib stream failed
	DataNACKSize   = 0x03 // a frame or the stream is too big
	DataNACKWindow = 0x04 // a seq number is out of the window on both sides
)

// FirmwareVersion gives the 0x43 reply: the version, a fixed commit hash and the patch number.
func FirmwareVersion(major, minor, patch byte) []byte {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	return append(append([]byte{0x00, 0x43, major, minor, byte(len(sha))}, sha...), patch)
}

// MSD gives the 16-byte manufacturer data record of a 0x44 reply: the company
// ID 46 24 and 14 zero bytes, which give no battery value.
func MSD() []byte { return append([]byte{0x46, 0x24}, make([]byte, 14)...) }

// ACK gives the 4-byte ACK of a config, config chunk, config clear or buzzer
// command: [00 op 00 00].
func ACK(op uint16) []byte { return []byte{0x00, byte(op), 0x00, 0x00} }

// DataACK gives the pipe DATA ACK: [00 81][highest seq][mask:4 LE], where bit
// i of mask is set when the chunk i+1 below highest is on the display.
func DataACK(highest byte, mask uint32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, highest}, mask)
}

// DataNACK gives the 8-byte pipe DATA NACK: [FF 81][code][highest][mask:4 LE].
func DataNACK(code, highest byte, mask uint32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{0xFF, 0x81, code, highest}, mask)
}

// ConfigRead gives the reply frames to a config read: [00 40][chunk:2 LE]
// [total:2 LE on chunk 0] and the data, 100 bytes at most in each frame. A
// display with no config refuses the read: [FF 40 00 00].
func ConfigRead(cfg []byte) [][]byte {
	if len(cfg) == 0 {
		return [][]byte{{0xFF, 0x40, 0x00, 0x00}}
	}
	var frames [][]byte
	for n := 0; len(cfg) > 0; n++ {
		head := binary.LittleEndian.AppendUint16([]byte{0x00, 0x40}, uint16(n))
		if n == 0 {
			head = binary.LittleEndian.AppendUint16(head, uint16(len(cfg)))
		}
		k := min(len(cfg), 100-len(head))
		frames = append(frames, append(head, cfg[:k]...))
		cfg = cfg[k:]
	}
	return frames
}

// ConfigWrite joins the frames of a config write (0x41, then 0x42 chunks). The
// zero value has no open write.
type ConfigWrite struct {
	total, chunks int
	data          []byte
}

const maxConfigChunks = 20

// Add takes the body p of a 0x41 or 0x42 frame and gives the reply: the ACK, or a NACK for a chunk
// that no open write takes. saved is true when p ends the write: there the display saves cfg.
func (w *ConfigWrite) Add(op uint16, p []byte) (reply, cfg []byte, saved bool) {
	// Step 1: Start a write; a short one is complete.
	if op == protocol.CmdConfigWrite {
		*w = ConfigWrite{}
		if len(p) <= protocol.ConfigChunkSize {
			return ACK(op), slices.Clone(p), true
		}
		w.total, w.chunks, w.data = int(binary.LittleEndian.Uint16(p)), 1, slices.Clone(p[2:])
		return ACK(op), nil, false
	}
	// Step 2: Refuse a chunk that does not fit; that ends the write.
	notTaken := w.total == 0 || len(p) == 0 || len(p) > protocol.ConfigChunkSize || w.chunks >= maxConfigChunks
	if notTaken {
		*w = ConfigWrite{}
		return []byte{0xFF, byte(op), 0x00, 0x00}, nil, false
	}
	// Step 3: Take the chunk; the last one saves the config.
	w.chunks, w.data = w.chunks+1, append(w.data, p...)
	if len(w.data) < w.total {
		return ACK(op), nil, false
	}
	cfg = w.data
	*w = ConfigWrite{}
	return ACK(op), cfg, true
}

// Panel is the pixel size and colour scheme of a fake display. The zero Panel
// is a display of unknown size: no rule that needs the size applies to it.
type Panel struct {
	W, H   int
	Scheme imaging.ColorScheme
}

// PanelOf gives the panel of the first display of c, or the zero Panel.
func PanelOf(c *config.Config) Panel {
	if c == nil || len(c.Displays) == 0 {
		return Panel{}
	}
	d := c.Displays[0]
	return Panel{int(d.PixelWidth), int(d.PixelHeight), imaging.ColorScheme(d.ColorScheme)}
}

// Bytes gives the size of a full frame on the wire, or 0 when it is not known.
func (pn Panel) Bytes() int {
	switch pn.Scheme {
	case imaging.SchemeMono:
		return (pn.W + 7) / 8 * pn.H
	case imaging.SchemeBWR, imaging.SchemeBWY, imaging.SchemeGray4:
		return 2 * ((pn.W + 7) / 8) * pn.H
	case imaging.SchemeBWRY:
		return (pn.W + 3) / 4 * pn.H
	case imaging.SchemeBWGBRY, imaging.SchemeGray16, imaging.SchemeSevenColor:
		return (pn.W + 1) / 2 * pn.H
	}
	return 0
}

// StartNACK gives the 4-byte NACK of a 0x80 START: [FF 80][code][00].
func StartNACK(code byte) []byte { return []byte{0xFF, 0x80, code, 0x00} }

// StartNACKClearsEtag reports if a partial 0x80 START NACK with code clears
// the shown etag: the partial checks do, a bad header or an unknown flag does not.
func StartNACKClearsEtag(code byte) bool { return code != nackHeader && code != nackFlags }

const (
	nackHeader = 0x01
	nackFlags  = 0x02
)

// NACKSize is the code of a 0x80 START whose total size is wrong.
const NACKSize = 0x03

// PipeStartNACK checks a 0x80 START body p (the bytes after the opcode) as the
// firmware does and gives the NACK code, or 0 when the START is good. etag is
// the etag on the display. The full frame size, colour scheme and bounds rules
// need the Panel size.
func (pn Panel) PipeStartNACK(p, etag []byte) byte {
	// Step 1: check the header and the flags.
	if len(p) < 10 || p[0] != protocol.PipeVersion {
		return nackHeader
	}
	flags, total := p[1], int(binary.LittleEndian.Uint32(p[6:]))
	if flags&^(protocol.PipeFlagCompressed|protocol.PipeFlagPartial) != 0 {
		return nackFlags
	}
	// Step 2: check the size of a full upload.
	if flags&protocol.PipeFlagPartial == 0 {
		if size := pn.Bytes(); size > 0 && total != size {
			return NACKSize
		}
		return 0
	}
	// Step 3: check the etag and rectangle of a partial.
	if len(p) < 22 {
		return nackHeader
	}
	old, g := binary.LittleEndian.Uint32(p[10:]), func(i int) int { return int(binary.LittleEndian.Uint16(p[14+2*i:])) }
	x, y, w, h := g(0), g(1), g(2), g(3)
	badRect := w == 0 || h == 0 || x&7 != 0 || w&7 != 0 || pn.W > 0 && (x+w > pn.W || y+h > pn.H)
	switch {
	case pn.W > 0 && pn.Scheme != imaging.SchemeMono:
		return protocol.PipeStartNACKPartial
	case old == 0 || len(etag) != 4 || binary.BigEndian.Uint32(etag) != old:
		return protocol.PipeStartNACKEtag
	case badRect:
		return protocol.PipeStartNACKRect
	case total != 2*(w/8)*h:
		return NACKSize
	}
	return 0
}

// DirectStartOK checks the body p of a 0x70 START. A compressed START carries
// the size of the frame, and the display refuses a size that is not the panel size.
func (pn Panel) DirectStartOK(p []byte) bool {
	size := pn.Bytes()
	return len(p) < 4 || size == 0 || int(binary.LittleEndian.Uint32(p)) == size
}

// Verdict says what the display does with a pipe DATA frame.
type Verdict int

// Verdict values.
const (
	InOrder   Verdict = iota // the next chunk: stream it
	Ahead                    // a later chunk in the window: hold it
	Duplicate                // an old chunk: ACK only
	Violation                // out of the window on both sides: NACK DataNACKWindow
)

// Classify gives the verdict on a DATA frame with seq number seq when the
// display waits for chunk number expected (counted without a wrap) and the
// window is w. For Ahead it also gives the chunk number of the frame.
func Classify(seq byte, expected, w int) (Verdict, int) {
	fwd, back := int(byte(seq-byte(expected))), int(byte(byte(expected)-seq))
	switch {
	case fwd == 0:
		return InOrder, expected
	case fwd < w:
		return Ahead, expected + fwd
	case back <= w:
		return Duplicate, 0
	}
	return Violation, 0
}
