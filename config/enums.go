package config

import (
	"errors"
	"fmt"
	"strconv"
)

// ColorScheme is the color_scheme value of a display (enum ColorScheme in opendisplay-protocol).
type ColorScheme uint8

// Color schemes.
const (
	ColorMono ColorScheme = iota
	ColorBWR
	ColorBWY
	ColorBWRY
	ColorBWGBRY
	ColorGrayscale4
	ColorGrayscale16
	ColorSevenColor
	ColorBWGBRYSplit
)

var colorSchemeNames = []string{"MONO", "BWR", "BWY", "BWRY", "BWGBRY", "GRAYSCALE_4", "GRAYSCALE_16", "SEVEN_COLOR", "BWGBRY_SPLIT"}

// Valid reports whether s is a known scheme.
func (s ColorScheme) Valid() bool { return int(s) < len(colorSchemeNames) }

// String gives the firmware name of s, or ColorScheme(n) for an unknown s.
func (s ColorScheme) String() string {
	if s.Valid() {
		return colorSchemeNames[s]
	}
	return "ColorScheme(" + strconv.Itoa(int(s)) + ")"
}

// ICType is the microcontroller of SystemConfig.ICType.
type ICType uint16

// Microcontroller types.
const (
	ICNRF52840  ICType = 1
	ICESP32S3   ICType = 2
	ICESP32C3   ICType = 3
	ICESP32C6   ICType = 4
	ICNRF52811  ICType = 5
	ICEFR32BG22 ICType = 6
)

// BoardManufacturer is ManufacturerData.ManufacturerID.
type BoardManufacturer uint16

// Board manufacturers.
const (
	ManufacturerDIY            BoardManufacturer = 0
	ManufacturerSeeed          BoardManufacturer = 1
	ManufacturerWaveshare      BoardManufacturer = 2
	ManufacturerSolum          BoardManufacturer = 3
	ManufacturerOpenDisplay    BoardManufacturer = 4
	ManufacturerSoldered       BoardManufacturer = 5
	ManufacturerGoodDisplay    BoardManufacturer = 6
	ManufacturerRockBase       BoardManufacturer = 7
	ManufacturerPaperlesspaper BoardManufacturer = 8
)

var manufacturerNames = map[BoardManufacturer]string{
	ManufacturerDIY: "DIY", ManufacturerSeeed: "Seeed Studio", ManufacturerWaveshare: "Waveshare",
	ManufacturerSolum: "Solum", ManufacturerOpenDisplay: "OpenDisplay", ManufacturerSoldered: "Soldered Electronics",
	ManufacturerGoodDisplay: "Good Display", ManufacturerRockBase: "RockBase IoT", ManufacturerPaperlesspaper: "paperlesspaper",
}

var boardTypeNames = map[BoardManufacturer][]string{
	ManufacturerDIY: {"Custom"},
	ManufacturerSeeed: {"EE04", "EN04", "ESP32-S3", "ESP32-C6", "ESP32-C3", "NRF52840", "EE05", "EN05",
		"reTerminal E1003", "reTerminal Sticky", `OpenDisplay 4.26" Mono Kit`, `OpenDisplay 7.3" Color Kit`,
		"reTerminal E1001", "reTerminal E1002", "reTerminal E1004"},
	ManufacturerWaveshare:   {"PhotoPainter"},
	ManufacturerSolum:       {"M3 NRF Lite", "M3 NRF", "M3 Silabs", "M3 Silabs Core", "M3 Silabs Pro", "M3 Silabs Lite", "M3 Silabs Peghook"},
	ManufacturerOpenDisplay: {"OD01"},
}

// ManufacturerName returns the name of a manufacturer ID, or false if it is unknown.
func ManufacturerName(id uint16) (string, bool) {
	n, ok := manufacturerNames[BoardManufacturer(id)]
	return n, ok
}

