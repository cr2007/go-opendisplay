package main

import (
	"os"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/payload"
)

func TestBuzzConfig(t *testing.T) {
	c, err := buzzConfig(defaultHz, defaultMS, 1, "", false)
	if err != nil {
		t.Fatal(err)
	}
	want := payload.BuzzerStep{FrequencyIndex: 144, DurationUnits: 40} // A5 = 880 Hz, 200 ms
	if len(c.Patterns) != 1 || len(c.Patterns[0].Steps) != 1 || c.Patterns[0].Steps[0] != want || c.OuterRepeats != 1 {
		t.Fatalf("default beep = %+v, want one step %+v", c, want)
	}
	for _, tc := range []struct {
		hz, ms, repeat int
		melody         string
		toneSet        bool
		bad            string // "" when the flags are valid
	}{
		{400, 200, 1, "", false, ""},
		{12000, 200, 1, "", false, ""},
		{399, 200, 1, "", false, "400 to 12000"},
		{12001, 200, 1, "", false, "400 to 12000"},
		{880, 4, 1, "", false, "-ms"},
		{880, 1276, 1, "", false, "-ms"},
		{880, 200, 0, "", false, "-repeat"},
		{880, 200, 256, "", false, "-repeat"},
		{880, 1000, 30, "", false, ""},
		{880, 1000, 31, "", false, "30 s"},
		{880, 200, 1, "C6 E6", true, "-tone"},
		{880, 200, 1, "C6 E6", false, ""},
		{880, 200, 1, "C6 C4", false, "note 2"},
		{880, 200, 1, "C6 X6", false, "-melody"},
		{880, 200, 1, "C6/1", false, "-melody"},
		{880, 1000, 16, "C6 E6", false, "30 s"},
	} {
		_, err := buzzConfig(tc.hz, tc.ms, tc.repeat, tc.melody, tc.toneSet)
		switch {
		case tc.bad == "" && err != nil:
			t.Errorf("%+v: %v", tc, err)
		case tc.bad != "" && (err == nil || !strings.Contains(err.Error(), tc.bad)):
			t.Errorf("%+v: got %v, want an error with %q", tc, err, tc.bad)
		}
	}
}

func TestMelodyExampleParses(t *testing.T) {
	c, err := buzzConfig(defaultHz, defaultMS, 1, melodyExample, false)
	if err != nil {
		t.Fatalf("help example %q: %v", melodyExample, err)
	}
	if n := len(c.Patterns[0].Steps); n != 5 {
		t.Fatalf("help example has %d notes, want 5", n)
	}
	_, out, _ := runCLI(t, "help", "buzz")
	if !strings.Contains(out, `-melody "`+melodyExample+`"`) {
		t.Fatalf("buzz help does not show the example:\n%s", out)
	}
}

func TestBuzzFlagErrorsExit2(t *testing.T) {
	for _, args := range [][]string{
		{"buzz", "-tone", "100"},
		{"buzz", "-melody", "C6", "-tone", "900"},
		{"buzz", "-instance", "4"},
		{"buzz", "-repeat", "0"},
		{"buzz", "-melody", "H4"},
	} {
		if code, _, errOut := runCLI(t, args...); code != 2 || !strings.HasPrefix(errOut, "error: ") {
			t.Errorf("%q: exit %d, stderr %q", args, code, errOut)
		}
	}
}

func TestCheckBuzzer(t *testing.T) {
	raw, err := os.ReadFile("../../config/testdata/full.input.bin")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	beep, _ := buzzConfig(defaultHz, defaultMS, 1, "", false)
	if err := checkBuzzer(c, 0, beep, true); err != nil {
		t.Errorf("buzzer 0: %v", err)
	}
	if err := checkBuzzer(c, 1, beep, true); err == nil || !strings.Contains(err.Error(), "1 buzzer") {
		t.Errorf("buzzer 1 of 1: %v", err)
	}
	long, err := buzzConfig(defaultHz, defaultMS, 1, strings.Repeat("A5:10 ", 105), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkBuzzer(c, 0, long, false); err != nil {
		t.Errorf("105 notes, plaintext: %v", err)
	}
	if err := checkBuzzer(c, 0, long, true); err == nil || !strings.Contains(err.Error(), "104") {
		t.Errorf("105 notes, encrypted: %v", err)
	}
	c.Buzzers = nil
	if err := checkBuzzer(c, 0, beep, true); err == nil || err.Error() != "this display has no buzzer" {
		t.Errorf("no buzzer: %v", err)
	}
}
