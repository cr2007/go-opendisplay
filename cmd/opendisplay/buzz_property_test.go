package main

import (
	"slices"
	"testing"

	"github.com/cr2007/go-opendisplay/payload"
)

// P2: a melody played once splits into frames of at most n steps and at most
// 30 s each, and the frames join to the melody. Bug of this class: d4d8d29 (a
// melody over 30 s with few notes was refused).
func FuzzFramesSplit(f *testing.F) {
	f.Add([]byte{40, 255, 41, 255, 42, 255}, uint8(104))
	f.Add([]byte{10, 1, 20, 1}, uint8(2))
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
			if len(s) == 0 || len(s) > int(n) || playMS(fr) > maxPlayMS {
				t.Fatalf("frame %d: %d steps, %d ms (limits %d steps, %d ms)", i, len(s), playMS(fr), n, maxPlayMS)
			}
			joined = append(joined, s...)
		}
		if !slices.Equal(joined, steps) {
			t.Fatal("the frames do not join to the melody")
		}
	})
}
