package payload

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type ledSpec struct {
	Mode         int      `json:"mode"`
	Brightness   int      `json:"brightness"`
	Steps        [][4]int `json:"steps"`
	GroupRepeats *int     `json:"group_repeats"`
	Reserved     int      `json:"reserved"`
}

type golden struct {
	Led struct {
		Build []struct {
			ledSpec
			Bytes string `json:"bytes"`
			Error bool   `json:"error"`
		} `json:"build"`
		Parse []struct {
			Input  string   `json:"input"`
			Error  bool     `json:"error"`
			Result *ledSpec `json:"result"`
		} `json:"parse"`
	} `json:"led"`
	Buzzer struct {
		Hz []struct {
			Hz, Result int
		} `json:"hz"`
		Ms []struct {
			Ms, Result int
		} `json:"ms"`
		Notes []struct {
			Name   string `json:"name"`
			Result int    `json:"result"`
			Error  bool   `json:"error"`
		} `json:"notes"`
		Melodies []struct {
			Notes  string         `json:"notes"`
			Opts   map[string]int `json:"opts"`
			Result string         `json:"result"`
			Error  bool           `json:"error"`
		} `json:"melodies"`
		SingleTone []struct {
			Hz      int    `json:"hz"`
			Ms      int    `json:"ms"`
			Repeats int    `json:"repeats"`
			Result  string `json:"result"`
			Error   bool   `json:"error"`
		} `json:"single_tone"`
	} `json:"buzzer"`
	FirmwareVersion []struct {
		Input  string `json:"input"`
		Error  bool   `json:"error"`
		Result *struct {
			Major, Minor, Patch int
			SHA                 string `json:"sha"`
		} `json:"result"`
	} `json:"firmware_version"`
	Ident []struct {
		Input  string `json:"input"`
		Error  bool   `json:"error"`
		Result *struct {
			ProtoMinor  int      `json:"proto_minor"`
			FwTarget    int      `json:"fw_target"`
			Displays    [][4]int `json:"displays"`
			Flags       *int     `json:"flags"`
			MaxConfig   *int     `json:"max_config"`
			MaxSeqSteps *int     `json:"max_seq_steps"`
			Escapes     *int     `json:"escapes"`
			Extra       string   `json:"extra"`
		} `json:"result"`
	} `json:"ident"`
}

