package main

import (
	"context"
	"flag"
	"fmt"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
)

var volumeCmd = &command{
	name: "volume", args: "[flags]",
	summary: "Show or set the buzzer volume.",
	details: `volume shows the buzzer duty cycle. With -set, it writes a new duty cycle
into the device config and restarts the display to apply it. 50 is the
loudest; a lower value is quieter.`,
	examples: []string{"opendisplay volume", "opendisplay volume -set 10"},
	link:     true,
	flags:    volumeFlags,
}

// volumeFlags adds -set to fs and gives the body of volume.
func volumeFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	set := fs.Int("set", 0, "set the volume to `PERCENT`, 1 to 50, and restart the display")
	return func(ctx context.Context, _ []string, open opener) error {
		// Step 1: check the -set value
		want := -1
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "set" {
				want = *set
			}
		})
		outOfRange := want != -1 && (want < 1 || want > opendisplay.MaxBuzzerVolume)
		if outOfRange {
			return usagef("-set must be 1 to %d, got %d", opendisplay.MaxBuzzerVolume, want)
		}
		// Step 2: show the volume of each buzzer
		l, err := open(ctx)
		if err != nil {
			return err
		}
		c, err := l.config()
		if err != nil {
			return err
		}
		if len(c.Buzzers) == 0 {
			return fmt.Errorf("this display has no buzzer")
		}
		for i, b := range c.Buzzers {
			fmt.Fprintf(stdout, "Buzzer %d volume: %d%%\n", i, duty(b))
		}
		// Step 3: set the new volume
		if want < 0 {
			return nil
		}
		if err := setVolume(l, want); err != nil {
			return err
		}
		st.stage("")
		fmt.Fprintf(stdout, "Volume set to %d%%. The display restarts to apply it.\n", want)
		return nil
	}
}

// setVolume writes the buzzer volume and restarts the display. It marks l as closing.
func setVolume(l *link, percent int) error {
	c, err := l.config()
	if err != nil {
		return err
	}
	st.stage("Writing config and restarting")
	l.cfg = nil
	if err := l.dev.SetBuzzerVolume(c, percent); err != nil {
		return err
	}
	l.closing = true
	return nil
}

// duty gives the duty percent of b, or 50 when b holds no value from 1 to 100.
func duty(b config.PassiveBuzzer) int {
	if d := int(b.DutyPercent); d >= 1 && d <= 100 {
		return d
	}
	return 50
}
