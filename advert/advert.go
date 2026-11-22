// Package advert parses the manufacturer-specific data (MSD) that OpenDisplay
// devices broadcast in their BLE advertisements.
//
// Port of py-opendisplay models/advertisement.py and battery.py.
// OpenDisplay advertisements carry no service data payload. The service UUID
// is given only so that a scanner can filter on it.
package advert

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// ManufacturerID is the BLE company ID of OpenDisplay MSD (0x2446).
const ManufacturerID uint16 = 0x2446

// ServiceUUID is the OpenDisplay GATT service UUID.
const ServiceUUID = "00002446-0000-1000-8000-00805F9B34FB"

// ServiceUUID16 is the 16-bit short form of ServiceUUID.
const ServiceUUID16 uint16 = 0x2446

// Advertisement formats.
const (
	FormatLegacy = "legacy"
	FormatV1     = "v1"
)

// Payload lengths without the company ID.
const (
	LegacyLength = 11
	V1Length     = 14
)

// LegacyPrefix is the fixed signature at bytes 0 to 6 of a legacy payload.
var LegacyPrefix = []byte{0x02, 0x36, 0x00, 0x6c, 0x00, 0xc3, 0x01}

const (
	statusClaimMode       = 0x04
	statusSessionRequired = 0x08
)

// Advertisement is one parsed OpenDisplay MSD payload.
//
// RebootFlag, ConnectionRequested, SessionRequired and ClaimMode come from
// the v1 status byte. They are always false for a legacy payload.
type Advertisement struct {
	BatteryMV           int
	TemperatureC        float64 // MCU chip temperature, not an attached sensor
	LoopCounter         int
	Format              string // FormatLegacy or FormatV1
	RebootFlag          bool
	ConnectionRequested bool   // 2.x name of status bit 2, same value as ClaimMode
	SessionRequired     bool   // status bit 3: on 3.0 the device is claimed
	ClaimMode           bool   // status bit 2: on 3.0 the device is in claim mode
	DynamicData         []byte // 11 bytes for v1, empty for legacy
	Raw                 []byte
}

// ErrTooShort is returned when the payload has fewer than LegacyLength bytes.
var ErrTooShort = errors.New("advert: advertisement data too short")

// ErrLegacySignature is returned when an 11 to 13 byte payload has no legacy prefix.
var ErrLegacySignature = errors.New("advert: unsupported legacy advertisement signature")

// Parse decodes MSD bytes. The 2-byte company ID (46 24) can be present or
// absent. The parser strips it only from a 13 or 16 byte payload.
func Parse(data []byte) (Advertisement, error) {
	p := data
	if (len(p) == 13 || len(p) == 16) && p[0] == 0x46 && p[1] == 0x24 {
		p = p[2:]
	}
	switch {
	case len(p) < LegacyLength:
		return Advertisement{}, fmt.Errorf("%w: %d bytes (need %d for legacy or %d for v1)", ErrTooShort, len(p), LegacyLength, V1Length)
	case len(p) >= V1Length:
		s := p[13]
		claim := s&statusClaimMode != 0
		return Advertisement{
			BatteryMV:           (int(p[12]) | int(s&0x01)<<8) * 10,
			TemperatureC:        float64(p[11])/2.0 - 40.0,
			LoopCounter:         int(s>>4) & 0x0f,
			Format:              FormatV1,
			RebootFlag:          s&0x02 != 0,
			ConnectionRequested: claim,
			SessionRequired:     s&statusSessionRequired != 0,
			ClaimMode:           claim,
			DynamicData:         bytes.Clone(p[:11]),
			Raw:                 bytes.Clone(p[:V1Length]),
		}, nil
	case !bytes.Equal(p[:7], LegacyPrefix):
		return Advertisement{}, fmt.Errorf("%w; expected %x at bytes 0-6", ErrLegacySignature, LegacyPrefix)
	default:
		return Advertisement{
			BatteryMV:    int(binary.LittleEndian.Uint16(p[7:9])),
			TemperatureC: float64(int8(p[9])),
			LoopCounter:  int(p[10]),
			Format:       FormatLegacy,
			DynamicData:  []byte{},
			Raw:          bytes.Clone(p[:LegacyLength]),
		}, nil
	}
}

