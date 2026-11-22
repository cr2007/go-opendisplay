package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"strings"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Buzzer limits of firmware 2.x, from src/buzzer_control.cpp: it plays 400 to
// 12000 Hz (lines 13-14), table indexes 117 to 234 (77-78), and moves other
// notes by octaves (82-97). Time counts in 5 ms units (15) of one byte, and
// one play stops after 30 s (17, 168). config_parser.cpp:493 keeps 4 buzzers.
const (
	minHz, maxHz       = 400, 12000
	minIndex, maxIndex = 117, 234
	maxPlayMS          = 30000
	maxBuzzers         = 4
	// defaultHz is A5 (index 144, exact in the table), the note the firmware
	// plays for its own button chirp (buzzer_control.cpp:407).
	defaultHz, defaultMS = 880, 200
)

const melodyExample = "C6/8 E6/8 G6/8 R/16 C7/4"

var buzzCmd = &command{
	name: "buzz", args: "[flags]",
	summary: "Play a beep or a melody on the buzzer.",
	details: `With no flags, buzz plays one short beep: use it to find a display.
The buzzer plays square-wave tones from 400 to 12000 Hz.
One play stops after 30 s.

NOTES is a list of notes, with spaces or commas between them. A note is
NAME, NAME:MS or NAME/LENGTH:
  NAME     a note such as A4, C#5 or Bb5, or R for a rest
  :MS      the length in milliseconds (default: -ms), at most 1275
  /LENGTH  2, 4, 8, 16 or 32: a half note to a 32nd note at 120 BPM.
           Add "." for a dotted note or "t" for a triplet.
Example: -melody "` + melodyExample + `"`,
	examples: []string{
		"opendisplay buzz",
		"opendisplay buzz -tone 2000 -ms 100 -repeat 3",
		`opendisplay buzz -melody "` + melodyExample + `"`,
	},
	flags: buzzFlags,
}

func buzzFlags(fs *flag.FlagSet) func(context.Context, []string) error {
	d := deviceFlags(fs)
	hz := fs.Int("tone", defaultHz, "tone frequency in `HZ`, 400 to 12000")
	ms := fs.Int("ms", defaultMS, "tone length in `MS`, 5 to 1275, in 5 ms steps; with -melody, the default note length")
	repeat := fs.Int("repeat", 1, "play the tone or the melody `N` times, 1 to 255")
	melody := fs.String("melody", "", "play `NOTES` (see the notation above)")
	inst := fs.Int("instance", 0, "use buzzer `N`, 0 to 3")
	return func(ctx context.Context, _ []string) error {
		toneSet := false
		fs.Visit(func(f *flag.Flag) { toneSet = toneSet || f.Name == "tone" })
		cfg, err := buzzConfig(*hz, *ms, *repeat, *melody, toneSet)
		if err != nil {
			return err
		}
		if *inst < 0 || *inst >= maxBuzzers {
			return usagef("-instance must be 0 to %d", maxBuzzers-1)
		}
		dev, _, err := d.connect(ctx)
		if err != nil {
			return err
		}
		defer dev.Close()
		c, err := readConfig(dev)
		if err != nil {
			return err
		}
		if err := checkBuzzer(c, *inst, cfg, dev.Encrypted()); err != nil {
			return err
		}
		st.stage("Buzzing")
		if err := dev.Buzzer(byte(*inst), cfg); err != nil {
			return err
		}
		st.stage("")
		fmt.Fprintf(stdout, "Buzzer %d plays %s.\n", *inst, describe(cfg, *melody != ""))
		return nil
	}
}

// buzzConfig checks the buzz flags against the firmware limits and builds the command.
func buzzConfig(hz, ms, repeat int, melody string, toneSet bool) (payload.BuzzerActivateConfig, error) {
	if repeat < 1 || repeat > 255 {
		return payload.BuzzerActivateConfig{}, usagef("-repeat must be 1 to 255, got %d", repeat)
	}
	if ms < 5 || ms > 1275 {
		return payload.BuzzerActivateConfig{}, usagef("-ms must be 5 to 1275, got %d", ms)
	}
	var c payload.BuzzerActivateConfig
	if melody == "" {
		if hz < minHz || hz > maxHz {
			return c, usagef("-tone %d Hz is outside 400 to 12000 Hz, the range of the buzzer", hz)
		}
		c = payload.BuzzerSingleTone(hz, ms, repeat)
	} else {
		if toneSet {
			return c, usagef("-tone cannot go with -melody")
		}
		o := payload.DefaultMelodyOptions()
		o.Repeats, o.DefaultMS = repeat, ms
		var err error
		if c, err = payload.BuzzerMelody(melody, o); err != nil {
			return c, usagef("-melody: %s", strings.ReplaceAll(err.Error(), "payload: ", ""))
		}
	}
	for i, s := range c.Patterns[0].Steps {
		if f := s.FrequencyIndex; f != 0 && (f < minIndex || f > maxIndex) {
			return c, usagef("-melody: note %d is %.0f Hz, outside 400 to 12000 Hz, the range of the buzzer", i+1, indexHz(f))
		}
	}
	if ms := playMS(c) * c.OuterRepeats; ms > maxPlayMS {
		return c, usagef("the buzzer would play for %.1f s, but the firmware stops after 30 s", float64(ms)/1000)
	}
	return c, nil
}

// indexHz is the frequency of a firmware note index: 13.75 Hz * 2^(i/24).
func indexHz(i uint8) float64 { return 13.75 * math.Pow(2, float64(i)/24) }

// checkBuzzer checks the command against the config: the buzzer must exist
// and the command must fit in one frame. Firmware 2.x drops a frame above 256
// bytes (command_queue.cpp:55); the client limit is 244 (protocol.DefaultMaxFrame).
func checkBuzzer(c *config.Config, inst int, cfg payload.BuzzerActivateConfig, encrypted bool) error {
	switch n := len(c.Buzzers); {
	case n == 0:
		return errors.New("this display has no buzzer")
	case inst >= n:
		return usagef("this display has %d buzzer(s); -instance must be 0 to %d", n, n-1)
	case c.Buzzers[inst].DrivePin == 0xFF:
		return fmt.Errorf("buzzer %d has no drive pin in the config", inst)
	}
	b, err := cfg.Bytes()
	if err != nil {
		return err
	}
	frame, over := 3+len(b), 0 // opcode, instance, payload
	if encrypted {
		over = protocol.EnvelopeOverhead - 2
	}
	if frame+over > protocol.DefaultMaxFrame {
		return usagef("-melody has %d notes, but one frame takes at most %d on this display",
			len(cfg.Patterns[0].Steps), (protocol.DefaultMaxFrame-over-6)/2)
	}
	return nil
}

// playMS is the length of one play of the pattern.
func playMS(c payload.BuzzerActivateConfig) int {
	ms := 0
	for _, s := range c.Patterns[0].Steps {
		ms += int(s.DurationUnits) * 5
	}
	return ms
}

func describe(c payload.BuzzerActivateConfig, melody bool) string {
	steps := c.Patterns[0].Steps
	s := fmt.Sprintf("%.0f Hz for %d ms", indexHz(steps[0].FrequencyIndex), int(steps[0].DurationUnits)*5)
	if melody {
		s = fmt.Sprintf("%d notes (%.1f s)", len(steps), float64(playMS(c))/1000)
	}
	if c.OuterRepeats > 1 {
		s += fmt.Sprintf(", %d times", c.OuterRepeats)
	}
	return s
}
