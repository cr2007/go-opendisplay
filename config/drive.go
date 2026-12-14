package config

import (
	"encoding/binary"
	"strings"
)

// Packet types of the length-prefixed range (firmware 3.0 panel drive data).
const (
	LengthPrefixedMinType    = 0x80
	PacketDisplayMode        = 0xAE
	PacketDisplayLUT         = 0xAF
	PacketDisplayCalibration = 0xB0
	PacketDisplayPanel       = 0xB1
	PacketActionTable        = 0xB2
	PacketDisplayController  = 0xB3
)

const (
	lpHeaderSize = 4
	// ColorSchemeInherit in DisplayMode.ColorScheme means "use the display scheme".
	ColorSchemeInherit = 0xFF
	// LUTSlotNone in DisplayMode.LUTSlots means "no custom waveform for this pass".
	LUTSlotNone = 0xFF
	// MaxPasses is the pass limit of a calibration entry's 16-bit code field.
	MaxPasses = 8
)

// LengthPrefixedPacket is one packet of types 0x80..0xFF, kept verbatim.
// On the wire it is [number:1][type:1][length:2 LE][body].
type LengthPrefixedPacket struct {
	Number uint8
	Type   uint8
	Body   []byte
}

// Bytes returns the packet with its header.
func (p LengthPrefixedPacket) Bytes() []byte {
	out := []byte{p.Number, p.Type}
	out = binary.LittleEndian.AppendUint16(out, uint16(len(p.Body)))
	return append(out, p.Body...)
}

// DisplayMode is a read-only view of packet 0xAE: one drive mode of a display.
type DisplayMode struct {
	InstanceNumber uint8
	ModeIndex      uint8
	Name           string
	ColorScheme    uint8 // ColorSchemeInherit means the display scheme
	Passes         uint8
	TempMinC       int8
	TempMaxC       int8
	TempPolicy     uint8
	LUTSlots       []uint8
	VSN1           []uint8
	Sequence       []byte
}

// DisplayLUT is a read-only view of packet 0xAF: one waveform slot.
type DisplayLUT struct {
	InstanceNumber uint8
	LUTSlot        uint8
	CRC16          uint16
	Data           []byte
}

// CRCValid reports whether Data matches CRC16. Firmware ignores a failing slot.
func (l DisplayLUT) CRCValid() bool {
	crc := uint16(0xFFFF)
	for _, b := range l.Data {
		crc = crcByte(crc, b)
	}
	return crc == l.CRC16
}

// CalibrationEntry is one colour of a mode: its packed 2-bit panel codes and measured CIELAB.
type CalibrationEntry struct {
	Codes            uint16
	LabL, LabA, LabB float64
}

// PassCode returns the 2-bit panel code of pass p (0-based) in packed codes.
func PassCode(codes uint16, p int) uint8 { return uint8(codes>>(2*p)) & 0x03 }

// CodeForPass returns the 2-bit panel code of pass p (0-based).
func (e CalibrationEntry) CodeForPass(p int) uint8 { return PassCode(e.Codes, p) }

// DisplayCalibration is a read-only view of packet 0xB0: the measured palette of one mode.
type DisplayCalibration struct {
	InstanceNumber uint8
	ModeIndex      uint8
	Flags          uint8
	Entries        []CalibrationEntry
}

// Measured reports whether the colours were measured on this unit.
func (d DisplayCalibration) Measured() bool { return d.Flags&0x01 != 0 }

// DisplayPanel is a read-only view of packet 0xB1: per-panel drive properties.
type DisplayPanel struct {
	InstanceNumber   uint8
	Flags            uint8
	BusyIdleLevel    uint8
	BusyTimeoutMs    uint16
	BusyFixedDelayMs uint16
	CodeMap          [4]uint8 // logical colour index to panel 2-bit code
	ModeCount        uint8
	SleepSequence    []byte
}

