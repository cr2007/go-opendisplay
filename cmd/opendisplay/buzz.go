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

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/payload"
)

const (
	minHz, maxHz         = 400, 12000
	minIndex, maxIndex   = 117, 234
	maxPlayMS            = 30000
	maxBuzzers           = 4
	defaultHz, defaultMS = 880, 200
	repeatPauseMS        = 100
)

const melodyExample = "C6/8 E6/8 G6/8 R/16 C7/4"

var buzzCmd = &command{
	name: "buzz", args: "[flags]",
	summary: "Play a beep or a melody on the buzzer.",
	details: `With no flags, buzz plays one short beep: use it to find a display.
The buzzer plays square-wave tones from 400 to 12000 Hz.
A melody longer than one frame (104 notes with encryption, or 30 s)
plays as several frames; buzz sends each one when the one before ends.
With -repeat, a tone has a pause of 100 ms after it; a melody has none.
One frame must then stay under 30 s, with 10 ms more for each note.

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

// buzzFlags adds the flags of buzz to fs and gives the body of the command.
func buzzFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	hz := fs.Int("tone", defaultHz, "tone frequency in `HZ`, 400 to 12000")
	ms := fs.Int("ms", defaultMS, "tone length in `MS`, 5 to 1275, in 5 ms steps; with -melody, the default note length")
	repeat := fs.Int("repeat", 1, "play the tone or the melody `N` times, 1 to 255")
	melody := fs.String("melody", "", "play `NOTES` (see the notation above)")
	inst := fs.Int("instance", 0, "use buzzer `N`, 0 to 3")
	return func(ctx context.Context, _ []string, open opener) error {
		// Step 1: check the flag values
		toneSet := false
		fs.Visit(func(f *flag.Flag) { toneSet = toneSet || f.Name == "tone" })
		cfg, err := buzzConfig(*hz, *ms, *repeat, *melody, toneSet)
		if err != nil {
			return err
		}
		if *inst < 0 || *inst >= maxBuzzers {
			return usagef("-instance must be 0 to %d", maxBuzzers-1)
		}
		// Step 2: play and say what plays
		if err := playOn(ctx, open, *inst, cfg); err != nil {
			return err
		}
		st.stage("")
		fmt.Fprintf(stdout, "Buzzer %d plays %s.\n", *inst, describe(cfg, *melody != ""))
		return nil
	}
}

// playOn connects, checks buzzer inst and plays cfg on it. Ctrl-C closes the
// link, but during the melody only after play stopped the buzzer.
func playOn(ctx context.Context, open opener, inst int, cfg payload.BuzzerActivateConfig) error {
	// Step 1: connect on a link that the end of ctx closes, and check the buzzer
	life, closeLink := context.WithCancel(context.WithoutCancel(ctx))
	defer context.AfterFunc(ctx, func() { time.AfterFunc(stopGrace, closeLink) })()
	closeNow := context.AfterFunc(ctx, closeLink)
	l, err := open(life)
	if err != nil {
		return err
	}
	c, err := l.config()
	if err != nil {
		return err
	}
	if err := checkBuzzer(c, inst); err != nil {
		return err
	}
	// Step 2: split into frames
	fs, err := frames(cfg, l.dev.BuzzerSteps())
	if err != nil {
		return err
	}
	// Step 3: play, with the link open after a Ctrl-C so that play can stop the melody
	closeNow()
	st.stage("Buzzing")
	err = play(ctx, l.dev, byte(inst), fs)
	if ctx.Err() != nil {
		closeLink()
	}
	return err
}

// buzzConfig gives the buzzer pattern for the flag values. A melody replaces the tone.
// A value out of range gives a usage error.
func buzzConfig(hz, ms, repeat int, melody string, toneSet bool) (payload.BuzzerActivateConfig, error) {
	var c payload.BuzzerActivateConfig
	var err error
	switch {
	case repeat < 1 || repeat > 255:
		return c, usagef("-repeat must be 1 to 255, got %d", repeat)
	case ms < 5 || ms > 1275:
		return c, usagef("-ms must be 5 to 1275, got %d", ms)
	case melody != "" && toneSet:
		return c, usagef("-tone cannot go with -melody")
	case melody != "":
		if c, err = melodyConfig(melody, ms, repeat); err != nil {
			return c, err
		}
	case hz < minHz || hz > maxHz:
		return c, usagef("-tone %d Hz is outside 400 to 12000 Hz, the range of the buzzer", hz)
	default:
		c = payload.BuzzerSingleTone(hz, ms, repeat)
		if repeat > 1 {
			c.Patterns[0].Steps = append(c.Patterns[0].Steps, payload.BuzzerStep{DurationUnits: uint8(payload.MsToUnits(repeatPauseMS))})
		}
	}
	for i, s := range c.Patterns[0].Steps {
		f := s.FrequencyIndex
		outOfRange := f != 0 && (f < minIndex || f > maxIndex)
		if outOfRange {
			return c, usagef("-melody: note %d is %.0f Hz, outside 400 to 12000 Hz, the range of the buzzer", i+1, indexHz(f))
		}
	}
	return c, nil
}

// melodyConfig gives one pattern for a melody of any length.
// Its usage error names the note that does not parse.
func melodyConfig(melody string, ms, repeat int) (payload.BuzzerActivateConfig, error) {
	o := payload.DefaultMelodyOptions()
	o.Repeats, o.DefaultMS = repeat, ms
	toks := strings.FieldsFunc(melody, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	var c payload.BuzzerActivateConfig
	for i := 0; i == 0 || i < len(toks); i += 120 {
		part, err := payload.BuzzerMelody(strings.Join(toks[i:min(i+120, len(toks))], " "), o)
		if err != nil {
			return c, melodyError(toks, i, o, err)
		}
		if i == 0 {
			c = part
			continue
		}
		c.Patterns[0].Steps = append(c.Patterns[0].Steps, part.Patterns[0].Steps...)
	}
	return c, nil
}

// melodyError returns the error of the first bad token from token start on,
// numbered from the start of the melody, or err when no single token fails.
func melodyError(toks []string, start int, o payload.MelodyOptions, err error) error {
	for j, tok := range toks[start:] {
		if _, terr := payload.BuzzerMelody(tok, o); terr != nil && errors.Unwrap(terr) != nil {
			return usagef("-melody: token %d %q: %v", start+j+1, tok, errors.Unwrap(terr))
		}
	}
	return usagef("-melody: %s", strings.ReplaceAll(err.Error(), "payload: ", ""))
}

// frames splits the pattern of c into frames of at most n notes. A frame with
// no outer repeat also gets fewer notes to fit 30 s. It fails with a usage
// error when the repeats cannot split or one frame stays above 30 s.
func frames(c payload.BuzzerActivateConfig, n int) ([]payload.BuzzerActivateConfig, error) {
	const limit = maxPlayMS * time.Millisecond
	steps := c.Patterns[0].Steps
	single := c.OuterRepeats <= 1
	if n < 1 {
		return nil, errors.New("the link frame is too small for a buzzer melody: the ATT MTU is too small")
	}
	if len(steps) > n && !single {
		return nil, usagef("-repeat cannot go with a melody of more than %d notes on this display", n)
	}
	var out []payload.BuzzerActivateConfig
	for len(steps) > 0 {
		// Step 1: Take at most n notes.
		k := min(n, len(steps))
		f := c
		f.Patterns = []payload.BuzzerPattern{{Steps: steps[:k]}}
		// Step 2: Drop notes until the frame fits the time limit.
		for single && k > 1 && f.MaxPlayTime() > limit {
			k--
			f.Patterns = []payload.BuzzerPattern{{Steps: steps[:k]}}
		}
		if d := f.MaxPlayTime(); d > limit {
			return nil, usagef("one frame would play for %.1f s with the pauses and the firmware delay of each note, but the firmware stops after 30 s", d.Seconds())
		}
		out, steps = append(out, f), steps[k:]
	}
	return out, nil
}

var wait = sleepCtx

const stopGrace = 2 * time.Second

// play sends the frames fs to buzzer inst, each when the one before ends. It
// does not wait for the last one. When ctx ends or a wait fails, it stops the
// buzzer and returns that error.
func play(ctx context.Context, dev *opendisplay.Device, inst byte, fs []payload.BuzzerActivateConfig) error {
	for i, f := range fs {
		sent := time.Now()
		err := dev.Buzzer(inst, f)
		if err != nil && len(fs) > 1 {
			err = fmt.Errorf("part %d of %d of the melody: %w", i+1, len(fs), err)
		}
		if err != nil {
			return err
		}
		err = ctx.Err()
		if i < len(fs)-1 {
			err = wait(ctx, time.Duration(playMS(f))*time.Millisecond-time.Since(sent))
		}
		if err != nil {
			_ = dev.StopBuzzer(inst)
			return err
		}
	}
	return nil
}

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

// indexHz gives the tone frequency in Hz of the buzzer frequency index i.
func indexHz(i uint8) float64 { return 13.75 * math.Pow(2, float64(i)/24) }

// checkBuzzer fails when c cannot use buzzer inst: none, out of range (usage error) or no drive pin.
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

// playMS gives the play time of one pass of c in milliseconds, without the outer repeats.
func playMS(c payload.BuzzerActivateConfig) int {
	ms := 0
	for _, s := range c.Patterns[0].Steps {
		ms += int(s.DurationUnits) * 5
	}
	return ms
}

// describe gives the text for the result line: the tone and its length, or the note count.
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
