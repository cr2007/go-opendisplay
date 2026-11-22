package advert

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"testing"
)

// Golden data comes from tools/oracle/gen_advert.py (py-opendisplay 8.2.0).

type goldenTouch struct {
	ContactCount int    `json:"contact_count"`
	TrackID      int    `json:"track_id"`
	X            int    `json:"x"`
	Y            int    `json:"y"`
	EventType    string `json:"event_type"`
	IsTouching   bool   `json:"is_touching"`
}

type goldenSHT struct {
	StartByte       int     `json:"start_byte"`
	TemperatureC    float64 `json:"temperature_c"`
	HumidityPercent float64 `json:"humidity_percent"`
}

type goldenAdvert struct {
	BatteryMV           int                     `json:"battery_mv"`
	TemperatureC        float64                 `json:"temperature_c"`
	LoopCounter         int                     `json:"loop_counter"`
	FormatVersion       string                  `json:"format_version"`
	RebootFlag          *bool                   `json:"reboot_flag"`
	ConnectionRequested *bool                   `json:"connection_requested"`
	SessionRequired     *bool                   `json:"session_required"`
	ClaimMode           *bool                   `json:"claim_mode"`
	AwaitingClaim       *bool                   `json:"awaiting_claim"`
	Unconfigured        bool                    `json:"unconfigured"`
	DynamicData         string                  `json:"dynamic_data"`
	RawData             string                  `json:"raw_data"`
	ButtonEvents        [][4]any                `json:"button_events"`
	Touch               map[string]*goldenTouch `json:"touch"`
	SHT40               map[string]*goldenSHT   `json:"sht40"`
}

type golden struct {
	Adverts []struct {
		Input  string        `json:"input"`
		Error  bool          `json:"error"`
		Result *goldenAdvert `json:"result"`
	} `json:"adverts"`
	SHT40 []struct {
		Input  string     `json:"input"`
		Error  bool       `json:"error"`
		Result *goldenSHT `json:"result"`
	} `json:"sht40"`
	Battery []struct {
		MV        int  `json:"mv"`
		Chemistry int  `json:"chemistry"`
		Result    *int `json:"result"`
	} `json:"battery"`
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	b, err := os.ReadFile("testdata/advert_golden.json")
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

// v1Bool maps a Go status flag to the Python value: None for legacy.
func v1Bool(a Advertisement, v bool) *bool {
	if a.Format != FormatV1 {
		return nil
	}
	return &v
}

func toGolden(a Advertisement) goldenAdvert {
	g := goldenAdvert{
		BatteryMV:           a.BatteryMV,
		TemperatureC:        a.TemperatureC,
		LoopCounter:         a.LoopCounter,
		FormatVersion:       a.Format,
		RebootFlag:          v1Bool(a, a.RebootFlag),
		ConnectionRequested: v1Bool(a, a.ConnectionRequested),
		SessionRequired:     v1Bool(a, a.SessionRequired),
		ClaimMode:           v1Bool(a, a.ClaimMode),
		AwaitingClaim:       v1Bool(a, a.AwaitingClaim()),
		Unconfigured:        a.Unconfigured(),
		DynamicData:         hex.EncodeToString(a.DynamicData),
		RawData:             hex.EncodeToString(a.Raw),
		ButtonEvents:        [][4]any{},
		Touch:               map[string]*goldenTouch{},
		SHT40:               map[string]*goldenSHT{},
	}
	for _, e := range a.ButtonEvents() {
		// JSON numbers decode as float64.
		g.ButtonEvents = append(g.ButtonEvents, [4]any{float64(e.Raw), float64(e.ButtonID), float64(e.PressCount), e.Pressed})
	}
	for s := -1; s < 9; s++ {
		var v *goldenTouch
		if te, ok := a.TouchEvent(s); ok {
			v = &goldenTouch{te.ContactCount, te.TrackID, te.X, te.Y, te.EventType(), te.IsTouching()}
		}
		g.Touch[strconv.Itoa(s)] = v
	}
	for s := -1; s < 10; s++ {
		var v *goldenSHT
		if r, ok := a.SHT40(s); ok {
			v = &goldenSHT{r.StartByte, r.TemperatureC, r.HumidityPercent}
		}
		g.SHT40[strconv.Itoa(s)] = v
	}
	return g
}

func TestGoldenAdverts(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Adverts {
		a, err := Parse(unhex(t, c.Input))
		if c.Error {
			if err == nil {
				t.Errorf("%s: want error, got %+v", c.Input, a)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.Input, err)
			continue
		}
		if got := toGolden(a); !reflect.DeepEqual(got, *c.Result) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.Input, got, *c.Result)
		}
	}
	t.Logf("%d advert cases", len(g.Adverts))
}

func TestGoldenSHT40(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.SHT40 {
		r, ok, err := DecodeSHT40(unhex(t, c.Input), 4)
		if (err != nil) != c.Error {
			t.Errorf("%s: err %v, want error %v", c.Input, err, c.Error)
			continue
		}
		var got *goldenSHT
		if ok {
			got = &goldenSHT{r.StartByte, r.TemperatureC, r.HumidityPercent}
		}
		if !reflect.DeepEqual(got, c.Result) {
			t.Errorf("%s: got %+v want %+v", c.Input, got, c.Result)
		}
	}
	t.Logf("%d SHT40 cases", len(g.SHT40))
}

func TestGoldenBattery(t *testing.T) {
	g := loadGolden(t)
	for _, c := range g.Battery {
		p, ok := VoltageToPercent(c.MV, c.Chemistry)
		var got *int
		if ok {
			got = &p
		}
		if !reflect.DeepEqual(got, c.Result) {
			t.Errorf("mv %d chem %d: got %v want %v", c.MV, c.Chemistry, got, c.Result)
		}
	}
	t.Logf("%d battery cases", len(g.Battery))
}
