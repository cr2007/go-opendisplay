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

// EndEtag gives the etag on the display after an END with the tail end:
// [refresh][etag:4 BE]. A refresh that works keeps the etag of the END, or
// clears it when the END has none. A refresh that fails clears the etag only
// when the END has one, and else keeps the old etag.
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

// Codes of a pipe DATA NACK. Every such NACK ends the transfer.
const (
	DataNACKStream = 0x02 // the zlib stream failed
	DataNACKSize   = 0x03 // a frame or the stream is too big
	DataNACKWindow = 0x04 // a seq number is out of the window on both sides
)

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
// config with no bytes gets no frame.
func ConfigRead(cfg []byte) [][]byte {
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
func (p Panel) Bytes() int {
	switch p.Scheme {
	case imaging.SchemeMono:
		return (p.W + 7) / 8 * p.H
	case imaging.SchemeBWR, imaging.SchemeBWY, imaging.SchemeGray4:
		return 2 * ((p.W + 7) / 8) * p.H
	case imaging.SchemeBWRY:
		return (p.W + 3) / 4 * p.H
	case imaging.SchemeBWGBRY, imaging.SchemeGray16, imaging.SchemeSevenColor:
		return (p.W + 1) / 2 * p.H
	}
	return 0
}
