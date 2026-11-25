package main

import (
	"context"
	"flag"
	"fmt"

	"github.com/cr2007/go-opendisplay/config"
)

// The buzzer volume is the PWM duty cycle in the config (BuzzerConfig.duty_percent, packet
// 0x29). 0 or more than 100 means 50 (buzzer_hw.cpp:26-28); 50% is the loudest. The firmware
// reads the config at start-up, so a new duty needs a restart.
const maxDuty = 50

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

func volumeFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	set := fs.Int("set", 0, "set the volume to `PERCENT`, 1 to 50, and restart the display")
	return func(ctx context.Context, _ []string, open opener) error {
		want := -1
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "set" {
				want = *set
			}
		})
		if want != -1 && (want < 1 || want > maxDuty) {
			return usagef("-set must be 1 to %d, got %d", maxDuty, want)
		}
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

// setVolume writes duty percent to every buzzer in the config and restarts
// the display to apply it.
func setVolume(l *link, percent int) error {
	c, err := l.config()
	if err != nil {
		return err
	}
	next := *c
	next.Buzzers = append([]config.PassiveBuzzer(nil), c.Buzzers...)
	for i := range next.Buzzers {
		next.Buzzers[i].DutyPercent = uint8(percent)
	}
	raw, err := config.Serialize(&next)
	if err != nil {
		return err
	}
	st.stage("Writing config")
	if err := l.dev.WriteConfig(raw); err != nil {
		return err
	}
	l.cfg = &next
	st.stage("Restarting")
	return l.dev.Reboot()
}

// duty is the duty cycle the firmware uses for b.
func duty(b config.PassiveBuzzer) int {
	if d := int(b.DutyPercent); d >= 1 && d <= 100 {
		return d
	}
	return 50
}
