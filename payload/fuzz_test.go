package payload

import (
	"encoding/hex"
	"testing"
)

// seedHex adds each hex string to the corpus of f.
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
		if err == nil && (v.SHA == "" || len(v.SHA) != int(data[4])) {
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
			return // a parsed value can fail Validate
		}
		again, err := ParseLedFlash(out)
		if err != nil || again != c {
			t.Fatalf("round trip: %+v, %+v, %v", c, again, err)
		}
	})
}
