package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type goldenCase struct {
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	RequireDisplay bool   `json:"require_display"`
	ParseError     string `json:"parse_error"`
	ImportError    string `json:"import_error"`
}

var exportedAt = regexp.MustCompile(`"exported_at": "[^"]*"`)

func readGolden(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func checkErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got no error, want %q", want)
	}
	if !strings.HasSuffix(strings.ToLower(err.Error()), strings.ToLower(want)) {
		t.Fatalf("got error %q, want %q", err, want)
	}
}

func checkBytes(t *testing.T, what string, got []byte, err error, want []byte) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs:\n got %x\nwant %x", what, got, want)
	}
}

func TestGolden(t *testing.T) {
	var cases []goldenCase
	if err := json.Unmarshal(readGolden(t, "cases.json"), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 35 {
		t.Fatalf("got %d golden cases, want 35", len(cases))
	}
	for _, gc := range cases {
		t.Run(gc.Name, func(t *testing.T) {
			if gc.Kind == "import" {
				c, err := ImportJSON(readGolden(t, gc.Name+".import.json"))
				if gc.ImportError != "" {
					checkErr(t, err, gc.ImportError)
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := Serialize(c)
				checkBytes(t, "import", got, err, readGolden(t, gc.Name+".import.bin"))
				return
			}

			c, err := Parse(readGolden(t, gc.Name+".input.bin"), gc.RequireDisplay)
			if gc.ParseError != "" {
				checkErr(t, err, gc.ParseError)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := Serialize(c)
			checkBytes(t, "serialize", got, err, readGolden(t, gc.Name+".serialized.bin"))

			wantJSON := readGolden(t, gc.Name+".export.json")
			gotJSON, err := ExportJSON(c)
			if err != nil {
				t.Fatal(err)
			}
			if !exportedAt.Match(gotJSON) {
				t.Fatal("export has no exported_at field")
			}
			fixed := exportedAt.ReplaceAll(gotJSON, []byte(`"exported_at": "2026-01-01T00:00:00.000Z"`))
			if !bytes.Equal(fixed, wantJSON) {
				t.Fatalf("export differs:\n got %s\nwant %s", fixed, wantJSON)
			}

			back, err := ImportJSON(wantJSON)
			if gc.ImportError != "" {
				checkErr(t, err, gc.ImportError)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err = Serialize(back)
			checkBytes(t, "json round trip", got, err, readGolden(t, gc.Name+".json_roundtrip.bin"))
		})
	}
}

func TestValidate(t *testing.T) {
	c, err := Parse(readGolden(t, "minimal.input.bin"), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	noDisplay := *c
	noDisplay.Displays = nil
	if err := noDisplay.Validate(); err == nil || err.Error() != "config must have at least one display" {
		t.Fatalf("no display: got %v", err)
	}
	for name, drop := range map[string]func(*Config){
		"system":       func(c *Config) { c.System = nil },
		"manufacturer": func(c *Config) { c.Manufacturer = nil },
		"power":        func(c *Config) { c.Power = nil },
	} {
		without := *c
		drop(&without)
		if err := without.Validate(); err == nil || err.Error() != "config missing required packets: "+name {
			t.Errorf("validate with no %s: got %v", name, err)
		}
		if b, err := Serialize(&without); err == nil {
			t.Errorf("serialize with no %s: got %d bytes, want an error", name, len(b))
		}
	}
	empty := Config{Displays: c.Displays}
	if err := empty.Validate(); err == nil || err.Error() != "config missing required packets: system, manufacturer, power" {
		t.Fatalf("no packets: got %v", err)
	}
}

func TestKeyRedacted(t *testing.T) {
	c, err := Parse(readGolden(t, "full.input.bin"), true)
	if err != nil {
		t.Fatal(err)
	}
	key := c.Security.EncryptionKey
	if key != EncryptionKey([16]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}) {
		t.Fatal("parse did not read the key")
	}
	keyHex := hex.EncodeToString(key[:])
	for _, verb := range []string{"%v", "%+v", "%#v", "%x", "%X", "%s", "%d", "%q"} {
		for _, v := range []any{key, *c.Security, c.Security, *c} {
			out := fmt.Sprintf(verb, v)
			leaksKey := strings.Contains(strings.ToLower(out), keyHex) || strings.Contains(out, "0 1 2 3 4 5") ||
				strings.Contains(out, "0x0, 0x1, 0x2")
			if leaksKey {
				t.Fatalf("%s prints the key: %s", verb, out)
			}
		}
	}
}

func TestWifiPasswordRedacted(t *testing.T) {
	c, err := Parse(readGolden(t, "full.input.bin"), true)
	if err != nil {
		t.Fatal(err)
	}
	const pw = "hunter22"
	if cString(c.Wifi.Password[:]) != pw {
		t.Fatal("parse did not read the password")
	}
	pwHex := hex.EncodeToString([]byte(pw))
	for _, verb := range []string{"%v", "%+v", "%#v", "%x", "%X", "%s", "%d", "%q"} {
		for _, v := range []any{c.Wifi.Password, *c.Wifi, c.Wifi, *c} {
			out := fmt.Sprintf(verb, v)
			leaksPassword := strings.Contains(out, pw) || strings.Contains(strings.ToLower(out), pwHex) ||
				strings.Contains(out, "104 117 110") || strings.Contains(out, "0x68, 0x75, 0x6e")
			if leaksPassword {
				t.Fatalf("%s prints the password: %s", verb, out)
			}
		}
	}
}

func TestCapabilities(t *testing.T) {
	c, err := Parse(readGolden(t, "bwry_code_map.input.bin"), true)
	if err != nil {
		t.Fatal(err)
	}
	caps, err := c.Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	notBWRY800x480 := caps.Width != 800 || caps.Height != 480 || caps.ColorScheme != ColorBWRY || caps.PanelICType != 0x1D ||
		caps.Rotation != 0 || caps.BWRYCodes == nil || *caps.BWRYCodes != [4]uint8{0, 1, 3, 2}
	if notBWRY800x480 {
		t.Fatalf("got %+v codes %v", caps, caps.BWRYCodes)
	}

	c, err = Parse(readGolden(t, "full.input.bin"), true)
	if err != nil {
		t.Fatal(err)
	}
	caps, err = c.Capabilities()
	notRotatedBWRY := err != nil || caps.Rotation != 90 || caps.BWRYCodes != nil || caps.ColorScheme.String() != "BWRY"
	if notRotatedBWRY {
		t.Fatalf("got %+v, %v", caps, err)
	}
	d := c.Displays[0]
	missingFlag := !d.SupportsStreamingDecompression() || !d.SupportsZip() || !d.SupportsPipeWrite() || d.PartialUpdateSupport != 1
	if missingFlag {
		t.Fatalf("display flags: %+v", d)
	}

	c, _ = Parse(readGolden(t, "edge_values.input.bin"), true)
	if _, err := c.Capabilities(); err == nil || err.Error() != "invalid color scheme value: 200" {
		t.Fatalf("got %v", err)
	}
}

func TestNames(t *testing.T) {
	m := ManufacturerData{ManufacturerID: 1, BoardType: 6}
	if n, _ := m.ManufacturerName(); n != "Seeed Studio" {
		t.Fatal(n)
	}
	if n, _ := m.BoardTypeName(); n != "EE05" {
		t.Fatal(n)
	}
	if _, ok := BoardTypeName(3, 7); ok {
		t.Fatal("Solum board 7 must be unknown")
	}
	if ColorScheme(9).String() != "ColorScheme(9)" {
		t.Fatal(ColorScheme(9).String())
	}
}

func TestCString(t *testing.T) {
	for in, want := range map[string]string{
		"\xe2\x98":      "�",
		"\xed\xa0\x80":  "���",
		"\xf0\x9f\x98x": "�x",
		"a\xffb\x00c":   "a�b",
		"\xef\xbf\xbd":  "�",
		"\xc0\xaf":      "��",
	} {
		if got := cString([]byte(in)); got != want {
			t.Errorf("cString(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSerializeRefusesConfigAboveFirmwareChunks(t *testing.T) {
	c, err := Parse(readGolden(t, "bg22_fixture.input.bin"), false)
	if err != nil {
		t.Fatal(err)
	}
	c.UnparsedTail = nil
	base, err := Serialize(c)
	if err != nil {
		t.Fatal(err)
	}
	for size, ok := range map[int]bool{4000: true, 4001: false} {
		c.UnparsedTail = make([]byte, size-len(base))
		if _, err := Serialize(c); (err == nil) != ok {
			t.Errorf("config of %d bytes: error %v, want ok %v (the firmware takes 20 chunks of 200 bytes)", size, err, ok)
		}
	}
}

func TestSerializeKeepsAtMostFourOfAType(t *testing.T) {
	c, err := Parse(readGolden(t, "five_displays_truncated.input.bin"), true)
	if err != nil || len(c.Displays) != maxInstances {
		t.Fatalf("%d displays, %v; want the 4 that Python kept", len(c.Displays), err)
	}
	c.Displays = append(c.Displays, c.Displays[0])
	got, err := Serialize(c)
	checkBytes(t, "serialize", got, err, readGolden(t, "five_displays_truncated.serialized.bin"))
}

func TestRotationDegreesReadsDegrees(t *testing.T) {
	for raw, want := range map[uint8]int{0: 0, 1: 90, 2: 180, 3: 270, 90: 90, 180: 180} {
		if got, ok := (DisplayConfig{Rotation: raw}).RotationDegrees(); !ok || got != want {
			t.Errorf("rotation byte %d: %d, %v; want %d, as Python Rotation(raw)", raw, got, ok, want)
		}
	}
	if _, ok := (DisplayConfig{Rotation: 45}).RotationDegrees(); ok {
		t.Error("rotation byte 45 was read")
	}
}

func TestSupportsZlib(t *testing.T) {
	for modes, want := range map[uint8]bool{0: false, TransmissionStreamingDecompression: true, TransmissionZip: true,
		TransmissionPipeWrite: false, TransmissionPipeWrite | TransmissionZip: true} {
		if got := (DisplayConfig{TransmissionModes: modes}).SupportsZlib(); got != want {
			t.Errorf("modes 0x%02x: %v, want %v", modes, got, want)
		}
	}
}

func TestShortDriveBodiesAreRefused(t *testing.T) {
	lut := func(b []byte) bool { _, ok := parseDisplayLUT(b); return ok }
	cal := func(b []byte) bool { _, ok := parseDisplayCalibration(b); return ok }
	panel := func(b []byte) bool { _, ok := parseDisplayPanel(b); return ok }
	entries := append([]byte{0, 0, 0, 1}, make([]byte, 8)...)
	sleep := append(make([]byte, 12), 2, 0xAA, 0xBB)
	for _, c := range []struct {
		name  string
		parse func([]byte) bool
		body  []byte
	}{{"0xAF", lut, make([]byte, 4)}, {"0xB0", cal, entries}, {"0xB0 header", cal, make([]byte, 4)},
		{"0xB1", panel, sleep}, {"0xB1 header", panel, make([]byte, 13)}} {
		if !c.parse(c.body) || c.parse(c.body[:len(c.body)-1]) {
			t.Errorf("%s: want the whole body read and one byte less refused", c.name)
		}
	}
}

func TestDisplayModeKeepsAtMost8Passes(t *testing.T) {
	b := make([]byte, 37)
	b[15] = 20
	m, ok := parseDisplayMode(b)
	notCappedAt8 := !ok || len(m.LUTSlots) != 8 || len(m.VSN1) != 8
	if notCappedAt8 {
		t.Fatalf("20 passes: %v, %d LUT slots, %d VSN1; want 8 and 8", ok, len(m.LUTSlots), len(m.VSN1))
	}
}

func TestUnknownRotationGivesZeroCapability(t *testing.T) {
	c := &Config{Displays: []DisplayConfig{{Rotation: 45}}}
	if caps, err := c.Capabilities(); err != nil || caps.Rotation != 0 {
		t.Fatalf("rotation byte 45: %d degrees, %v; want 0", caps.Rotation, err)
	}
}

func TestUnknownFields(t *testing.T) {
	doc := []byte(`{"packets": [
		{"id": "32", "fields": {"cs_pin_2": "1", "reserved_pin_2": "2", "frame_shape": "7", "": "5"}},
		{"id": 37, "fields": {"inputpin1": "1", "reserved_pin_8": "2", "input_flags": "1", "isused": "1", "new_pin": "3"}},
		{"id": "42", "fields": {"reserved_pin_1": "1"}},
		{"id": "45", "fields": {"flags": "1"}}, {"id": "45"}]}`)
	want := []string{"binary_input.new_pin", "display.", "display.frame_shape", "packet 45"}
	if got := UnknownFields(doc); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, name := range []string{"src/old_names.json", "edge_values.export.json", "everything_kept.export.json"} {
		if got := UnknownFields(readGolden(t, name)); len(got) != 0 {
			t.Errorf("%s: unknown fields %q", name, got)
		}
	}
}

func TestManufacturerNames(t *testing.T) {
	for id, want := range []string{"DIY", "Seeed Studio", "Waveshare", "Solum", "OpenDisplay", "Soldered Electronics", "Good Display", "RockBase IoT", "paperlesspaper"} {
		if got, ok := ManufacturerName(uint16(id)); got != want || !ok {
			t.Errorf("manufacturer %d: %q, want %q as py-opendisplay 8.16.0", id, got, want)
		}
	}
}

func TestUnknownFieldsNamesPacketsAboveTheLimit(t *testing.T) {
	const pkt = `{"id":"32","fields":{}}`
	doc := func(n int) []byte {
		return []byte(`{"packets":[` + strings.TrimSuffix(strings.Repeat(pkt+",", n), ",") + `]}`)
	}
	if got := UnknownFields(doc(maxInstances)); len(got) != 0 {
		t.Errorf("4 displays: %q, want nothing", got)
	}
	if got := UnknownFields(doc(maxInstances + 2)); !slices.Equal(got, []string{"display 5", "display 6"}) {
		t.Errorf("6 displays: %q, want the two that Serialize drops", got)
	}
}
