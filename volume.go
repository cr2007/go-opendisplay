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
// d) to percent, from 1 to MaxBuzzerVolume. It writes the config to the display. The next
// tone has the new volume, with no restart. c changes only after a successful write.
// Set [UploadOptions.Rebooted] for the next upload: the save can bring the boot screen.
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
	return nil
}
