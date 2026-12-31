package payload

import (
	"encoding/hex"
	"regexp"
	"strings"
	"testing"
)

func seedHex(f *testing.F, inputs ...string) {
	f.Helper()
	for _, s := range inputs {
		b, err := hex.DecodeString(s)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
}

func FuzzParseFirmwareVersion(f *testing.F) {
	for _, c := range loadGolden(f).FirmwareVersion {
		seedHex(f, c.Input)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := ParseFirmwareVersion(data)
		if err == nil && len(v.SHA) != int(data[4]) {
			t.Fatalf("bad SHA %q for %x", v.SHA, data)
		}
	})
}

func FuzzParseIdent(f *testing.F) {
	for _, c := range loadGolden(f).Ident {
		seedHex(f, c.Input)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := ParseIdent(data)
		if err == nil && len(d.Displays) != int(data[4]) {
			t.Fatalf("%d displays for %x", len(d.Displays), data)
		}
	})
}

func FuzzParseLedFlash(f *testing.F) {
	for _, c := range loadGolden(f).Led.Parse {
		seedHex(f, c.Input)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := ParseLedFlash(data)
		if err != nil {
			return
		}
		out, err := c.Bytes()
		if err != nil {
			return
		}
		again, err := ParseLedFlash(out)
		if err != nil || again != c {
			t.Fatalf("round trip: %+v, %+v, %v", c, again, err)
		}
	})
}

func FuzzMelodyGrammar(f *testing.F) {
	noteRE := regexp.MustCompile(`^([A-G])([#SB])?(-?[0-9]+)([+P])?$`)
	fracRE := regexp.MustCompile(`^/([0-9]+)([.t]*)$`)
	for _, s := range []string{"A4", "C#5", "ES-1P", "BB3+", "B-", "A++", "A4P+", "A#", "", "8", "16.", "4.t", "t", "8x", "\xff4"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		accidental, octave, quarter, ok := splitNote(s)
		m := noteRE.FindStringSubmatch(s)
		if ok != (m != nil) {
			t.Fatalf("splitNote(%q) ok %v, the grammar says %v", s, ok, m != nil)
		}
		if ok {
			sameParts := accidental == m[2] && octave == m[3] && quarter == (m[4] != "")
			if !sameParts {
				t.Fatalf("splitNote(%q) = %q %q %v, want %q", s, accidental, octave, quarter, m[2:])
			}
		}
		_, err := durationMS("/"+s, DefaultMelodyOptions())
		refused := err != nil && strings.HasPrefix(err.Error(), "invalid duration \"")
		if refused == fracRE.MatchString("/"+s) {
			t.Fatalf("duration %q: %v, the grammar says %v", "/"+s, err, !refused)
		}
	})
}
