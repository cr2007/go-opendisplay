package opendisplay

import (
	"errors"
	"fmt"
	"slices"

	"github.com/cr2007/go-opendisplay/config"
)

// MaxBuzzerVolume is the largest volume that SetBuzzerVolume accepts. The
// volume is the PWM duty in percent, so 50 is the loudest tone.
const MaxBuzzerVolume = 50

// SetBuzzerVolume sets the volume of every buzzer in c (the parsed config of
// d) to percent, from 1 to MaxBuzzerVolume. It writes the config to the display
// and restarts it, so the link closes. c changes only after a successful write.
func (d *Device) SetBuzzerVolume(c *config.Config, percent int) error {
	if percent < 1 || percent > MaxBuzzerVolume {
		return fmt.Errorf("buzzer volume must be 1 to %d, got %d", MaxBuzzerVolume, percent)
	}
	if len(c.Buzzers) == 0 {
		return errors.New("this display has no buzzer")
	}
	next := *c
	next.Buzzers = slices.Clone(c.Buzzers)
	for i := range next.Buzzers {
		next.Buzzers[i].DutyPercent = uint8(percent)
	}
	raw, err := config.Serialize(&next)
	if err != nil {
		return err
	}
	if err := d.WriteConfig(raw); err != nil {
		return err
	}
	*c = next
	if err := d.Reboot(); err != nil {
		return fmt.Errorf("the display has the new volume, but it got no restart: %w", err)
	}
	return nil
}
