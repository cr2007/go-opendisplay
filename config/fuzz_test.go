package config

import (
	"bytes"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func seedFiles(f *testing.F, pattern string, add func([]byte)) {
	f.Helper()
	names, err := filepath.Glob(pattern)
	if err != nil || len(names) == 0 {
		f.Fatalf("no seed files for %q: %v", pattern, err)
	}
	for _, name := range names {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		add(b)
	}
}

// checkRoundTrip compares c with Parse of Serialize, after it drops the packets above the limit of
// Serialize. The only good reason for an error is a config above the size limit.
func checkRoundTrip(t *testing.T, c *Config, requireDisplay bool) {
	t.Helper()
	out, err := Serialize(c)
	if err != nil {
		if !strings.Contains(err.Error(), "exceeds maximum") {
			t.Fatalf("Serialize: %v", err)
		}
		return
	}
	for _, typ := range serialOrder {
		if fv := c.packetField(typ); fv.Kind() == reflect.Slice && fv.Len() > maxInstances {
			fv.Set(fv.Slice(0, maxInstances))
		}
	}
	again, err := Parse(out, requireDisplay)
	if err != nil {
		t.Fatalf("Parse of Serialize output: %v", err)
	}
	if !reflect.DeepEqual(c, again) {
		t.Fatalf("round trip differs:\n got %+v\nwant %+v", again, c)
	}
	out2, err := Serialize(again)
	if err != nil || !bytes.Equal(out, out2) {
		t.Fatalf("Serialize is not stable: %x, %x, %v", out, out2, err)
	}
}

func touch(t *testing.T, c *Config) {
	t.Helper()
	c.DisplayModes()
	c.DisplayLUTs()
	c.DisplayCalibrations()
	c.DisplayPanels()
	c.ActionTable()
	c.DisplayControllers()
	if _, err := ExportJSON(c); err != nil {
		t.Fatalf("ExportJSON: %v", err)
	}
}

func FuzzParse(f *testing.F) {
	seedFiles(f, "testdata/*.input.bin", func(b []byte) {
		f.Add(b, true)
		f.Add(b, false)
	})
	f.Fuzz(func(t *testing.T, raw []byte, requireDisplay bool) {
		c, err := Parse(raw, requireDisplay)
		if err != nil {
			return
		}
		touch(t, c)
		checkRoundTrip(t, c, requireDisplay)
	})
}

func FuzzParseTLV(f *testing.F) {
	seedFiles(f, "testdata/*.input.bin", func(b []byte) {
		if len(b) < 5 {
			return
		}
		f.Add(b[3:len(b)-2], b[2], true)
		f.Add(b[3:len(b)-2], b[2], false)
	})
	f.Fuzz(func(t *testing.T, data []byte, version uint8, requireDisplay bool) {
		c, err := ParseTLV(data, version, requireDisplay)
		if err != nil {
			return
		}
		touch(t, c)
		raw := append(append([]byte{0, 0, version}, data...), 0, 0)
		if same, err := Parse(raw, requireDisplay); err != nil || !reflect.DeepEqual(same, c) {
			t.Fatalf("Parse gives %+v, %v\nParseTLV gives %+v", same, err, c)
		}
	})
}

// checkValues compares each number and text of the JSON file data with the field of c that holds it.
// A lowByte field keeps the low 8 bits. A text ends at the first NUL.
func checkValues(t *testing.T, data []byte, c *Config) {
	t.Helper()
	top, _ := decodeAny(data).(map[string]any)
	packets, _ := top["packets"].([]any)
	seen := map[int64]int{}
	// Step 1: Go back from the last packet, because it replaces an earlier one of its type.
	for _, item := range slices.Backward(packets) {
		pkt := item.(map[string]any)
		id, _ := pyIntID(pkt["id"])
		if id != int64(byte(id)) {
			continue
		}
		seen[id]++
		got := c.packetsOf(byte(id))
		if len(got) < seen[id] {
			continue
		}
		// Step 2: Compare the fields.
		fields, _ := pkt["fields"].(map[string]any)
		for _, f := range packetSpecs[id].fields {
			v, inFile := fields[f.key]
			if !inFile || f.field == "" {
				continue
			}
			has := f.text(got[len(got)-seen[id]])
			switch f.kind &^ (lowByte | fitBits) {
			case asText:
				s, _ := pyStr(v)
				if s, _, _ = strings.Cut(s, "\x00"); s != has {
					t.Fatalf("packet %d: %s is %q, want %q", id, f.key, has, s)
				}
			case asHex, asHex2, asDec:
				want, _ := pyInt(v)
				if f.kind&lowByte != 0 {
					want &= 0xff
				}
				if n, _ := pyInt(has); n != want {
					t.Fatalf("packet %d: %s is %s, want %d", id, f.key, has, want)
				}
			}
		}
	}
}

// FuzzImportJSON checks the values of an accepted file, and that Serialize and Parse keep them. For a
// seed above 0, seed and data select a random number for one place of the full file. It starts with
// all packets twice, and with a number above 32 bits in each place.
func FuzzImportJSON(f *testing.F) {
	for _, pattern := range []string{"testdata/*.import.json", "testdata/*.export.json"} {
		seedFiles(f, pattern, func(b []byte) { f.Add(b, uint64(0)) })
	}
	full, err := os.ReadFile("testdata/full.export.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(slices.Concat(full[:bytes.LastIndexByte(full, ']')], []byte(","), full[bytes.IndexByte(full, '[')+1:]), uint64(0))
	places := regexp.MustCompile(`"(0x[0-9a-f]+|[0-9]+)"`).FindAllIndex(full, -1)
	with := func(n int, number string) []byte {
		return slices.Concat(full[:places[n][0]], []byte(number), full[places[n][1]:])
	}
	for n := range places {
		f.Add(with(n, `"0x100000001"`), uint64(0))
	}
	f.Add(full, uint64(1))
	f.Fuzz(func(t *testing.T, data []byte, seed uint64) {
		// Step 1: Make the file.
		if seed > 0 {
			r := rand.New(rand.NewPCG(seed, uint64(crc32.ChecksumIEEE(data))))
			form := []string{`%d`, `"%d"`, `"%#x"`, `-%d`}[r.IntN(4)]
			data = with(r.IntN(len(places)), fmt.Sprintf(form, r.Uint64()>>r.IntN(64)))
		}
		c, err := ImportJSON(data)
		if err != nil {
			return
		}
		touch(t, c)
		// Step 2: Compare the values, then the round trip. Parse can read an unparsed tail as packets.
		checkValues(t, data, c)
		if len(c.UnparsedTail) == 0 {
			checkRoundTrip(t, c, true)
		}
	})
}