func (a Advertisement) isV1() bool { return a.Format == FormatV1 }

// AwaitingClaim reports claim mode on a device that is not yet claimed.
// It is false for a legacy payload.
func (a Advertisement) AwaitingClaim() bool {
	return a.isV1() && a.ClaimMode && !a.SessionRequired
}

// Unconfigured reports a v1 device with no drivable display. The firmware
// then fills all 11 dynamic bytes with 0xFF, and they carry no slot data.
func (a Advertisement) Unconfigured() bool {
	return a.isV1() && len(a.DynamicData) == 11 && bytes.Count(a.DynamicData, []byte{0xff}) == 11
}

func (a Advertisement) slots() bool { return a.isV1() && !a.Unconfigured() }

// ButtonEvent is button data decoded from one dynamic byte.
type ButtonEvent struct {
	ByteIndex  int
	Raw        byte
	ButtonID   int
	PressCount int
	Pressed    bool
}

// DecodeButtonEvent decodes one dynamic byte as button data.
func DecodeButtonEvent(raw byte, byteIndex int) ButtonEvent {
	return ButtonEvent{
		ByteIndex:  byteIndex,
		Raw:        raw,
		ButtonID:   int(raw & 0x07),
		PressCount: int(raw>>3) & 0x0f,
		Pressed:    raw&0x80 != 0,
	}
}

// ButtonEvent decodes dynamic byte i as button data. The result is false for
// a legacy or unconfigured payload, or when i is not in 0 to 10.
func (a Advertisement) ButtonEvent(i int) (ButtonEvent, bool) {
	if !a.slots() || i < 0 || i >= len(a.DynamicData) {
		return ButtonEvent{}, false
	}
	return DecodeButtonEvent(a.DynamicData[i], i), true
}

// ButtonEvents decodes all dynamic bytes as button data. Bytes that touch
// controllers or sensors own also decode, so keep only the indices that the
// device config assigns to buttons. It is nil for a legacy or unconfigured payload.
func (a Advertisement) ButtonEvents() []ButtonEvent {
	if !a.slots() {
		return nil
	}
	out := make([]ButtonEvent, len(a.DynamicData))
	for i, b := range a.DynamicData {
		out[i] = DecodeButtonEvent(b, i)
	}
	return out
}

// TouchEvent is touch data decoded from a 5-byte dynamic block.
type TouchEvent struct {
	StartByte    int
	ContactCount int
	TrackID      int
	X, Y         int
}

// IsTouching reports one or more active contacts.
func (t TouchEvent) IsTouching() bool { return t.ContactCount >= 1 && t.ContactCount <= 5 }

// EventType returns "touch_down", "touch_up" or "touch_idle".
func (t TouchEvent) EventType() string {
	switch {
	case t.IsTouching():
		return "touch_down"
	case t.ContactCount == 6:
		return "touch_up"
	}
	return "touch_idle"
}

// TouchEvent decodes the touch block at start (0 to 6). The result is false
// for a legacy or unconfigured payload, or a start out of range.
func (a Advertisement) TouchEvent(start int) (TouchEvent, bool) {
	if !a.slots() || start < 0 || start > 6 || start+5 > len(a.DynamicData) {
		return TouchEvent{}, false
	}
	d := a.DynamicData[start:]
	return TouchEvent{
		StartByte:    start,
		ContactCount: int(d[0] & 0x0f),
		TrackID:      int(d[0]>>4) & 0x0f,
		X:            int(binary.LittleEndian.Uint16(d[1:3])),
		Y:            int(binary.LittleEndian.Uint16(d[3:5])),
	}, true
}
