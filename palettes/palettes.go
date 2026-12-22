// Package palettes holds the e-paper palettes that py-opendisplay ships and picks the
// palette for a display. It is a port of py-opendisplay's display_palettes.py.
//
// Panel IC types and colour schemes are plain ints, as the firmware sends them. Pass a
// negative panel type when the panel is unknown (Python None).
package palettes

import (
	"embed"
	"fmt"

	"github.com/cr2007/go-opendisplay/dither"
)

//go:embed files/*.json
var files embed.FS

// Colour scheme wire values (enum ColorScheme in opendisplay-protocol).
const (
	Mono        = 0
	BWR         = 1
	BWY         = 2
	BWRY        = 3
	BWGBRY      = 4
	Grayscale4  = 5
	Grayscale16 = 6
	SevenColor  = 7
	BWGBRYSplit = 8 // same inks as BWGBRY; only the plane packing differs
)

var idealFiles = map[int]string{
	Mono:        "ideal_mono.json",
	BWR:         "ideal_bwr.json",
	BWY:         "ideal_bwy.json",
	BWRY:        "ideal_bwry.json",
	BWGBRY:      "ideal_bwgbry.json",
	BWGBRYSplit: "ideal_bwgbry.json",
	SevenColor:  "ideal_seven_color.json",
	Grayscale4:  "ideal_grayscale_4.json",
	Grayscale16: "ideal_grayscale_16.json",
}

var measuredFiles = map[[2]int]string{
	{35, BWGBRY}:      "spectra6_7in3_v2.json",
	{66, BWGBRYSplit}: "spectra6_7in3_v2.json",
	{55, BWRY}:        "ep397yr_bwry.json",
}

// Load parses one of the embedded palette files, for example "ideal_bwr.json".
func Load(name string) (dither.Palette, error) {
	data, err := files.ReadFile("files/" + name)
	if err != nil {
		return dither.Palette{}, fmt.Errorf("palettes: no palette file %q", name)
	}
	return dither.LoadPalette(data)
}

func fileFor(panel, scheme int, useMeasured bool) (string, error) {
	ideal, ok := idealFiles[scheme]
	if !ok {
		return "", fmt.Errorf("invalid color scheme value: %d", scheme)
	}
	if m, ok := measuredFiles[[2]int{panel, scheme}]; ok && useMeasured {
		return m, nil
	}
	return ideal, nil
}

// ForDisplay returns the palette to dither to for a display: the measured palette for the
// panel and scheme when one exists and useMeasured is true, else the scheme's idealised
// palette. It returns an error for an unknown colour scheme.
func ForDisplay(panel, scheme int, useMeasured bool) (dither.Palette, error) {
	name, err := fileFor(panel, scheme, useMeasured)
	if err != nil {
		return dither.Palette{}, err
	}
	return Load(name)
}

var panels4Gray = map[int]bool{
	0x0008: true,
	0x0015: true,
	0x0016: true,
	0x0018: true,
	0x0028: true,
	0x002F: true,
	0x0031: true,
	0x003C: true,
	0x0043: true,
	0x0044: true,
	0x0046: true,
	0x0048: true,
	0x004C: true,
}

// Supports4Gray reports whether the panel IC type supports 4-gray mode (PANELS_4GRAY).
func Supports4Gray(panel int) bool { return panels4Gray[panel] }

// Gray4Codes returns the 4-gray table for a panel, from bb_epaper's pColorLookup. Index
// is the dither level (0 = black to 3 = white); value is the 2-bit code in the panel's
// two controller planes (plane0 = bit 0, plane1 = bit 1).
func Gray4Codes(panel int) [4]int {
	switch panel {
	case 0x0028, 0x0048:
		return [4]int{3, 2, 1, 0}
	}
	return [4]int{3, 1, 2, 0}
}

// BWRYCodes returns the BWRY palette index to stored 2-bit code table for a panel. The dither
// palette order is black 0, white 1, yellow 2, red 3. Panel 0x001D (EP29YR_128x296) uses
// u8Colors_4clr, so yellow and red swap on the wire. 0x001E is listed the same way in
// bb_epaper, but on hardware (Solum M3 2.7") the identity order is correct.
func BWRYCodes(panel int) [4]int {
	if panel == 0x001D {
		return [4]int{0, 1, 3, 2}
	}
	return [4]int{0, 1, 2, 3}
}
