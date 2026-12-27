package payload

import (
	"slices"
	"testing"
	"time"
)

func TestMaxPlayTimeFitsIn32BitSystems(t *testing.T) {
	c := BuzzerActivateConfig{OuterRepeats: 255}
	for range 255 {
		c.Patterns = append(c.Patterns, BuzzerPattern{Steps: slices.Repeat([]BuzzerStep{{0, 255}}, 255)})
	}
	want := 255 * (255*(255*durationUnitMS+stepSlipMS) + patternGapMS) * 255 * time.Millisecond
	if got := c.MaxPlayTime(); got != want {
		t.Errorf("%v, want %v", got, want)
	}
}
