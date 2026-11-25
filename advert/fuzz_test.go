package advert

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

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
		a, err := Parse(data)
		if err != nil {
			return
		}
		wantRaw, wantDyn := LegacyLength, 0
		if a.Format == FormatV1 {
			wantRaw, wantDyn = V1Length, 11
		}
		if len(a.Raw) != wantRaw || len(a.DynamicData) != wantDyn {
			t.Fatalf("%s: Raw %d bytes, DynamicData %d bytes", a.Format, len(a.Raw), len(a.DynamicData))
		}
		// Every reader of the parsed value must hold for any start byte.
		a.AwaitingClaim()
		a.Unconfigured()
		a.ButtonEvents()
		for i := -1; i <= 12; i++ {
			a.ButtonEvent(i)
			a.TouchEvent(i)
			a.SHT40(i)
		}
		for chem := 0; chem <= ChemistrySeeedLiIon+1; chem++ {
			if pct, ok := VoltageToPercent(a.BatteryMV, chem); ok && (pct < 0 || pct > 100) {
				t.Fatalf("VoltageToPercent(%d, %d) = %d", a.BatteryMV, chem, pct)
			}
		}
	})
}
