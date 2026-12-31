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

func TestBuzzerCountsFitInAByte(t *testing.T) {
	patterns := func(n int) BuzzerActivateConfig {
		return BuzzerActivateConfig{Patterns: make([]BuzzerPattern, n)}
	}
	steps := func(n int) BuzzerActivateConfig {
		return BuzzerActivateConfig{Patterns: []BuzzerPattern{{Steps: make([]BuzzerStep, n)}}}
	}
	for name, c := range map[string]struct {
		config func(n int) BuzzerActivateConfig
		at     int
	}{"patterns": {patterns, 1}, "steps": {steps, 2}} {
		if b, err := c.config(255).Bytes(); err != nil || b[c.at] != 255 {
			t.Errorf("255 %s: %v, want the count 255", name, err)
		}
		if b, err := c.config(256).Bytes(); err == nil {
			t.Errorf("256 %s: count byte %d, want an error", name, b[c.at])
		}
	}
}
