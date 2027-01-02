package payload

import (
	"bytes"
	"encoding/binary"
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

// FuzzParseFirmwareVersion makes the reply again from the fields. A reply with no patch byte is patch 0.
func FuzzParseFirmwareVersion(f *testing.F) {
	for _, c := range loadGolden(f).FirmwareVersion {
		seedHex(f, c.Input)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := ParseFirmwareVersion(data)
		if err != nil {
			return
		}
		again := append(append([]byte{byte(v.Major), byte(v.Minor), byte(len(v.SHA))}, v.SHA...), byte(v.Patch))
		if !bytes.HasPrefix(append(bytes.Clone(data[2:]), 0), again) {
			t.Fatalf("%x gives %+v", data, v)
		}
	})
}

// FuzzParseIdent makes the reply again from the fields.
func FuzzParseIdent(f *testing.F) {
	for _, c := range loadGolden(f).Ident {
		seedHex(f, c.Input)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := ParseIdent(data)
		if err != nil {
			return
		}
		le := binary.LittleEndian
		again := []byte{byte(d.ProtoMinor), byte(d.FwTarget), byte(len(d.Displays))}
		for _, p := range d.Displays {
			again = le.AppendUint16(le.AppendUint16(le.AppendUint16(again, uint16(p.PanelICType)), uint16(p.PixelWidth)), uint16(p.PixelHeight))
			again = append(again, byte(p.ColorScheme))
		}
		if d.HasTail {
			again = le.AppendUint16(le.AppendUint16(append(again, byte(d.Flags)), uint16(d.MaxConfig)), uint16(d.MaxSeqSteps))
			again = append(append(again, byte(d.Escapes)), d.Extra...)
		}
		if !bytes.Equal(again, data[2:]) {
			t.Fatalf("%x gives %+v", data, d)
		}
	})
}

// FuzzParseLedFlash compares Bytes of the parsed payload with the input. Group byte 0xFF means the same as 0xFE.
func FuzzParseLedFlash(f *testing.F) {
	for _, c := range loadGolden(f).Led.Parse {
		seedHex(f, c.Input)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := ParseLedFlash(data)
		if err != nil {
			return
		}
		want := bytes.Clone(data)
		want[10] = min(want[10], 0xfe)
		if out, err := c.Bytes(); err != nil || !bytes.Equal(out, want) {
			t.Fatalf("%x gives %+v, and that gives %x, %v", data, c, out, err)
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
