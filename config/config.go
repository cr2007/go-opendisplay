package config

import (
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// MaxConfigSize is the largest config the firmware accepts, wrapper and CRC
// included: 20 chunks of 200 bytes.
const MaxConfigSize = 4000

const maxInstances = 4

// Config is a whole device configuration.
//
// System, Manufacturer, and Power are required for a write. Nil optional
// pointers mean the packet is absent. FindMyRaw, LengthPrefixed, and
// UnparsedTail keep packets that this package does not model, so a
// read-modify-write loses nothing.
type Config struct {
	System           *SystemConfig
	Manufacturer     *ManufacturerData
	Power            *PowerOption
	Displays         []DisplayConfig
	LEDs             []LedConfig
	Sensors          []SensorData
	DataBuses        []DataBus
	BinaryInputs     []BinaryInputs
	Wifi             *WifiConfig
	Security         *SecurityConfig
	TouchControllers []TouchController
	Buzzers          []PassiveBuzzer
	NFC              []NfcConfig
	Flash            []FlashConfig
	DataExtended     *DataExtended

	// FindMyRaw holds every FindMy packet (0x2D) whole, header included, in order.
	FindMyRaw []byte
	// LengthPrefixed holds packets 0x80..0xFF verbatim, in device order.
	LengthPrefixed []LengthPrefixedPacket
	// UnparsedTail holds the bytes from the first unknown packet, or cut
	// length-prefixed packet, to the end.
	UnparsedTail []byte
	// Version is the version byte of the config wrapper.
	Version uint8
}

// ErrParse is the base error for malformed config bytes.
var ErrParse = errors.New("config parse error")

// parseErr gives an error that wraps [ErrParse], with the formatted text.
func parseErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrParse, fmt.Sprintf(format, a...))
}

// Parse decodes a full CONFIG_READ response: [length:2][version:1][packets][crc:2].
// The CRC is not checked, as in py-opendisplay. With requireDisplay false, a
// config without a display packet parses with no displays.
func Parse(raw []byte, requireDisplay bool) (*Config, error) {
	if len(raw) < 5 {
		return nil, parseErr("config data too short: %d bytes (need at least 5)", len(raw))
	}
	data := raw[3:]
	if len(raw) > 5 {
		data = raw[3 : len(raw)-2]
	}
	return ParseTLV(data, raw[2], requireDisplay)
}

type packetKey struct{ typ, num byte }

// ParseTLV decodes the packet stream without the wrapper.
func ParseTLV(data []byte, version uint8, requireDisplay bool) (*Config, error) {
	if len(data) < 2 {
		return nil, parseErr("TLV data too short: %d bytes (need at least 2)", len(data))
	}
	c := &Config{Version: version}
	order, bodies, err := c.splitTLV(data)
	if err != nil {
		return nil, err
	}
	for _, k := range order {
		c.addPacket(k.typ, bodies[k])
	}
	if m := c.missing(requireDisplay); len(m) > 0 {
		return nil, parseErr("missing required packet(s): %s", strings.Join(m, ", "))
	}
	return c, nil
}

// splitTLV gives the keys of the fixed packets of data in first-seen order and
// the last body of each key. It keeps the other packets and an unknown tail in
// c, and fails on a cut fixed packet.
func (c *Config) splitTLV(data []byte) ([]packetKey, map[packetKey][]byte, error) {
	// Step 1: walk the packets of data.
	var order []packetKey
	bodies := map[packetKey][]byte{}
	for off := 0; off < len(data)-1; {
		num, typ := data[off], data[off+1]
		// Step 1.1: take a length-prefixed or unknown packet.
		if typ >= LengthPrefixedMinType {
			off = c.readLengthPrefixed(data, off)
			continue
		}
		size, known := packetSizes[typ]
		if !known {
			c.UnparsedTail = clone(data[off:])
			break
		}
		// Step 1.2: cut the fixed-size body.
		body, err := fixedBody(data[off+2:], typ, size)
		if err != nil {
			return nil, nil, err
		}
		off += 2 + len(body)
		if typ == PacketFindMy {
			c.FindMyRaw = append(append(c.FindMyRaw, num, typ), body...)
			continue
		}
		// Step 1.3: keep the last body of each key.
		k := packetKey{typ, num}
		if _, seen := bodies[k]; !seen {
			order = append(order, k)
		}
		bodies[k] = body
	}
	return order, bodies, nil
}

