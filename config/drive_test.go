package config

import (
	"encoding/hex"
	"encoding/json"
	"testing"
)

func ints(b []uint8) []int {
	out := make([]int, len(b))
	for i, v := range b {
		out[i] = int(v)
	}
	return out
}

// rawPacket gives p in the JSON shape of the golden: its number and hex body.
func rawPacket(p LengthPrefixedPacket) map[string]any {
	return map[string]any{"number": p.Number, "body": hex.EncodeToString(p.Body)}
}

// driveViews gives the drive views of c in the JSON shape of the golden of
// py-opendisplay.
func driveViews(c *Config) map[string]any {
	modes, luts, cals, panels, ctrls := []any{}, []any{}, []any{}, []any{}, []any{}
	for _, m := range c.DisplayModes() {
		modes = append(modes, map[string]any{
			"instance": m.InstanceNumber, "mode_index": m.ModeIndex, "name": m.Name, "color_scheme": m.ColorScheme,
			"passes": m.Passes, "temp_min_c": m.TempMinC, "temp_max_c": m.TempMaxC, "temp_policy": m.TempPolicy,
			"lut_slots": ints(m.LUTSlots), "vsn1": ints(m.VSN1), "sequence": hex.EncodeToString(m.Sequence),
		})
	}
	for _, l := range c.DisplayLUTs() {
		luts = append(luts, map[string]any{
			"instance": l.InstanceNumber, "slot": l.LUTSlot, "crc16": l.CRC16, "data": hex.EncodeToString(l.Data), "crc_valid": l.CRCValid(),
		})
	}
	for _, d := range c.DisplayCalibrations() {
		entries := []any{}
		for _, e := range d.Entries {
			entries = append(entries, map[string]any{"codes": e.Codes, "l": e.LabL, "a": e.LabA, "b": e.LabB})
		}
		cals = append(cals, map[string]any{
			"instance": d.InstanceNumber, "mode_index": d.ModeIndex, "flags": d.Flags, "measured": d.Measured(), "entries": entries,
		})
	}
	for _, p := range c.DisplayPanels() {
		panels = append(panels, map[string]any{
			"instance": p.InstanceNumber, "flags": p.Flags, "busy_idle_level": p.BusyIdleLevel, "busy_timeout_ms": p.BusyTimeoutMs,
			"busy_fixed_delay_ms": p.BusyFixedDelayMs, "code_map": ints(p.CodeMap[:]), "mode_count": p.ModeCount,
			"sleep_sequence": hex.EncodeToString(p.SleepSequence),
		})
	}
	var action any
	if a := c.ActionTable(); a != nil {
		action = rawPacket(*a)
	}
	for _, p := range c.DisplayControllers() {
		ctrls = append(ctrls, rawPacket(p))
	}
	return map[string]any{
		"modes": modes, "luts": luts, "calibrations": cals, "panels": panels, "action_table": action, "controllers": ctrls,
	}
}

// canonJSON gives v as indented JSON after a JSON round trip, so that numbers of
// all Go types compare equal.
func canonJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var back any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	out, err := json.MarshalIndent(back, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestDriveViewsMatchPython(t *testing.T) {
	var golden map[string]map[string]any
	if err := json.Unmarshal(readGolden(t, "drive_views.json"), &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden) != 3 {
		t.Fatalf("got %d drive view cases, want 3", len(golden))
	}
	for name, want := range golden {
		t.Run(name, func(t *testing.T) {
			c := &Config{}
			for _, q := range want["packets"].([]any) {
				m := q.(map[string]any)
				body, err := hex.DecodeString(m["body"].(string))
				if err != nil {
					t.Fatal(err)
				}
				c.LengthPrefixed = append(c.LengthPrefixed, LengthPrefixedPacket{uint8(m["number"].(float64)), uint8(m["type"].(float64)), body})
			}
			delete(want, "packets")
			if got, w := canonJSON(t, driveViews(c)), canonJSON(t, want); got != w {
				t.Fatalf("views differ from py-opendisplay:\n got %s\nwant %s", got, w)
			}
		})
	}
}
