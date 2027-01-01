// Package config parses, serializes, and converts the OpenDisplay device
// configuration: the TLV packet stream that CONFIG_READ returns and
// WRITE_CONFIG accepts. It is a port of the py-opendisplay config models.
package config

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// Packet type IDs of the legacy (fixed size) range.
const (
	PacketSystem        = 0x01
	PacketManufacturer  = 0x02
	PacketPower         = 0x04
	PacketDisplay       = 0x20
	PacketLED           = 0x21
	PacketSensor        = 0x23
	PacketDataBus       = 0x24
	PacketBinaryInput   = 0x25
	PacketWifi          = 0x26
	PacketSecurity      = 0x27
	PacketTouch         = 0x28
	PacketPassiveBuzzer = 0x29
	PacketNFC           = 0x2A
	PacketFlash         = 0x2B
	PacketDataExtended  = 0x2C
	PacketFindMy        = 0x2D
)

// FindMyPacketSize is the size of a whole FindMy packet: 2 header bytes and 128 body bytes.
const FindMyPacketSize = 130

const wifiLegacySize = 65

var packetSizes = map[byte]int{
	PacketSystem: 22, PacketManufacturer: 22, PacketPower: 30, PacketDisplay: 46,
	PacketLED: 22, PacketSensor: 30, PacketDataBus: 30, PacketBinaryInput: 30,
	PacketWifi: 160, PacketSecurity: 64, PacketTouch: 32, PacketPassiveBuzzer: 32,
	PacketNFC: 32, PacketFlash: 32, PacketDataExtended: 288, PacketFindMy: FindMyPacketSize - 2,
}

// SystemConfig is packet 0x01.
type SystemConfig struct {
	ICType             uint16
	CommunicationModes uint8
	DeviceFlags        uint8
	PwrPin             uint8
	Reserved           [15]byte
	PwrPin2            uint8
	PwrPin3            uint8
}

// ManufacturerData is packet 0x02. SimpleConfigConfiguredAt is a 48-bit value on the wire.
type ManufacturerData struct {
	ManufacturerID           uint16
	BoardType                uint8
	BoardRevision            uint8
	SimpleConfigDriverIndex  uint16
	SimpleConfigDisplayIndex uint16
	SimpleConfigPowerIndex   uint16
	SimpleConfigConfiguredAt uint64
	Reserved                 [6]byte // byte 0 is the firmware flags
}

// PowerOption is packet 0x04. BatteryCapacityMAh is a 24-bit little-endian value.
type PowerOption struct {
	PowerMode             uint8
	BatteryCapacityMAh    [3]byte
	SleepTimeoutMs        uint16
	TxPower               uint8
	SleepFlags            uint8
	BatterySensePin       uint8
	BatterySenseEnablePin uint8
	BatterySenseFlags     uint8
	CapacityEstimator     uint8
	VoltageScalingFactor  uint16
	DeepSleepCurrentUA    uint32
	DeepSleepTimeSeconds  uint16
	ChargeEnablePin       uint8
	ChargeStatePin        uint8
	ChargerFlags          uint8
	MinWakeTimeSeconds    uint16
	ScreenTimeoutSeconds  uint8
	Reserved              [4]byte
}

// BatteryMAh returns the battery capacity in mAh.
func (p PowerOption) BatteryMAh() uint32 {
	return uint32(p.BatteryCapacityMAh[0]) | uint32(p.BatteryCapacityMAh[1])<<8 | uint32(p.BatteryCapacityMAh[2])<<16
}

// DisplayConfig is packet 0x20. Rotation is an index (0..3) or degrees.
type DisplayConfig struct {
	InstanceNumber       uint8
	DisplayTechnology    uint8
	PanelICType          uint16
	PixelWidth           uint16
	PixelHeight          uint16
	ActiveWidthMm        uint16
	ActiveHeightMm       uint16
	TagType              uint16
	Rotation             uint8
	ResetPin             uint8
	BusyPin              uint8
	DCPin                uint8
	CSPin                uint8
	DataPin              uint8
	PartialUpdateSupport uint8
	ColorScheme          uint8
	TransmissionModes    uint8
	ClkPin               uint8
	ReservedPins         [7]byte // the second chip select pin, then GPIO pins 3..8
	FullUpdateMC         uint16
	Reserved             [13]byte // the frame layout (9 bytes), then 4 reserved bytes
}

// LedConfig is packet 0x21.
type LedConfig struct {
	InstanceNumber uint8
	LedType        uint8
	Led1R          uint8
	Led2G          uint8
	Led3B          uint8
	Led4           uint8
	LedFlags       uint8
	Reserved       [15]byte
}

// SensorData is packet 0x23.
type SensorData struct {
	InstanceNumber   uint8
	SensorType       uint16
	BusID            uint8
	I2CAddr7Bit      uint8
	MSDDataStartByte uint8
	Reserved         [24]byte
}

