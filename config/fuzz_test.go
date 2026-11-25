package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// seedFiles adds every file that matches pattern to the corpus.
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

// kept reports whether Serialize keeps every packet of c.
func kept(c *Config) bool {
	return len(c.Displays) <= maxInstances && len(c.LEDs) <= maxInstances &&
		len(c.Sensors) <= maxInstances && len(c.DataBuses) <= maxInstances &&
		len(c.BinaryInputs) <= maxInstances && len(c.TouchControllers) <= maxInstances &&
		len(c.Buzzers) <= maxInstances && len(c.NFC) <= maxInstances && len(c.Flash) <= maxInstances
}

// checkRoundTrip checks that Serialize then Parse gives back the same config.
func checkRoundTrip(t *testing.T, c *Config, requireDisplay bool) {
	t.Helper()
	out, err := Serialize(c)
	if err != nil {
		return // too large for the wire
	}
	again, err := Parse(out, requireDisplay)
	if err != nil {
		t.Fatalf("Parse of Serialize output: %v", err)
	}
	if kept(c) && !reflect.DeepEqual(c, again) {
		t.Fatalf("round trip differs:\n got %+v\nwant %+v", again, c)
	}
	// With more than 4 instances Serialize drops some, so only a second pass is stable.
	out2, err := Serialize(again)
	if err != nil || !bytes.Equal(out, out2) {
		t.Fatalf("Serialize is not stable: %x, %x, %v", out, out2, err)
	}
}

// touch calls every reader of a parsed config, to find a panic in a packet decoder.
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
	})
}

func FuzzImportJSON(f *testing.F) {
	for _, pattern := range []string{"testdata/*.import.json", "testdata/*.export.json"} {
		seedFiles(f, pattern, func(b []byte) { f.Add(b) })
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := ImportJSON(data)
		if err != nil {
			return
		}
		touch(t, c)
		Serialize(c) // an error is allowed, a panic is not
	})
}