// readLengthPrefixed adds the length-prefixed packet at off to c and gives the
// offset after it. A cut packet and the rest of data go to c.UnparsedTail.
func (c *Config) readLengthPrefixed(data []byte, off int) int {
	if start := off + lpHeaderSize; start <= len(data) {
		if end := start + int(binary.LittleEndian.Uint16(data[off+2:start])); end <= len(data) {
			c.LengthPrefixed = append(c.LengthPrefixed, LengthPrefixedPacket{data[off], data[off+1], clone(data[start:end])})
			return end
		}
	}
	c.UnparsedTail = clone(data[off:])
	return len(data)
}

// fixedBody gives the size-byte body of a packet of type typ from rest. A Wi-Fi
// packet can have the legacy size. A shorter body is an error.
func fixedBody(rest []byte, typ byte, size int) ([]byte, error) {
	if size > len(rest) {
		if typ != PacketWifi || len(rest) != wifiLegacySize {
			return nil, parseErr("packet type 0x%02x truncated: need %d bytes, have %d", typ, size, len(rest))
		}
		size = wifiLegacySize
	}
	return rest[:size], nil
}

// missing gives the names of the required packets that c does not have. With
// display true, the display packet is required too.
func (c *Config) missing(display bool) []string {
	var m []string
	if c.System == nil {
		m = append(m, "system")
	}
	if c.Manufacturer == nil {
		m = append(m, "manufacturer")
	}
	if c.Power == nil {
		m = append(m, "power")
	}
	if display && len(c.Displays) == 0 {
		m = append(m, "display")
	}
	return m
}

// decodeAs gives the packet body b decoded as a T.
func decodeAs[T any](b []byte) T {
	var v T
	decodePacket(b, &v)
	return v
}

// addPacket decodes the body b of a fixed packet of type typ into c. It ignores
// an unknown type.
func (c *Config) addPacket(typ byte, b []byte) {
	switch typ {
	case PacketSystem:
		c.System = new(decodeAs[SystemConfig](b))
	case PacketManufacturer:
		c.Manufacturer = new(decodeAs[ManufacturerData](b))
	case PacketPower:
		c.Power = new(decodeAs[PowerOption](b))
	case PacketDisplay:
		c.Displays = append(c.Displays, decodeAs[DisplayConfig](b))
	case PacketLED:
		c.LEDs = append(c.LEDs, decodeAs[LedConfig](b))
	case PacketSensor:
		c.Sensors = append(c.Sensors, decodeAs[SensorData](b))
	case PacketDataBus:
		c.DataBuses = append(c.DataBuses, decodeAs[DataBus](b))
	case PacketBinaryInput:
		c.BinaryInputs = append(c.BinaryInputs, decodeAs[BinaryInputs](b))
	case PacketWifi:
		if len(b) == wifiLegacySize {
			w := WifiConfig{EncryptionType: b[64], ServerPort: 2446}
			copy(w.SSID[:], b[0:32])
			copy(w.Password[:], b[32:64])
			c.Wifi = &w
		} else {
			c.Wifi = new(decodeAs[WifiConfig](b))
		}
	case PacketSecurity:
		c.Security = new(decodeAs[SecurityConfig](b))
	case PacketTouch:
		c.TouchControllers = append(c.TouchControllers, decodeAs[TouchController](b))
	case PacketPassiveBuzzer:
		c.Buzzers = append(c.Buzzers, decodeAs[PassiveBuzzer](b))
	case PacketNFC:
		c.NFC = append(c.NFC, decodeAs[NfcConfig](b))
	case PacketFlash:
		c.Flash = append(c.Flash, decodeAs[FlashConfig](b))
	case PacketDataExtended:
		c.DataExtended = new(decodeAs[DataExtended](b))
	}
}

// newPacket adds a zero packet of type typ to c and gives it. It gives false
// for a type that is not a fixed packet.
func (c *Config) newPacket(typ byte) (reflect.Value, bool) {
	fv := c.packetField(typ)
	switch fv.Kind() {
	case reflect.Pointer:
		fv.Set(reflect.New(fv.Type().Elem()))
		return fv.Elem(), true
	case reflect.Slice:
		fv.Set(reflect.Append(fv, reflect.Zero(fv.Type().Elem())))
		return fv.Index(fv.Len() - 1), true
	}
	return reflect.Value{}, false
}

