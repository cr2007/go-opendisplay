package tones

import (
	"slices"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/payload"
)

// checkPlayable fails unless m parses with the SDK melody parser, fits the
// buzzer limits and holds the same steps as notes.
func checkPlayable(t *testing.T, m string, notes []Note) {
	t.Helper()
	c, err := payload.BuzzerMelody(m, payload.DefaultMelodyOptions())
	if err != nil {
		t.Fatalf("payload.BuzzerMelody(%q): %v", m, err)
	}
	steps := c.Patterns[0].Steps
	if len(steps) > MaxNotesSealed {
		t.Errorf("%d steps, more than %d", len(steps), MaxNotesSealed)
	}
	if len(steps) != len(notes) {
		t.Fatalf("%d steps for %d notes", len(steps), len(notes))
	}
	total := 0
	for i, s := range steps {
		if f := int(s.FrequencyIndex); f != 0 && (f < MinIndex || f > MaxIndex) {
			t.Errorf("step %d: index %d outside %d to %d", i, f, MinIndex, MaxIndex)
		}
		n := notes[i]
		want := n.Index
		if n.Rest {
			want = 0
		}
		if int(s.FrequencyIndex) != want || int(s.DurationUnits)*UnitMS != n.MS {
			t.Errorf("step %d = %+v, want %+v", i, s, n)
		}
		total += int(s.DurationUnits) * UnitMS
	}
	if total > MaxPlayMS {
		t.Errorf("melody plays %d ms, more than %d", total, MaxPlayMS)
	}
}

func TestMelodyNamesRoundTrip(t *testing.T) {
	for i := MinIndex; i <= MaxIndex; i++ {
		n := []Note{{Index: i, MS: 100}}
		m := Melody(n)
		got, err := payload.NoteToIndex(strings.TrimSuffix(m, ":100"))
		if err != nil || got != i {
			t.Errorf("index %d: Melody = %q, parses to %d, %v", i, m, got, err)
		}
	}
}

func TestMelodyString(t *testing.T) {
	got := Melody([]Note{{Index: 120, MS: 200}, {Rest: true, MS: 50}, {Index: 117, MS: 5}, {Index: 128, MS: 1275}})
	want := "A4:200 R:50 G4+:5 C#5:1275"
	if got != want {
		t.Errorf("Melody = %q, want %q", got, want)
	}
}

func TestFit(t *testing.T) {
	r := func(ms int) Note { return Note{Rest: true, MS: ms} }
	n := func(i, ms int) Note { return Note{Index: i, MS: ms} }
	tests := []struct {
		name  string
		in    []Note
		o     FitOptions
		want  []Note
		warns int
	}{
		{"unchanged", []Note{n(120, 200), r(100), n(144, 300)}, FitOptions{}, []Note{n(120, 200), r(100), n(144, 300)}, 0},
		{"trim rests at the ends", []Note{r(300), n(120, 200), r(100)}, FitOptions{}, []Note{n(120, 200)}, 0},
		{"melody moves up one octave", []Note{n(96, 100), n(100, 100), n(140, 100)}, FitOptions{}, []Note{n(120, 100), n(124, 100), n(164, 100)}, 1},
		{"one note folds", []Note{n(120, 100), n(124, 100), n(240, 100)}, FitOptions{}, []Note{n(120, 100), n(124, 100), n(216, 100)}, 1},
		// Boundaries 0, 12, 13, 31 round to 10, 15, 30 on the grid.
		{"quantize to 5 ms", []Note{n(120, 12), n(122, 1), n(124, 18)}, FitOptions{}, []Note{n(120, 10), n(122, 5), n(124, 15)}, 0},
		{"drop a note shorter than the grid", []Note{n(120, 11), n(122, 1), n(124, 18)}, FitOptions{}, []Note{n(120, 10), n(124, 20)}, 1},
		{"merge rests", []Note{n(120, 100), r(50), r(50), n(122, 100)}, FitOptions{}, []Note{n(120, 100), r(100), n(122, 100)}, 0},
		{"split a long note", []Note{n(120, 3000)}, FitOptions{}, []Note{n(120, 1275), n(120, 1275), n(120, 450)}, 0},
		{"repeated note gets a gap", []Note{n(120, 100), n(120, 100)}, FitOptions{}, []Note{n(120, 95), r(5), n(120, 100)}, 0},
		{"cut at max notes", []Note{n(120, 100), r(100), n(122, 100), n(124, 100)}, FitOptions{MaxNotes: 2}, []Note{n(120, 100)}, 1},
		{"cut at max time", []Note{n(120, 1000), n(122, 1000)}, FitOptions{MaxMS: 1500}, []Note{n(120, 1000), n(122, 500)}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, warns := Fit(tc.in, tc.o)
			if !slices.Equal(got, tc.want) {
				t.Errorf("Fit = %v, want %v", got, tc.want)
			}
			if len(warns) != tc.warns {
				t.Errorf("warnings %q, want %d", warns, tc.warns)
			}
			checkPlayable(t, Melody(got), got)
		})
	}
}

func TestFitLimits(t *testing.T) {
	// 300 notes of 150 ms: 45 s, too long and too many.
	var in []Note
	for i := range 300 {
		in = append(in, Note{Index: 60 + i%200, MS: 150})
	}
	got, warns := Fit(in, FitOptions{})
	if len(got) != MaxNotesSealed || len(warns) == 0 {
		t.Errorf("%d notes, warnings %q", len(got), warns)
	}
	checkPlayable(t, Melody(got), got)
}
