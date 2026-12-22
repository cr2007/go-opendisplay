package main

import (
	"os"
	"slices"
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
	want := payload.BuzzerStep{FrequencyIndex: 144, DurationUnits: 40}
	if len(c.Patterns) != 1 || len(c.Patterns[0].Steps) != 1 || c.Patterns[0].Steps[0] != want || c.OuterRepeats != 1 {
		t.Fatalf("default beep = %+v, want one step %+v", c, want)
	}
	for _, tc := range []struct {
		hz, ms, repeat int
		melody         string
		toneSet        bool
		bad            string
	}{
		{400, 200, 1, "", false, ""},
		{12000, 200, 1, "", false, ""},
		{399, 200, 1, "", false, "400 to 12000"},
		{12001, 200, 1, "", false, "400 to 12000"},
		{880, 4, 1, "", false, "-ms"},
		{880, 1276, 1, "", false, "-ms"},
		{880, 200, 0, "", false, "-repeat"},
		{880, 200, 256, "", false, "-repeat"},
		{880, 1000, 29, "", false, ""},
		{880, 1000, 30, "", false, "30 s"},
		{880, 1000, 31, "", false, "30 s"},
		{880, 1000, 1, strings.Repeat("A5 ", 31), false, ""},
		{880, 200, 1, "C6 E6", true, "-tone"},
		{880, 200, 1, "C6 E6", false, ""},
		{880, 200, 1, "C6 C4", false, "note 2"},
		{880, 200, 1, "C6 X6", false, "-melody"},
		{880, 200, 1, "C6/1", false, "-melody"},
		{880, 1000, 16, "C6 E6", false, "30 s"},
	} {
		c, err := buzzConfig(tc.hz, tc.ms, tc.repeat, tc.melody, tc.toneSet)
		if err == nil {
			_, err = frames(c, 104)
		}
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
	if err := checkBuzzer(c, 0); err != nil {
		t.Errorf("buzzer 0: %v", err)
	}
	if err := checkBuzzer(c, 1); err == nil || !strings.Contains(err.Error(), "1 buzzer") {
		t.Errorf("buzzer 1 of 1: %v", err)
	}
	c.Buzzers = nil
	if err := checkBuzzer(c, 0); err == nil || err.Error() != "this display has no buzzer" {
		t.Errorf("no buzzer: %v", err)
	}
}

func TestFrameSteps(t *testing.T) {
	if a, b := frameSteps(true), frameSteps(false); a != 104 || b != 119 {
		t.Errorf("frameSteps = %d sealed, %d plain; want 104 and 119", a, b)
	}
}

func TestFramesSplit(t *testing.T) {
	c, err := buzzConfig(defaultHz, defaultMS, 1, strings.Repeat("A5:100 C6:100 ", 125), false)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := frames(c, 104)
	if err != nil {
		t.Fatal(err)
	}
	var n []int
	for _, f := range fs {
		n = append(n, len(f.Patterns[0].Steps))
	}
	if !slices.Equal(n, []int{104, 104, 42}) {
		t.Errorf("frame sizes %v, want [104 104 42]", n)
	}
	c.OuterRepeats = 2
	if _, err := frames(c, 104); err == nil || !strings.Contains(err.Error(), "-repeat") {
		t.Errorf("repeat with 250 notes: %v", err)
	}
}

func TestFramesSplitByTime(t *testing.T) {
	c, err := buzzConfig(defaultHz, defaultMS, 1, strings.Repeat("A5:1275 ", 30), false)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := frames(c, 104)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, f := range fs {
		if ms := playMS(f); ms > maxPlayMS {
			t.Errorf("a frame plays %d ms, above %d", ms, maxPlayMS)
		}
		total += len(f.Patterns[0].Steps)
	}
	if len(fs) != 2 || total != 30 {
		t.Errorf("%d frames with %d notes, want 2 frames with 30 notes", len(fs), total)
	}
}

func TestLongMelodyErrorNumbersNote(t *testing.T) {
	melody := strings.Repeat("C6 ", 122) + "X5"
	_, err := buzzConfig(defaultHz, defaultMS, 1, melody, false)
	if err == nil || !strings.Contains(err.Error(), `token 123 "X5"`) {
		t.Fatalf("got %v, want token 123", err)
	}
}

func TestFramesLeaveTheSlipBeforeTheCap(t *testing.T) {
	c, err := buzzConfig(defaultHz, defaultMS, 1, strings.Repeat("A5:1250 ", 24), false)
	if err != nil {
		t.Fatal(err)
	}
	fs, err := frames(c, 104)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if ms := playMS(f) + stepSlipMS*len(f.Patterns[0].Steps); ms > maxPlayMS {
			t.Errorf("a frame of %d notes needs %d ms with the slip, above the %d ms cap (spec/tla BuzzCap.cfg)", len(f.Patterns[0].Steps), ms, maxPlayMS)
		}
	}
}