func loadGolden(t testing.TB) golden {
	t.Helper()
	b, err := os.ReadFile("testdata/payload_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// checkErr reports a test error when err does not match want, and gives true
// when the case has no result to check.
func checkErr(t *testing.T, name string, err error, want bool) bool {
	t.Helper()
	if (err != nil) != want {
		t.Errorf("%s: err %v, want error %v", name, err, want)
		return true
	}
	return want
}

func TestGoldenLed(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Led.Build {
		cfg := LedFlashConfig{Mode: c.Mode, Brightness: c.Brightness, GroupRepeats: LedRepeatForever, Reserved: c.Reserved}
		if c.GroupRepeats != nil {
			cfg.GroupRepeats = *c.GroupRepeats
		}
		for i, s := range c.Steps {
			cfg.Steps[i] = LedFlashStep{s[0], s[1], s[2], s[3]}
		}
		b, err := cfg.Bytes()
		if checkErr(t, "build", err, c.Error) {
			continue
		}
		if got := hex.EncodeToString(b); got != c.Bytes {
			t.Errorf("build %+v: got %s want %s", cfg, got, c.Bytes)
		}
	}
	for _, c := range g.Led.Parse {
		cfg, err := ParseLedFlash(unhex(t, c.Input))
		if checkErr(t, c.Input, err, c.Error) {
			continue
		}
		got := ledSpec{Mode: cfg.Mode, Brightness: cfg.Brightness, Reserved: cfg.Reserved}
		if cfg.GroupRepeats != LedRepeatForever {
			got.GroupRepeats = &cfg.GroupRepeats
		}
		for _, s := range cfg.Steps {
			got.Steps = append(got.Steps, [4]int{s.Color, s.FlashCount, s.LoopDelayUnits, s.InterDelayUnits})
		}
		if !reflect.DeepEqual(got, *c.Result) {
			t.Errorf("%s: got %+v want %+v", c.Input, got, *c.Result)
		}
	}
	t.Logf("%d LED build and %d LED parse cases", len(g.Led.Build), len(g.Led.Parse))
}

func TestGoldenBuzzer(t *testing.T) {
	g := loadGolden(t)
	b := g.Buzzer
	for _, c := range b.Hz {
		if got := HzToIndex(c.Hz); got != c.Result {
			t.Errorf("HzToIndex(%d) = %d, want %d", c.Hz, got, c.Result)
		}
	}
	for _, c := range b.Ms {
		if got := MsToUnits(c.Ms); got != c.Result {
			t.Errorf("MsToUnits(%d) = %d, want %d", c.Ms, got, c.Result)
		}
	}
	for _, c := range b.Notes {
		got, err := NoteToIndex(c.Name)
		if checkErr(t, c.Name, err, c.Error) {
			continue
		}
		if got != c.Result {
			t.Errorf("NoteToIndex(%q) = %d, want %d", c.Name, got, c.Result)
		}
	}
	for _, c := range b.Melodies {
		o := DefaultMelodyOptions()
		for k, v := range c.Opts {
			switch k {
			case "tempo":
				o.Tempo = v
			case "repeats":
				o.Repeats = v
			case "default_ms":
				o.DefaultMS = v
			case "default_length":
				o.DefaultLength = v
				if v == 0 {
					o.DefaultLength = -1
				}
			}
		}
		cfg, err := BuzzerMelody(c.Notes, o)
		var out []byte
		if err == nil {
			out, err = cfg.Bytes()
		}
		if checkErr(t, c.Notes, err, c.Error) {
			continue
		}
		if got := hex.EncodeToString(out); got != c.Result {
			t.Errorf("melody %q %v: got %s want %s", c.Notes, c.Opts, got, c.Result)
		}
	}
	for _, c := range b.SingleTone {
		out, err := BuzzerSingleTone(c.Hz, c.Ms, c.Repeats).Bytes()
		if checkErr(t, "single tone", err, c.Error) {
			continue
		}
		if got := hex.EncodeToString(out); got != c.Result {
			t.Errorf("single tone %+v: got %s", c, got)
		}
	}
	t.Logf("%d hz, %d ms, %d note, %d melody, %d single tone cases",
		len(b.Hz), len(b.Ms), len(b.Notes), len(b.Melodies), len(b.SingleTone))
}

func TestGoldenFirmwareVersion(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.FirmwareVersion {
		if c.Input == emptySHAInput {
			continue
		}
		v, err := ParseFirmwareVersion(unhex(t, c.Input))
		if checkErr(t, c.Input, err, c.Error) {
			continue
		}
		r := c.Result
		fieldsDiffer := v.Major != r.Major || v.Minor != r.Minor || v.SHA != r.SHA || v.Patch != r.Patch
		if fieldsDiffer {
			t.Errorf("%s: got %+v want %+v", c.Input, v, *r)
		}
	}
	t.Logf("%d firmware version cases", len(g.FirmwareVersion))
}

func TestGoldenIdent(t *testing.T) {
	g := loadGolden(t)
	opt := func(has bool, v int) *int {
		if !has {
			return nil
		}
		return &v
	}
	for _, c := range g.Ident {
		d, err := ParseIdent(unhex(t, c.Input))
		if checkErr(t, c.Input, err, c.Error) {
			continue
		}
		r := c.Result
		disp := [][4]int{}
		for _, x := range d.Displays {
			disp = append(disp, [4]int{x.PanelICType, x.PixelWidth, x.PixelHeight, x.ColorScheme})
		}
		ok := d.ProtoMinor == r.ProtoMinor && d.FwTarget == r.FwTarget &&
			reflect.DeepEqual(disp, r.Displays) &&
			reflect.DeepEqual(opt(d.HasTail, d.Flags), r.Flags) &&
			reflect.DeepEqual(opt(d.HasTail, d.MaxConfig), r.MaxConfig) &&
			reflect.DeepEqual(opt(d.HasTail, d.MaxSeqSteps), r.MaxSeqSteps) &&
			reflect.DeepEqual(opt(d.HasTail, d.Escapes), r.Escapes) &&
			hex.EncodeToString(d.Extra) == r.Extra
		if !ok {
			t.Errorf("%s: got %+v want %+v", c.Input, d, *r)
		}
	}
	t.Logf("%d ident cases", len(g.Ident))
}

const emptySHAInput = "0043021b00"

func TestFirmwareVersionEmptySHA(t *testing.T) {
	for _, c := range []struct {
		hex   string
		patch int
	}{{emptySHAInput, 0}, {"0043021b0005", 5}} {
		v, err := ParseFirmwareVersion(unhex(t, c.hex))
		notSHAless227 := err != nil || v.Major != 2 || v.Minor != 27 || v.SHA != "" || v.Patch != c.patch
		if notSHAless227 {
			t.Errorf("%s: got %+v, %v; want 2.27, no SHA, patch %d", c.hex, v, err, c.patch)
		}
	}
}