// DataBus is packet 0x24.
type DataBus struct {
	InstanceNumber uint8
	BusType        uint8
	Pin1           uint8
	Pin2           uint8
	Pin3           uint8
	Pin4           uint8
	Pin5           uint8
	Pin6           uint8
	Pin7           uint8
	BusSpeedHz     uint32
	BusFlags       uint8
	Pullups        uint8
	Pulldowns      uint8
	Reserved       [14]byte
}

// BinaryInputs is packet 0x25. For an ADC ladder, Reserved holds the thresholds.
type BinaryInputs struct {
	InstanceNumber      uint8
	InputType           uint8
	DisplayAs           uint8
	ReservedPins        [8]byte
	InputFlags          uint8
	Invert              uint8
	Pullups             uint8
	Pulldowns           uint8
	ButtonDataByteIndex uint8
	PowerOffFlags       uint8
	PowerOffHoldSec     uint8
	Reserved            [12]byte
}

// WifiConfig is packet 0x26. The strings are NUL-padded C buffers.
// ServerPort is big-endian on the wire.
type WifiConfig struct {
	SSID           [32]byte
	Password       WifiPassword
	EncryptionType uint8
	ServerURL      [64]byte
	ServerPort     uint16
	Reserved       [29]byte
}

// WifiPassword is the NUL-padded Wi-Fi password. All print verbs redact it, but
// not %p and %w: never use these two for a value that holds a password.
type WifiPassword [32]byte

// Format writes a fixed placeholder so that fmt and log do not show the password.
func (WifiPassword) Format(f fmt.State, _ rune) { io.WriteString(f, "[redacted]") }

type wifiView struct {
	SSID           [32]byte
	Password       string
	EncryptionType uint8
	ServerURL      [64]byte
	ServerPort     uint16
	Reserved       [29]byte
}

// Format prints w with the password redacted, for the same reason as SecurityConfig.Format.
func (w WifiConfig) Format(f fmt.State, verb rune) {
	v := wifiView{w.SSID, "[redacted]", w.EncryptionType, w.ServerURL, w.ServerPort, w.Reserved}
	fmt.Fprintf(f, fmt.FormatString(f, verb), v)
}

// EncryptionKey is the 16-byte AES-128 master key. All print verbs redact it, but
// not %p and %w: never use these two for a value that holds a key.
type EncryptionKey [16]byte

// Format writes a fixed placeholder so that fmt and log do not show the key.
func (EncryptionKey) Format(f fmt.State, _ rune) { io.WriteString(f, "[redacted]") }

// SecurityConfig is packet 0x27.
type SecurityConfig struct {
	EncryptionEnabled     uint8
	EncryptionKey         EncryptionKey
	SessionTimeoutSeconds uint16
	Flags                 uint8
	ResetPin              uint8
	Reserved              [43]byte
}

type securityView struct {
	EncryptionEnabled     uint8
	EncryptionKey         string
	SessionTimeoutSeconds uint16
	Flags                 uint8
	ResetPin              uint8
	Reserved              [43]byte
}

// Format prints s with the key redacted. The fmt error path (for example %s on
// a struct) skips the Format method of nested fields, so the whole packet needs one.
func (s SecurityConfig) Format(f fmt.State, verb rune) {
	v := securityView{s.EncryptionEnabled, "[redacted]", s.SessionTimeoutSeconds, s.Flags, s.ResetPin, s.Reserved}
	fmt.Fprintf(f, fmt.FormatString(f, verb), v)
}

// TouchController is packet 0x28.
type TouchController struct {
	InstanceNumber     uint8
	TouchICType        uint16
	BusID              uint8
	I2CAddr7Bit        uint8
	IntPin             uint8
	RstPin             uint8
	DisplayInstance    uint8
	Flags              uint8
	PollIntervalMs     uint8
	TouchDataStartByte uint8
	Reserved           [21]byte // byte 0 is the enable pin
}

// PassiveBuzzer is packet 0x29.
type PassiveBuzzer struct {
	InstanceNumber uint8
	DrivePin       uint8
	EnablePin      uint8
	Flags          uint8
	DutyPercent    uint8
	Reserved       [27]byte
}

// NfcConfig is packet 0x2A.
type NfcConfig struct {
	InstanceNumber        uint8
	NfcICType             uint8
	BusInstance           uint8
	Flags                 uint8
	FieldDetectPin        uint8
	FieldDetectMode       uint8
	FieldDetectActive     uint8
	FieldDetectDebounceMs uint8
	PowerPin              uint8
	PowerActive           uint8
	PowerOnDelayMs        uint8
	PowerOffDelayMs       uint8
	AdvButtonByteIndex    uint8
	AdvButtonButtonID     uint8
	ReservedPin1          uint8
	ReservedPin2          uint8
	Reserved              [16]byte
}