// parseDisplayMode decodes a 0xAE body. It is false when b is shorter than its
// header and its sequence.
func parseDisplayMode(b []byte) (DisplayMode, bool) {
	const head = 37
	if len(b) < head {
		return DisplayMode{}, false
	}
	seqLen := int(binary.LittleEndian.Uint16(b[35:37]))
	if len(b) < head+seqLen {
		return DisplayMode{}, false
	}
	used := min(int(b[15]), MaxPasses)
	name := b[2:14]
	if i := strings.IndexByte(string(name), 0); i >= 0 {
		name = name[:i]
	}
	var sb strings.Builder
	for _, c := range name {
		if c >= 0x80 {
			sb.WriteRune('�')
		} else {
			sb.WriteByte(c)
		}
	}
	return DisplayMode{
		InstanceNumber: b[0], ModeIndex: b[1], Name: sb.String(), ColorScheme: b[14], Passes: b[15],
		TempMinC: int8(b[16]), TempMaxC: int8(b[17]), TempPolicy: b[18],
		LUTSlots: clone(b[19 : 19+used]), VSN1: clone(b[27 : 27+used]), Sequence: clone(b[head : head+seqLen]),
	}, true
}

// parseDisplayLUT decodes a 0xAF body. It is false when b has no 4-byte header.
func parseDisplayLUT(b []byte) (DisplayLUT, bool) {
	if len(b) < 4 {
		return DisplayLUT{}, false
	}
	return DisplayLUT{b[0], b[1], binary.LittleEndian.Uint16(b[2:4]), clone(b[4:])}, true
}

// parseDisplayCalibration decodes a 0xB0 body. It is false when b is shorter
// than its header and its entries.
func parseDisplayCalibration(b []byte) (DisplayCalibration, bool) {
	if len(b) < 4 || len(b) < 4+int(b[3])*8 {
		return DisplayCalibration{}, false
	}
	d := DisplayCalibration{InstanceNumber: b[0], ModeIndex: b[1], Flags: b[2]}
	for i := range int(b[3]) {
		e := b[4+i*8:]
		s := func(o int) float64 { return float64(int16(binary.LittleEndian.Uint16(e[o:]))) / 100 }
		d.Entries = append(d.Entries, CalibrationEntry{binary.LittleEndian.Uint16(e), s(2), s(4), s(6)})
	}
	return d, true
}

// parseDisplayPanel decodes a 0xB1 body. It is false when b is shorter than its
// header and its sleep sequence.
func parseDisplayPanel(b []byte) (DisplayPanel, bool) {
	const head = 13
	if len(b) < head || len(b) < head+int(b[12]) {
		return DisplayPanel{}, false
	}
	return DisplayPanel{
		InstanceNumber: b[0], Flags: b[1], BusyIdleLevel: b[2],
		BusyTimeoutMs: binary.LittleEndian.Uint16(b[3:]), BusyFixedDelayMs: binary.LittleEndian.Uint16(b[5:]),
		CodeMap: [4]uint8{b[7], b[8], b[9], b[10]}, ModeCount: b[11], SleepSequence: clone(b[head : head+int(b[12])]),
	}, true
}

// decodeAll gives the length-prefixed packets of type typ in c that parse
// decodes. It skips a packet that parse refuses.
func decodeAll[T any](c *Config, typ uint8, parse func([]byte) (T, bool)) []T {
	var out []T
	for _, p := range c.LengthPrefixed {
		if p.Type != typ {
			continue
		}
		if v, ok := parse(p.Body); ok {
			out = append(out, v)
		}
	}
	return out
}

// DisplayModes decodes the 0xAE packets.
func (c *Config) DisplayModes() []DisplayMode {
	return decodeAll(c, PacketDisplayMode, parseDisplayMode)
}

// DisplayLUTs decodes the 0xAF packets.
func (c *Config) DisplayLUTs() []DisplayLUT { return decodeAll(c, PacketDisplayLUT, parseDisplayLUT) }

// DisplayCalibrations decodes the 0xB0 packets.
func (c *Config) DisplayCalibrations() []DisplayCalibration {
	return decodeAll(c, PacketDisplayCalibration, parseDisplayCalibration)
}

// DisplayPanels decodes the 0xB1 packets.
func (c *Config) DisplayPanels() []DisplayPanel {
	return decodeAll(c, PacketDisplayPanel, parseDisplayPanel)
}

// ActionTable returns the first 0xB2 packet, raw, or nil.
func (c *Config) ActionTable() *LengthPrefixedPacket {
	for i := range c.LengthPrefixed {
		if c.LengthPrefixed[i].Type == PacketActionTable {
			return &c.LengthPrefixed[i]
		}
	}
	return nil
}

// DisplayControllers returns the 0xB3 packets, raw.
func (c *Config) DisplayControllers() []LengthPrefixedPacket {
	var out []LengthPrefixedPacket
	for _, p := range c.LengthPrefixed {
		if p.Type == PacketDisplayController {
			out = append(out, p)
		}
	}
	return out
}