// packetsOf gives the packets of type typ in c, in order.
func (c *Config) packetsOf(typ byte) []reflect.Value {
	fv := c.packetField(typ)
	switch fv.Kind() {
	case reflect.Pointer:
		if fv.IsNil() {
			return nil
		}
		return []reflect.Value{fv.Elem()}
	case reflect.Slice:
		out := make([]reflect.Value, fv.Len())
		for i := range out {
			out[i] = fv.Index(i)
		}
		return out
	}
	return nil
}

// packetField gives the field of c that holds the packets of type typ, or
// the zero Value for a type that is not a fixed packet.
func (c *Config) packetField(typ byte) reflect.Value {
	if int(typ) >= len(packetSpecs) || packetSpecs[typ].field == "" {
		return reflect.Value{}
	}
	return reflect.ValueOf(c).Elem().FieldByName(packetSpecs[typ].field)
}

// Validate applies the checks that write_config does before a write.
func (c *Config) Validate() error {
	if m := c.missing(false); len(m) > 0 {
		return fmt.Errorf("config missing required packets: %s", strings.Join(m, ", "))
	}
	if len(c.Displays) == 0 {
		return errors.New("config must have at least one display")
	}
	return nil
}

// appendRepeated appends the first maxInstances items to out as packets of type
// typ, numbered from 0.
func appendRepeated[T any](out []byte, typ byte, items []T) []byte {
	for i := range items {
		if i >= maxInstances {
			break
		}
		out = append(out, byte(i), typ)
		out = append(out, encodePacket(&items[i])...)
	}
	return out
}

// appendSingle appends v to out as packet 0 of type typ, or nothing for a nil v.
func appendSingle[T any](out []byte, typ byte, v *T) []byte {
	if v == nil {
		return out
	}
	return append(append(out, 0, typ), encodePacket(v)...)
}

// Serialize encodes c for WRITE_CONFIG: [0x0000][version][packets][crc:2 LE].
// It keeps at most 4 instances of each repeatable type and renumbers them.
// NFC goes after the other fixed packets, except FindMy, because firmware stops
// at 0x2A.
func Serialize(c *Config) ([]byte, error) {
	missingRequired := c.System == nil || c.Manufacturer == nil || c.Power == nil
	if missingRequired {
		return nil, errors.New("config is missing required packets")
	}
	// Step 1: Append the packets in the firmware order.
	out := []byte{0, 0, c.Version}
	out = appendSingle(out, PacketSystem, c.System)
	out = appendSingle(out, PacketManufacturer, c.Manufacturer)
	out = appendSingle(out, PacketPower, c.Power)
	out = appendRepeated(out, PacketDisplay, c.Displays)
	out = appendRepeated(out, PacketLED, c.LEDs)
	out = appendRepeated(out, PacketSensor, c.Sensors)
	out = appendRepeated(out, PacketDataBus, c.DataBuses)
	out = appendRepeated(out, PacketBinaryInput, c.BinaryInputs)
	out = appendSingle(out, PacketWifi, c.Wifi)
	out = appendSingle(out, PacketSecurity, c.Security)
	out = appendRepeated(out, PacketTouch, c.TouchControllers)
	out = appendRepeated(out, PacketPassiveBuzzer, c.Buzzers)
	out = appendRepeated(out, PacketFlash, c.Flash)
	out = appendSingle(out, PacketDataExtended, c.DataExtended)
	out = appendRepeated(out, PacketNFC, c.NFC)
	out = append(out, c.FindMyRaw...)
	for _, p := range c.LengthPrefixed {
		out = append(out, p.Bytes()...)
	}
	out = append(out, c.UnparsedTail...)
	if len(out)+2 > MaxConfigSize {
		return nil, fmt.Errorf("config size %d bytes exceeds maximum %d bytes", len(out)+2, MaxConfigSize)
	}
	return binary.LittleEndian.AppendUint16(out, CRC16(out)), nil
}

// CRC16 is the config container CRC (CRC-16/CCITT-FALSE). The first two bytes
// (the length field) count as zero.
func CRC16(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for i, b := range data {
		if i < 2 {
			b = 0
		}
		crc = crcByte(crc, b)
	}
	return crc
}

// crcByte gives the CRC-16 (polynomial 0x1021) of crc after the byte b.
func crcByte(crc uint16, b byte) uint16 {
	crc ^= uint16(b) << 8
	for range 8 {
		if crc&0x8000 != 0 {
			crc = crc<<1 ^ 0x1021
		} else {
			crc <<= 1
		}
	}
	return crc
}

// clone gives a copy of b. It gives nil when b is empty.
func clone(b []byte) []byte { return append([]byte(nil), b...) }
