package advert

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"slices"
	"testing"
)

// payloadOf gives the payload bytes that the fields of a stand for.
func payloadOf(a Advertisement) []byte {
	if a.Format == FormatLegacy {
		b := binary.LittleEndian.AppendUint16(slices.Clone(LegacyPrefix), uint16(a.BatteryMV))
		return append(b, byte(int8(a.TemperatureC)), byte(a.LoopCounter))
	}
	status := byte(a.BatteryMV/10>>8) | byte(a.LoopCounter)<<4
	for bit, set := range map[byte]bool{2: a.RebootFlag, 4: a.ClaimMode, 8: a.SessionRequired} {
		if set {
			status |= bit
		}
	}
	return append(slices.Clone(a.DynamicData), byte((a.TemperatureC+40)*2), byte(a.BatteryMV/10), status)
}

// slotBytes gives the bytes that the button, touch and SHT40 slots of a at i stand for, and nil
// for a slot that a does not have. The top 3 bits of an SHT40 slot have no meaning.
func slotBytes(a Advertisement, i int) (button, touch, sht40 []byte) {
	if e, ok := a.ButtonEvent(i); ok {
		button = []byte{byte(e.ButtonID) | byte(e.PressCount)<<3}
		if e.Pressed {
			button[0] |= 0x80
		}
	}
	if e, ok := a.TouchEvent(i); ok {
		touch = binary.LittleEndian.AppendUint16([]byte{byte(e.ContactCount) | byte(e.TrackID)<<4}, uint16(e.X))
		touch = binary.LittleEndian.AppendUint16(touch, uint16(e.Y))
	}
	if r, ok := a.SHT40(i); ok {
		word := uint32(math.Round(r.HumidityPercent*10)) | uint32(math.Round(r.TemperatureC*10)+400)<<10
		sht40 = binary.LittleEndian.AppendUint32(nil, word)[:3]
	}
	return button, touch, sht40
}

// FuzzParse makes the payload again from the fields and the slots, and compares it with the input.
func FuzzParse(f *testing.F) {
	b, err := os.ReadFile("testdata/advert_golden.json")
	if err != nil {
		f.Fatal(err)
	}
	var g struct {
		Adverts []struct{ Input string }
	}
	if err := json.Unmarshal(b, &g); err != nil || len(g.Adverts) == 0 {
		f.Fatalf("no seeds: %v", err)
	}
	for _, a := range g.Adverts {
		in, err := hex.DecodeString(a.Input)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(in)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		p, named := bytes.CutPrefix(data, []byte{0x46, 0x24})
		withCompanyID := named && (len(p) == LegacyLength || len(p) == V1Length)
		if !withCompanyID {
			p = data
		}
		a, err := Parse(data)
		if err != nil {
			valid := len(p) >= V1Length || len(p) >= LegacyLength && bytes.HasPrefix(p, LegacyPrefix)
			if valid {
				t.Fatalf("refused % x: %v", data, err)
			}
			return
		}
		wantRaw, wantDyn := LegacyLength, 0
		if a.Format == FormatV1 {
			wantRaw, wantDyn = V1Length, 11
		}
		if len(a.Raw) != wantRaw || len(a.DynamicData) != wantDyn {
			t.Fatalf("%s: Raw %d bytes, DynamicData %d bytes", a.Format, len(a.Raw), len(a.DynamicData))
		}
		if !bytes.Equal(a.Raw, p[:wantRaw]) || !bytes.Equal(payloadOf(a), a.Raw) {
			t.Fatalf("% x gives Raw % x and %+v", data, a.Raw, a)
		}
		a.AwaitingClaim()
		if slots := !a.Unconfigured() && wantDyn > 0; (a.ButtonEvents() != nil) != slots {
			t.Fatalf("% x: ButtonEvents %v, want slots %v", data, a.ButtonEvents(), slots)
		}
		for i := -1; i <= 12; i++ {
			button, touch, sht40 := slotBytes(a, i)
			if sht40 != nil {
				sht40[2] |= a.DynamicData[i+2] & 0xe0
			}
			for _, b := range [][]byte{button, touch, sht40} {
				if b != nil && !bytes.Equal(b, a.DynamicData[i:][:len(b)]) {
					t.Fatalf("% x: a slot at %d gives % x", data, i, b)
				}
			}
		}
		for chem := 0; chem <= ChemistrySeeedLiIon+1; chem++ {
			pct, ok := VoltageToPercent(a.BatteryMV, chem)
			percentOutOfRange := ok && (pct < 0 || pct > 100)
			if percentOutOfRange {
				t.Fatalf("VoltageToPercent(%d, %d) = %d", a.BatteryMV, chem, pct)
			}
		}
	})
}
