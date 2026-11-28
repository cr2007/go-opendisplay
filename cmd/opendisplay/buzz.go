package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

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
A melody longer than one frame (104 notes with encryption, or 30 s)
plays as several frames; buzz sends each one when the one before ends.
With -repeat, one frame must stay under 30 s.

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
	link:  true,
	flags: buzzFlags,
}

func buzzFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	hz := fs.Int("tone", defaultHz, "tone frequency in `HZ`, 400 to 12000")
	ms := fs.Int("ms", defaultMS, "tone length in `MS`, 5 to 1275, in 5 ms steps; with -melody, the default note length")
	repeat := fs.Int("repeat", 1, "play the tone or the melody `N` times, 1 to 255")
	melody := fs.String("melody", "", "play `NOTES` (see the notation above)")
	inst := fs.Int("instance", 0, "use buzzer `N`, 0 to 3")
	return func(ctx context.Context, _ []string, open opener) error {
		toneSet := false
		fs.Visit(func(f *flag.Flag) { toneSet = toneSet || f.Name == "tone" })
		cfg, err := buzzConfig(*hz, *ms, *repeat, *melody, toneSet)
		if err != nil {
			return err
		}
		if *inst < 0 || *inst >= maxBuzzers {
			return usagef("-instance must be 0 to %d", maxBuzzers-1)
		}
		l, err := open(ctx)
		if err != nil {
			return err
		}
		dev := l.dev
		c, err := l.config()
		if err != nil {
			return err
		}
		if err := checkBuzzer(c, *inst); err != nil {
			return err
		}
		fs, err := frames(cfg, frameSteps(dev.Encrypted()))
		if err != nil {
			return err
		}
		st.stage("Buzzing")
		for i, f := range fs {
			sent := time.Now()
			if err := dev.Buzzer(byte(*inst), f); err != nil {
				return err
			}
			if i == len(fs)-1 {
				break
			}
			// The firmware starts a frame at once and stops the one before (buzzer_control.cpp:338):
			// send the next frame one send-to-ACK time before this one ends. Measured gap at the
			// boundary: 5 to 35 ms (docs/research.md, buzzer section).
			if err := wait(ctx, time.Duration(playMS(f))*time.Millisecond-time.Since(sent)); err != nil {
				return err
			}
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
		// payload.BuzzerMelody takes 120 notes, as py-opendisplay does; buzz splits a longer
		// melody into frames, so parse it in groups and join the steps.
		toks := strings.FieldsFunc(melody, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
		for i := 0; i == 0 || i < len(toks); i += 120 {
			part, err := payload.BuzzerMelody(strings.Join(toks[i:min(i+120, len(toks))], " "), o)
			if err != nil {
				return c, usagef("-melody: %s", strings.ReplaceAll(err.Error(), "payload: ", ""))
			}
			if i == 0 {
				c = part
			} else {
				c.Patterns[0].Steps = append(c.Patterns[0].Steps, part.Patterns[0].Steps...)
			}
		}
	}
	for i, s := range c.Patterns[0].Steps {
		if f := s.FrequencyIndex; f != 0 && (f < minIndex || f > maxIndex) {
			return c, usagef("-melody: note %d is %.0f Hz, outside 400 to 12000 Hz, the range of the buzzer", i+1, indexHz(f))
		}
	}
	return c, nil
}

// frames splits a melody into frames of at most n steps and, when it plays once, at most 30 s.
// Firmware 2.x stops each frame after 30 s (buzzer_control.cpp:17, 168) and starts the clock
// again for a new frame (:351). A repeat cannot span frames, so a repeated frame above 30 s is
// an error.
func frames(c payload.BuzzerActivateConfig, n int) ([]payload.BuzzerActivateConfig, error) {
	steps := c.Patterns[0].Steps
	if len(steps) > n && c.OuterRepeats > 1 {
		return nil, usagef("-repeat cannot go with a melody of more than %d notes on this display", n)
	}
	var out []payload.BuzzerActivateConfig
	for len(steps) > 0 {
		k := min(n, len(steps))
		f := c
		f.Patterns = []payload.BuzzerPattern{{Steps: steps[:k]}}
		for c.OuterRepeats <= 1 && k > 1 && playMS(f) > maxPlayMS {
			k--
			f.Patterns = []payload.BuzzerPattern{{Steps: steps[:k]}}
		}
		if ms := playMS(f) * f.OuterRepeats; ms > maxPlayMS {
			return nil, usagef("the buzzer would play one frame for %.1f s, but the firmware stops after 30 s", float64(ms)/1000)
		}
		out, steps = append(out, f), steps[k:]
	}
	return out, nil
}

// frameSteps is the number of melody steps in one frame. Firmware 2.x drops a frame above 256
// bytes (command_queue.cpp:55); the client limit is 244 (protocol.DefaultMaxFrame). A frame has
// the opcode (2), instance, repeats, pattern count and step count (4), and 2 bytes per step.
func frameSteps(encrypted bool) int {
	over := 0
	if encrypted {
		over = protocol.EnvelopeOverhead - 2
	}
	return (protocol.DefaultMaxFrame - over - 6) / 2
}

// wait pauses between frames. Tests replace it.
var wait = sleepCtx

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(max(0, d))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// indexHz is the frequency of a firmware note index: 13.75 Hz * 2^(i/24).
func indexHz(i uint8) float64 { return 13.75 * math.Pow(2, float64(i)/24) }

// checkBuzzer checks that buzzer inst exists in the config and has a drive pin.
func checkBuzzer(c *config.Config, inst int) error {
	switch n := len(c.Buzzers); {
	case n == 0:
		return errors.New("this display has no buzzer")
	case inst >= n:
		return usagef("this display has %d buzzer(s); -instance must be 0 to %d", n, n-1)
	case c.Buzzers[inst].DrivePin == 0xFF:
		return fmt.Errorf("buzzer %d has no drive pin in the config", inst)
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
