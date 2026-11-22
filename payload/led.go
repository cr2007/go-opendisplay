// Package payload builds and parses typed command payloads: LED flash
// (0x0073), buzzer activate (0x0077), firmware version (0x0043) and
// READ_IDENT (0x0046).
//
// Port of py-opendisplay models/led_flash.py, models/buzzer_activate.py and
// parts of protocol/responses.py.
package payload

import "fmt"

// LedFlashLength is the size of the LED flash payload.
const LedFlashLength = 12

// LedRepeatForever as GroupRepeats loops the pattern until stopped.
const LedRepeatForever = -1

// LedFlashStep is one step of LED mode 1.
type LedFlashStep struct {
	Color           int // 0-255
	FlashCount      int // 0-15
	LoopDelayUnits  int // 0-15
	InterDelayUnits int // 0-255
}

// LedFlashConfig is the 12-byte LED flash payload.
type LedFlashConfig struct {
	Mode         int // 0-15, firmware flash mode is 1
	Brightness   int // 1-16
	Steps        [3]LedFlashStep
	GroupRepeats int // 1-254, or LedRepeatForever
	Reserved     int // 0-255
}

func checkRange(name string, v, lo, hi int) error {
	if v < lo || v > hi {
		return fmt.Errorf("payload: %s out of range: %d (must be %d-%d)", name, v, lo, hi)
	}
	return nil
}

// Validate returns an error for a field out of range.
func (c LedFlashConfig) Validate() error {
	for _, s := range c.Steps {
		for _, e := range []error{
			checkRange("color", s.Color, 0, 0xff),
			checkRange("flash_count", s.FlashCount, 0, 0x0f),
			checkRange("loop_delay_units", s.LoopDelayUnits, 0, 0x0f),
			checkRange("inter_delay_units", s.InterDelayUnits, 0, 0xff),
		} {
			if e != nil {
				return e
			}
		}
	}
	if err := checkRange("mode", c.Mode, 0, 0x0f); err != nil {
		return err
	}
	if err := checkRange("brightness", c.Brightness, 1, 16); err != nil {
		return err
	}
	// Raw 0xFE is the firmware's infinite sentinel, so 255 finite repeats would loop forever.
	if c.GroupRepeats != LedRepeatForever {
		if err := checkRange("group_repeats", c.GroupRepeats, 1, 254); err != nil {
			return err
		}
	}
	return checkRange("reserved", c.Reserved, 0, 0xff)
}

// LedFlashSingle builds a one-step mode 1 pattern.
func LedFlashSingle(color, flashCount, loopDelayUnits, interDelayUnits, brightness, groupRepeats int) (LedFlashConfig, error) {
	c := LedFlashConfig{
		Mode:         1,
		Brightness:   brightness,
		Steps:        [3]LedFlashStep{{color, flashCount, loopDelayUnits, interDelayUnits}},
		GroupRepeats: groupRepeats,
	}
	return c, c.Validate()
}

// Bytes validates c and encodes it.
func (c LedFlashConfig) Bytes() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	b := make([]byte, 0, LedFlashLength)
	b = append(b, byte((c.Brightness-1)&0x0f)<<4|byte(c.Mode&0x0f))
	for _, s := range c.Steps {
		b = append(b, byte(s.Color), byte(s.LoopDelayUnits&0x0f)<<4|byte(s.FlashCount&0x0f), byte(s.InterDelayUnits))
	}
	g := byte(0xfe)
	if c.GroupRepeats != LedRepeatForever {
		g = byte(c.GroupRepeats - 1)
	}
	return append(b, g, byte(c.Reserved)), nil
}

// ParseLedFlash decodes a 12-byte payload. Raw group bytes 0xFE and 0xFF
// both decode as LedRepeatForever.
func ParseLedFlash(data []byte) (LedFlashConfig, error) {
	if len(data) != LedFlashLength {
		return LedFlashConfig{}, fmt.Errorf("payload: LED flash config must be exactly %d bytes, got %d", LedFlashLength, len(data))
	}
	c := LedFlashConfig{
		Mode:       int(data[0] & 0x0f),
		Brightness: int(data[0]>>4) + 1,
		Reserved:   int(data[11]),
	}
	for i := range c.Steps {
		d := data[1+3*i:]
		c.Steps[i] = LedFlashStep{int(d[0]), int(d[1] & 0x0f), int(d[1] >> 4), int(d[2])}
	}
	c.GroupRepeats = LedRepeatForever
	if g := data[10]; g < 0xfe {
		c.GroupRepeats = int(g) + 1
	}
	return c, nil
}