// FlashConfig is packet 0x2B.
type FlashConfig struct {
	InstanceNumber  uint8
	FlashICType     uint8
	BusInstance     uint8
	Flags           uint8
	MOSIPin         uint8
	SCKPin          uint8
	CSPin           uint8
	PowerPin        uint8
	PowerActive     uint8
	PowerOnDelayMs  uint8
	PowerOffDelayMs uint8
	Mode            uint8
	Reserved        [20]byte // the MISO, WP and HOLD pins, then 17 reserved bytes
}

// DataExtended is packet 0x2C: nine NUL-padded 32-byte UTF-8 strings.
type DataExtended struct {
	ManufacturerName [32]byte
	ModelName        [32]byte
	SerialNumber     [32]byte
	FriendlyName     [32]byte
	DeviceLocation   [32]byte
	DeviceID         [32]byte
	CustomString1    [32]byte
	CustomString2    [32]byte
	CustomString3    [32]byte
}

type wireCodec interface {
	toWire() []byte
	fromWire(b []byte)
}

type manufacturerWire struct {
	ManufacturerID                        uint16
	BoardType, BoardRevision              uint8
	DriverIndex, DisplayIndex, PowerIndex uint16
	ConfiguredAt                          [6]byte
	Reserved                              [6]byte
}

// toWire gives the packet body, with the 6-byte configured-at time.
func (m *ManufacturerData) toWire() []byte {
	w := manufacturerWire{m.ManufacturerID, m.BoardType, m.BoardRevision,
		m.SimpleConfigDriverIndex, m.SimpleConfigDisplayIndex, m.SimpleConfigPowerIndex, [6]byte{}, m.Reserved}
	var at [8]byte
	binary.LittleEndian.PutUint64(at[:], m.SimpleConfigConfiguredAt)
	copy(w.ConfiguredAt[:], at[:6])
	return encodeLE(&w)
}

// fromWire sets m from a packet body.
func (m *ManufacturerData) fromWire(b []byte) {
	var w manufacturerWire
	decodeLE(b, &w)
	var at [8]byte
	copy(at[:], w.ConfiguredAt[:])
	*m = ManufacturerData{w.ManufacturerID, w.BoardType, w.BoardRevision,
		w.DriverIndex, w.DisplayIndex, w.PowerIndex, binary.LittleEndian.Uint64(at[:]), w.Reserved}
}

type wifiWire WifiConfig

// toWire gives the packet body, with ServerPort in big-endian order.
func (c *WifiConfig) toWire() []byte {
	w := wifiWire(*c)
	w.ServerPort = w.ServerPort>>8 | w.ServerPort<<8
	return encodeLE(&w)
}

// fromWire sets c from a packet body with a big-endian ServerPort.
func (c *WifiConfig) fromWire(b []byte) {
	var w wifiWire
	decodeLE(b, &w)
	w.ServerPort = w.ServerPort>>8 | w.ServerPort<<8
	*c = WifiConfig(w)
}

// encodeLE gives the little-endian bytes of v. It panics when v has no fixed size.
func encodeLE(v any) []byte {
	var buf bytes.Buffer
	if err := binary.Write(&buf, binary.LittleEndian, v); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// decodeLE reads little-endian bytes into v. It panics when b is too short.
func decodeLE(b []byte, v any) {
	if err := binary.Read(bytes.NewReader(b), binary.LittleEndian, v); err != nil {
		panic(err)
	}
}

// encodePacket gives the packet body of v, through its wire codec when it has one.
func encodePacket(v any) []byte {
	if c, ok := v.(wireCodec); ok {
		return c.toWire()
	}
	return encodeLE(v)
}

// decodePacket reads a packet body into v, through its wire codec when it has one.
func decodePacket(b []byte, v any) {
	if c, ok := v.(wireCodec); ok {
		c.fromWire(b)
		return
	}
	decodeLE(b, v)
}

// cString gives the UTF-8 text of b up to the first NUL.
// Each invalid sequence becomes one U+FFFD.
func cString(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			n = invalidPrefixLen(b)
		}
		sb.WriteRune(r)
		b = b[n:]
	}
	return sb.String()
}

// invalidPrefixLen gives the byte count of the invalid UTF-8 sequence at the start of b.
func invalidPrefixLen(b []byte) int {
	lo, hi, need := byte(0x80), byte(0xBF), 0
	switch c := b[0]; {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		lo, need = 0xA0, 2
	case c == 0xED:
		hi, need = 0x9F, 2
	case c >= 0xE1 && c <= 0xEF:
		need = 2
	case c == 0xF0:
		lo, need = 0x90, 3
	case c == 0xF4:
		hi, need = 0x8F, 3
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	}
	n := 1
	secondByteFits := need > 0 && len(b) > 1 && b[1] >= lo && b[1] <= hi
	if secondByteFits {
		n = 2
		for n <= need && n < len(b) && b[n] >= 0x80 && b[n] <= 0xBF {
			n++
		}
	}
	return n
}
