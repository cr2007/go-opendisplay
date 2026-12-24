package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var pinTypes = []byte{
	PacketSystem, PacketManufacturer, PacketPower, PacketDisplay, PacketLED, PacketSensor, PacketDataBus,
	PacketBinaryInput, PacketWifi, PacketSecurity, PacketTouch, PacketPassiveBuzzer, PacketNFC, PacketFlash,
	PacketDataExtended,
}

var pinValues = []string{
	`"0x1ff"`, `255`, `256`, `65535`, `65536`, `4294967296`, `281474976710656`, `-1`, `"-1"`, `"0X10"`,
	`" 7 "`, `"zz"`, `null`, `true`, `false`, `0`, `1.5`, `""`, `"0x"`, `"0x123"`, `"abc"`, `[1]`, `{}`, `"\u00e9"`,
	`"abcdefghijklmnopqrstuvwxyz0123456789ABCD"`, `"abcdefghijklmnopqrstuvwxyz012345"`,
	`"0x00112233445566778899aabbccddeeff"`, `"00112233445566778899aabbccddeeff"`,
}

// TestJSONFieldsPinned compares the export of random packet bodies and the
// import of edge values in each field with testdata/json_fields.golden.
// UPDATE_GOLDEN=1 writes the file.
func TestJSONFieldsPinned(t *testing.T) {
	var lines []string
	for _, typ := range pinTypes {
		lines = append(lines, pinPacket(t, typ)...)
	}
	got := strings.Join(lines, "\n") + "\n"
	path := filepath.Join("testdata", "json_fields.golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := strings.Split(string(readGolden(t, "json_fields.golden")), "\n")
	for i, line := range strings.Split(got, "\n") {
		if i >= len(want) || line != want[i] {
			t.Fatalf("line %d differs:\n got %s\nwant %s", i+1, line, want[min(i, len(want)-1)])
		}
	}
	if len(want) != len(lines)+1 {
		t.Fatalf("got %d lines, want %d", len(lines)+1, len(want))
	}
}

// pinPacket gives the golden lines of packet type typ: the export of four
// random bodies, then a hash of the import of each pinValues item in each field.
func pinPacket(t *testing.T, typ byte) []string {
	// Step 1: export random bodies.
	var lines []string
	var keys []string
	for k := range 4 {
		body := make([]byte, packetSizes[typ])
		r := rand.New(rand.NewPCG(uint64(typ), uint64(k)))
		for i := range body {
			body[i] = byte(r.Uint32())
		}
		c := &Config{System: &SystemConfig{}, Manufacturer: &ManufacturerData{}, Power: &PowerOption{}}
		c.addPacket(typ, body)
		out, err := ExportJSON(c)
		if err != nil {
			t.Fatal(err)
		}
		keys = pinKeys(t, out, typ)
		lines = append(lines, fmt.Sprintf("%d export %d %s", typ, k, pinHash(exportedAt.ReplaceAll(out, nil))))
	}
	// Step 2: import each value in each field, then all fields at once.
	for _, key := range keys {
		var res []string
		for _, v := range pinValues {
			res = append(res, pinImport(typ, fmt.Sprintf(`{%q: %s}`, key, v)))
		}
		lines = append(lines, fmt.Sprintf("%d %s %s", typ, key, pinHash([]byte(strings.Join(res, "\n")))))
		t.Logf("%d %s: %s", typ, key, strings.Join(res, " | "))
	}
	lines = append(lines, fmt.Sprintf("%d (none) %s", typ, pinImport(typ, `{}`)))
	for _, v := range []string{`"zz"`, `"0x1ff"`, `65536`, `-1`} {
		all := make([]string, len(keys))
		for i, key := range keys {
			all[i] = fmt.Sprintf("%q: %s", key, v)
		}
		lines = append(lines, fmt.Sprintf("%d (all %s) %s", typ, v, pinImport(typ, "{"+strings.Join(all, ", ")+"}")))
	}
	lines = append(lines, fmt.Sprintf("%d (twice) %s", typ, pinImport(typ, fmt.Sprintf(`{%q: 1}`, keys[0]), fmt.Sprintf(`{%q: 2}`, keys[0]))))
	return lines
}

// pinKeys gives the sorted field keys of packet typ in the export out.
func pinKeys(t *testing.T, out []byte, typ byte) []string {
	var doc struct {
		Packets []struct {
			ID     string         `json:"id"`
			Fields map[string]any `json:"fields"`
		} `json:"packets"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	for _, p := range doc.Packets {
		if p.ID == fmt.Sprint(typ) {
			var keys []string
			for k := range p.Fields {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			return keys
		}
	}
	t.Fatalf("export has no packet %d", typ)
	return nil
}

// pinImport imports the required packets and one packet typ for each JSON
// fields object. It gives the error or a hash of the serialized config.
func pinImport(typ byte, fields ...string) string {
	doc := `{"packets": [{"id": 1}, {"id": 2}, {"id": 4}, {"id": 32}`
	for _, f := range fields {
		doc += fmt.Sprintf(`, {"id": %d, "fields": %s}`, typ, f)
	}
	c, err := ImportJSON([]byte(doc + "]}"))
	if err != nil {
		return "e:" + err.Error()
	}
	out, err := Serialize(c)
	if err != nil {
		return "x:" + err.Error()
	}
	return "s:" + pinHash(out)
}

// pinHash gives the first 12 hex digits of the SHA-256 of b.
func pinHash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}
