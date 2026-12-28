package main

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/payload"
)

func FuzzFramesSplit(f *testing.F) {
	f.Add([]byte{40, 255, 41, 255, 42, 255}, uint8(104))
	f.Add([]byte{10, 1, 20, 1}, uint8(2))
	f.Add(bytes.Repeat([]byte{200, 57}, 104), uint8(104))
	f.Fuzz(func(t *testing.T, notes []byte, n uint8) {
		if n == 0 || len(notes) < 2 {
			return
		}
		var steps []payload.BuzzerStep
		for i := 0; i+1 < len(notes); i += 2 {
			steps = append(steps, payload.BuzzerStep{FrequencyIndex: notes[i], DurationUnits: max(notes[i+1], 1)})
		}
		c := payload.BuzzerActivateConfig{Patterns: []payload.BuzzerPattern{{Steps: steps}}, OuterRepeats: 1}
		fs, err := frames(c, int(n))
		if err != nil {
			t.Fatalf("%d steps, frame size %d: %v", len(steps), n, err)
		}
		var joined []payload.BuzzerStep
		for i, fr := range fs {
			s := fr.Patterns[0].Steps
			overLimit := len(s) == 0 || len(s) > int(n) || fr.MaxPlayTime() > maxPlayMS*time.Millisecond
			if overLimit {
				t.Fatalf("frame %d: %d steps, %v (limits %d steps, %d ms)", i, len(s), fr.MaxPlayTime(), n, maxPlayMS)
			}
			joined = append(joined, s...)
		}
		if !slices.Equal(joined, steps) {
			t.Fatal("the frames do not join to the melody")
		}
	})
}
