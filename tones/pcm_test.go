package tones

import (
	"math"
	"strconv"
	"testing"

	"github.com/cr2007/go-opendisplay/payload"
)

// refMelody has notes from 440 Hz to 3136 Hz, one quarter tone (F5+), rests
// of 100 ms and more, and a note that repeats after a rest.
const refMelody = "A4:300 C5:250 E5:250 R:150 A5:400 G5:200 F5+:200 E5:300 R:200 D5:250 " +
	"F5:250 B5:300 C6:350 R:100 C6:250 E7:200 G7:250 R:120 A5:500"

func refNotes(t *testing.T) []Note {
	t.Helper()
	c, err := payload.BuzzerMelody(refMelody, payload.DefaultMelodyOptions())
	if err != nil {
		t.Fatal(err)
	}
	var notes []Note
	for _, s := range c.Patterns[0].Steps {
		notes = append(notes, Note{Index: int(s.FrequencyIndex), Rest: s.FrequencyIndex == 0, MS: int(s.DurationUnits) * UnitMS})
	}
	return notes
}

// synth renders notes as a sine or a square wave at amplitude 0.5.
func synth(notes []Note, rate int, square bool) []float32 {
	var out []float32
	phase := 0.0
	for _, n := range notes {
		for range n.MS * rate / 1000 {
			v := 0.0
			if !n.Rest {
				phase += 2 * math.Pi * IndexHz(n.Index) / float64(rate)
				v = 0.5 * math.Sin(phase)
				if square {
					v = 0.5 * math.Copysign(1, v)
				}
			}
			out = append(out, float32(v))
		}
	}
	return out
}

// fMeasure is the note-level F-measure of mir_eval.transcription without
// offsets: a note matches when its onset is within 50 ms and its pitch within
// 50 cents (one index). shortcut: greedy matching by nearest onset, not the
// maximum bipartite matching of mir_eval; the two agree when the notes are
// far apart, as in these tests.
func fMeasure(ref, est []Note) (p, r, f float64) {
	type on struct{ t, idx int }
	onsets := func(ns []Note) (o []on) {
		t := 0
		for _, n := range ns {
			if !n.Rest {
				o = append(o, on{t, n.Index})
			}
			t += n.MS
		}
		return o
	}
	ro, eo := onsets(ref), onsets(est)
	used := make([]bool, len(eo))
	match := 0
	for _, a := range ro {
		best := -1
		for j, b := range eo {
			d := abs(a.t - b.t)
			if !used[j] && d <= 50 && abs(a.idx-b.idx) <= 1 && (best < 0 || d < abs(a.t-eo[best].t)) {
				best = j
			}
		}
		if best >= 0 {
			used[best] = true
			match++
		}
	}
	if match == 0 {
		return 0, 0, 0
	}
	p, r = float64(match)/float64(len(eo)), float64(match)/float64(len(ro))
	return p, r, 2 * p * r / (p + r)
}

func TestFromPCMSynthetic(t *testing.T) {
	ref := refNotes(t)
	for _, rate := range []int{44100, 48000} {
		for _, square := range []bool{false, true} {
			wave := map[bool]string{false: "sine", true: "square"}[square]
			t.Run(wave+"/"+strconv.Itoa(rate), func(t *testing.T) {
				samples, gotRate, err := Decode(writeWAV(synth(ref, rate, square), rate, 1, 16, 1, false))
				if err != nil || gotRate != rate {
					t.Fatalf("Decode: %d Hz, %v", gotRate, err)
				}
				checkTranscription(t, ref, samples, rate)
			})
		}
	}
}

// checkTranscription runs FromPCM and Fit and wants F of at least 0.9.
func checkTranscription(t *testing.T, ref []Note, samples []float32, rate int) {
	t.Helper()
	notes, err := FromPCM(samples, rate, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fit, warns := Fit(notes, FitOptions{})
	m := Melody(fit)
	checkPlayable(t, m, fit)
	p, r, f := fMeasure(ref, fit)
	t.Logf("P %.3f R %.3f F %.3f, warnings %q\n%s", p, r, f, warns, m)
	if f < 0.9 {
		t.Errorf("F-measure %.3f, want at least 0.9", f)
	}
}

func TestFromPCMSilence(t *testing.T) {
	notes, err := FromPCM(make([]float32, 44100), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if fit, _ := Fit(notes, FitOptions{}); len(fit) != 0 {
		t.Errorf("silence gives %v", fit)
	}
}

func TestFromPCMLowVoice(t *testing.T) {
	// A melody at 110 to 220 Hz plays two octaves up.
	low := []Note{{Index: 72, MS: 400}, {Index: 80, MS: 400}, {Index: 96, MS: 400}}
	notes, err := FromPCM(synth(low, 44100, false), 44100, PCMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fit, _ := Fit(notes, FitOptions{})
	want := []Note{{Index: 120, MS: 400}, {Index: 128, MS: 400}, {Index: 144, MS: 400}}
	if _, _, f := fMeasure(want, fit); f < 0.9 {
		t.Errorf("Fit(FromPCM) = %v, want %v", fit, want)
	}
}
