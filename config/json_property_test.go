package config

import (
	"bytes"
	"testing"
	"unicode/utf8"
)

func FuzzJSONExportStable(f *testing.F) {
	seedFiles(f, "testdata/*.input.bin", func(b []byte) { f.Add(b) })
	f.Fuzz(func(t *testing.T, raw []byte) {
		c, err := Parse(raw, true)
		if err != nil {
			return
		}
		first, err := ExportJSON(c)
		cannotRoundTrip := err != nil || bytes.ContainsRune(first, utf8.RuneError) || bytes.Contains(first, []byte(`\ufffd`))
		if cannotRoundTrip {
			return
		}
		back, err := ImportJSON(first)
		if err != nil {
			t.Fatalf("ImportJSON of an ExportJSON file: %v\n%s", err, first)
		}
		again, err := ExportJSON(back)
		if err != nil || !bytes.Equal(exportedAt.ReplaceAll(first, nil), exportedAt.ReplaceAll(again, nil)) {
			t.Fatalf("export, import, export differs (%v):\nfirst %s\nagain %s", err, first, again)
		}
	})
}
