package dither

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"math"
	"slices"
	"strconv"
)

// Palette is a validated e-paper palette (palette.rs and palette_file.rs). Each entry has
// its appearance on the panel (CIELAB D65, normalised to the panel's white) and, for a
// pure ink, a name and the nominal sRGB colour that requests it. An entry's position is
// the index that Dither writes.
type Palette struct {
	entries []paletteEntry
	srgb    [][3]uint8
}

type paletteEntry struct {
	appearance lab
	name       string
	nominal    [3]uint8
}

// isInk reports whether e has a name. An entry with no name is not an ink.
func (e paletteEntry) isInk() bool { return e.name != "" }

const whiteTolerance = 0.5

// appearance reads the Lab "appearance" of entry i: exactly 3 numbers.
func appearance(a []*float64, i int) (lab, error) {
	if len(a) != 3 || slices.Contains(a, nil) {
		return lab{}, fmt.Errorf(`invalid palette file: entry %d needs an "appearance" of 3 numbers`, i)
	}
	return lab{*a[0], *a[1], *a[2]}, nil
}

// LoadPalette parses an "epaper-palette" version 1 JSON document. Unknown keys are ignored.
func LoadPalette(data []byte) (Palette, error) {
	// Step 1: check the format and the version.
	var head struct {
		Format  string          `json:"format"`
		Version json.RawMessage `json:"version"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return Palette{}, fmt.Errorf("invalid palette file: %w", err)
	}
	if head.Format != "epaper-palette" {
		return Palette{}, fmt.Errorf("not an epaper-palette file (format is %q)", head.Format)
	}
	version, err := strconv.ParseUint(string(bytes.TrimSpace(head.Version)), 10, 64)
	if err != nil {
		return Palette{}, errors.New(`invalid palette file: missing or non-integer "version"`)
	}
	if version != 1 {
		return Palette{}, fmt.Errorf("unsupported palette file version %d", version)
	}
	// Step 2: decode the entries.
	var file struct {
		Entries []struct {
			Appearance []*float64 `json:"appearance"`
			Name       *string    `json:"name"`
			Nominal    *string    `json:"nominal"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return Palette{}, fmt.Errorf("invalid palette file: %w", err)
	}
	if file.Entries == nil {
		return Palette{}, errors.New(`invalid palette file: missing field "entries"`)
	}
	// Step 3: check each entry and build the palette.
	entries := make([]paletteEntry, len(file.Entries))
	for i, e := range file.Entries {
		if entries[i].appearance, err = appearance(e.Appearance, i); err != nil {
			return Palette{}, err
		}
		switch {
		case (e.Name == nil) != (e.Nominal == nil):
			return Palette{}, fmt.Errorf("invalid palette file: entry %d needs both a name and a nominal, or neither", i)
		case e.Name != nil:
			if *e.Name == "" {
				return Palette{}, fmt.Errorf("invalid palette file: entry %d has an empty name", i)
			}
			nominal, err := parseNominal(*e.Nominal)
			if err != nil {
				return Palette{}, err
			}
			entries[i].name, entries[i].nominal = *e.Name, nominal
		}
	}
	return newPalette(entries)
}

// parseNominal gives the red, green and blue of a "#rrggbb" string.
func parseNominal(s string) ([3]uint8, error) {
	var c [3]uint8
	if len(s) != 7 || s[0] != '#' {
		return c, fmt.Errorf("nominal colour %q is not #rrggbb", s)
	}
	for i := range c {
		v, err := strconv.ParseUint(s[1+2*i:3+2*i], 16, 8)
		if err != nil {
			return c, fmt.Errorf("nominal colour %q is not #rrggbb", s)
		}
		c[i] = uint8(v)
	}
	return c, nil
}

// newPalette gives the palette of entries. It fails unless there are 2 to 256
// entries with finite appearances and unique ink names and nominals. An entry
// named white must be near L* 100.
func newPalette(entries []paletteEntry) (Palette, error) {
	// Step 1: check the count and the L*a*b* values.
	n := len(entries)
	if n < 2 {
		return Palette{}, fmt.Errorf("a palette needs at least 2 entries, got %d", n)
	}
	if n > 256 {
		return Palette{}, fmt.Errorf("a palette can have at most 256 entries, got %d", n)
	}
	finite := func(v float64) bool { return !math.IsInf(v, 0) && !math.IsNaN(v) }
	for i, e := range entries {
		finiteLab := finite(e.appearance.l) && finite(e.appearance.a) && finite(e.appearance.b)
		if !finiteLab {
			return Palette{}, fmt.Errorf("entry %d has an appearance that is not a finite L*a*b* value", i)
		}
	}
	// Step 2: reject a repeated ink name or nominal.
	names := map[string]bool{}
	for _, e := range entries {
		if e.isInk() && names[e.name] {
			return Palette{}, fmt.Errorf("ink name %q is used by more than one entry", e.name)
		}
		names[e.name] = e.isInk()
	}
	nominals := map[[3]uint8]bool{}
	for _, e := range entries {
		if !e.isInk() {
			continue
		}
		if nominals[e.nominal] {
			return Palette{}, fmt.Errorf("nominal colour #%02x%02x%02x is used by more than one ink", e.nominal[0], e.nominal[1], e.nominal[2])
		}
		nominals[e.nominal] = true
	}
	// Step 3: check the white entry.
	for _, e := range entries {
		if e.name == "white" {
			if d := deltaE76(e.appearance, lab{100, 0, 0}); d > whiteTolerance {
				return Palette{}, fmt.Errorf("the white entry is ΔE %.2f from L* 100, a* = b* = 0; appearances must be normalised to the panel's white", d)
			}
			break
		}
	}
	// Step 4: compute the sRGB of each entry.
	p := Palette{entries: entries, srgb: make([][3]uint8, n)}
	for i, e := range entries {
		p.srgb[i] = labToSRGB(e.appearance)
	}
	return p, nil
}

// Len returns the number of entries.
func (p Palette) Len() int { return len(p.entries) }

// Preview returns the sRGB rendering of each entry's appearance, clamped to gamut. The
// dithering matches against these colours, and a preview should show them.
func (p Palette) Preview() color.Palette {
	out := make(color.Palette, len(p.srgb))
	for i, c := range p.srgb {
		out[i] = color.RGBA{c[0], c[1], c[2], 0xff}
	}
	return out
}

// IndexOf returns the index of the ink with this name.
func (p Palette) IndexOf(name string) (int, bool) {
	for i, e := range p.entries {
		if e.isInk() && e.name == name {
			return i, true
		}
	}
	return 0, false
}
