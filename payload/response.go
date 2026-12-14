package payload

import (
	"encoding/binary"
	"fmt"
)

const (
	cmdFirmwareVersion = 0x0043
	cmdReadIdent       = 0x0046
	responseAckBit     = 0x8000
)

// echoIs reports if data starts with the echo of cmd, with or without the
// response ACK bit.
func echoIs(data []byte, cmd uint16) bool {
	if len(data) < 2 {
		return false
	}
	e := binary.BigEndian.Uint16(data)
	return e == cmd || e == cmd|responseAckBit
}

// FirmwareVersion is the answer to firmware version (0x0043).
type FirmwareVersion struct {
	Major, Minor int
	SHA          string
	Patch        int // 0 when the firmware predates the trailing patch byte
}

// ParseFirmwareVersion decodes [echo:2][major][minor][sha_len][sha][patch?].
func ParseFirmwareVersion(data []byte) (FirmwareVersion, error) {
	if len(data) < 5 {
		return FirmwareVersion{}, fmt.Errorf("payload: firmware version response too short: %d bytes (need at least 5)", len(data))
	}
	if !echoIs(data, cmdFirmwareVersion) {
		return FirmwareVersion{}, fmt.Errorf("payload: firmware version echo mismatch: expected 0x0043, got 0x%04x", binary.BigEndian.Uint16(data))
	}
	n := int(data[4])
	if len(data) < 5+n {
		return FirmwareVersion{}, fmt.Errorf("payload: firmware version response incomplete: expected %d bytes, got %d", 5+n, len(data))
	}
	sha := data[5 : 5+n]
	for _, c := range sha {
		if c >= 0x80 {
			return FirmwareVersion{}, fmt.Errorf("payload: invalid SHA hash encoding (expected ASCII)")
		}
	}
	v := FirmwareVersion{Major: int(data[2]), Minor: int(data[3]), SHA: string(sha)}
	if len(data) > 5+n {
		v.Patch = int(data[5+n])
	}
	return v, nil
}

// Firmware targets (fw_target in READ_IDENT).
const (
	TargetESP32     = 0x01
	TargetNRF54     = 0x02
	TargetEFR32BG22 = 0x03
	TargetNRF52811  = 0x04
	TargetNRF52840  = 0x05
	TargetTelink    = 0x06 // provisional in the firmware
)

// READ_IDENT flag bits.
const (
	IdentFlagConfigDriven      = 0x01
	IdentFlagNeedsMigration    = 0x02
	IdentFlagBuiltinDriver     = 0x04
	IdentFlagSecV2             = 0x08
	IdentFlagClaimed           = 0x10
	IdentFlagClaimMode         = 0x20
	IdentFlagLegacySecretsOpen = 0x40
)

// READ_IDENT escape bits.
const (
	IdentEscWindow = 0x01
	IdentEscFill   = 0x02
)

// IdentDisplay is one display record of READ_IDENT.
type IdentDisplay struct {
	PanelICType int
	PixelWidth  int
	PixelHeight int
	ColorScheme int
}

// DeviceIdent is the answer to READ_IDENT (0x0046). The tail fields are
// valid only when HasTail is true (firmware 3.0 and later).
type DeviceIdent struct {
	ProtoMinor  int
	FwTarget    int
	Displays    []IdentDisplay
	HasTail     bool
	Flags       int
	MaxConfig   int
	MaxSeqSteps int
	Escapes     int
	Extra       []byte // bytes after the tail
}

const (
	identHeaderLen = 5
	identRecordLen = 7
	identTailLen   = 6
)

// ParseIdent decodes [echo:2][proto_minor][fw_target][count], count display
// records [ic:2 LE][w:2 LE][h:2 LE][scheme], then an optional 3.0 tail
// [flags][max_config:2 LE][max_seq_steps:2 LE][escapes].
func ParseIdent(data []byte) (DeviceIdent, error) {
	// Step 1: Check the header and the echo.
	if len(data) < identHeaderLen {
		return DeviceIdent{}, fmt.Errorf("payload: READ_IDENT response too short: %d bytes (need %d)", len(data), identHeaderLen)
	}
	if !echoIs(data, cmdReadIdent) {
		return DeviceIdent{}, fmt.Errorf("payload: READ_IDENT echo mismatch: got 0x%04x", binary.BigEndian.Uint16(data))
	}
	// Step 2: Read the display records.
	count := int(data[4])
	end := identHeaderLen + count*identRecordLen
	if len(data) < end {
		return DeviceIdent{}, fmt.Errorf("payload: READ_IDENT response cut short: %d bytes, %d display record(s) need %d", len(data), count, end)
	}
	le := binary.LittleEndian
	d := DeviceIdent{ProtoMinor: int(data[2]), FwTarget: int(data[3]), Displays: make([]IdentDisplay, count)}
	for i := range d.Displays {
		r := data[identHeaderLen+i*identRecordLen:]
		d.Displays[i] = IdentDisplay{int(le.Uint16(r)), int(le.Uint16(r[2:])), int(le.Uint16(r[4:])), int(r[6])}
	}
	// Step 3: Read the optional 3.0 tail and keep the bytes after it.
	rest := data[end:]
	if len(rest) == 0 {
		return d, nil
	}
	if len(rest) < identTailLen {
		return DeviceIdent{}, fmt.Errorf("payload: READ_IDENT tail cut short: %d byte(s) after the display records (need %d)", len(rest), identTailLen)
	}
	d.HasTail = true
	d.Flags = int(rest[0])
	d.MaxConfig = int(le.Uint16(rest[1:]))
	d.MaxSeqSteps = int(le.Uint16(rest[3:]))
	d.Escapes = int(rest[5])
	d.Extra = append([]byte{}, rest[identTailLen:]...)
	return d, nil
}