// BoardTypeName returns the name of a board type of a manufacturer, or false if it is unknown.
func BoardTypeName(manufacturerID uint16, boardType uint8) (string, bool) {
	names := boardTypeNames[BoardManufacturer(manufacturerID)]
	if int(boardType) < len(names) {
		return names[boardType], true
	}
	return "", false
}

// ManufacturerName returns the manufacturer name, or false if it is unknown.
func (m ManufacturerData) ManufacturerName() (string, bool) {
	return ManufacturerName(m.ManufacturerID)
}

// BoardTypeName returns the board type name, or false if it is unknown.
func (m ManufacturerData) BoardTypeName() (string, bool) {
	return BoardTypeName(m.ManufacturerID, m.BoardType)
}

// RefreshMode selects how a display refreshes.
type RefreshMode uint8

// Refresh modes.
const (
	RefreshFull    RefreshMode = 0 // normal full-screen update
	RefreshFast    RefreshMode = 1 // panel-specific reduced-flash refresh
	RefreshPartial RefreshMode = 2 // true partial update, if the panel supports it
)

// Transmission mode bits of DisplayConfig.TransmissionModes.
const (
	TransmissionStreamingDecompression = 0x01
	TransmissionZip                    = 0x02
	TransmissionPipeWrite              = 0x10
)

// SupportsStreamingDecompression reports bit 0x01: the firmware inflates uploads in a stream.
func (d DisplayConfig) SupportsStreamingDecompression() bool {
	return d.TransmissionModes&TransmissionStreamingDecompression != 0
}

// SupportsZip reports bit 0x02: the pre-2.0 buffered ZIP upload.
func (d DisplayConfig) SupportsZip() bool { return d.TransmissionModes&TransmissionZip != 0 }

// SupportsZlib reports whether the display takes a zlib frame, by the buffered
// ZIP upload or by streaming decompression. Only then send a compressed frame.
func (d DisplayConfig) SupportsZlib() bool {
	return d.SupportsZip() || d.SupportsStreamingDecompression()
}

// SupportsPipeWrite reports bit 0x10: sliding-window PIPE_WRITE.
func (d DisplayConfig) SupportsPipeWrite() bool {
	return d.TransmissionModes&TransmissionPipeWrite != 0
}

// RotationDegrees returns the rotation in degrees. The firmware stores an index
// (0..3); the values 90 and 180 are also read as degrees. It returns false for other values.
func (d DisplayConfig) RotationDegrees() (int, bool) {
	switch d.Rotation {
	case 0, 1, 2, 3:
		return int(d.Rotation) * 90, true
	case 90, 180:
		return int(d.Rotation), true
	}
	return 0, false
}

// Capabilities is the display information that an image upload needs.
type Capabilities struct {
	Width, Height uint16
	ColorScheme   ColorScheme
	Rotation      int // degrees; 0 when the stored value is unknown
	PanelICType   uint16
	// BWRYCodes is the BWRY palette index to panel code map from the 0xB1 packet
	// of the display. Nil means the built-in table.
	BWRYCodes *[4]uint8
}

// Capabilities returns the capabilities of the first display.
func (c *Config) Capabilities() (Capabilities, error) {
	if len(c.Displays) == 0 {
		return Capabilities{}, errors.New("config has no display information")
	}
	d := c.Displays[0]
	cs := ColorScheme(d.ColorScheme)
	if !cs.Valid() {
		return Capabilities{}, fmt.Errorf("invalid color scheme value: %d", d.ColorScheme)
	}
	rot, _ := d.RotationDegrees()
	caps := Capabilities{Width: d.PixelWidth, Height: d.PixelHeight, ColorScheme: cs, Rotation: rot, PanelICType: d.PanelICType}
	for _, p := range c.DisplayPanels() {
		if p.InstanceNumber == d.InstanceNumber {
			caps.BWRYCodes = &p.CodeMap
			break
		}
	}
	return caps, nil
}
