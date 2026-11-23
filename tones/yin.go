package tones

import (
	"errors"
	"math"
	"slices"
)

// PCMOptions tunes FromPCM. Zero values use the defaults in brackets.
type PCMOptions struct {
	MinHz, MaxHz float64 // pitch search range [80, 5000]
	Threshold    float64 // YIN absolute threshold [0.15]; a frame with no dip below it is unvoiced
	SilenceDB    float64 // a frame this far below the loudest frame is silent [-30]
	MinNoteMS    int     // shorter segments join the segment before them [60]
}

const hopMS = 10 // one pitch estimate per 10 ms

// FromPCM tracks the pitch of mono samples with YIN (de Cheveigne and
// Kawahara, JASA 111(4), 2002) and cuts the track into notes. It works for
// one voice at a time: a whistle, a single instrument or a ringtone. It does
// not work for music with chords or several instruments. Fit the result
// before Melody.
func FromPCM(samples []float32, rate int, o PCMOptions) ([]Note, error) {
	if rate <= 0 {
		return nil, errors.New("tones: sample rate must be positive")
	}
	o.MinHz = cmp0(o.MinHz, 80)
	o.MaxHz = cmp0(o.MaxHz, 5000)
	o.Threshold = cmp0(o.Threshold, 0.15)
	o.SilenceDB = cmp0(o.SilenceDB, -30)
	o.MinNoteMS = int(cmp0(float64(o.MinNoteMS), 60))

	tauMin := max(2, int(float64(rate)/o.MaxHz))
	tauMax := int(float64(rate) / o.MinHz)
	w := 2 * tauMax // integration window: two periods of the lowest pitch
	hop := rate * hopMS / 1000
	if tauMin >= tauMax {
		return nil, errors.New("tones: the pitch range is empty at this sample rate")
	}

	// Frame energy first, to find the loudest frame.
	n := 0
	if len(samples) >= w+tauMax+1 {
		n = (len(samples)-w-tauMax-1)/hop + 1
	}
	rms := make([]float64, n)
	peak := 0.0
	for i := range rms {
		e := 0.0
		for _, v := range samples[i*hop : i*hop+w] {
			e += float64(v) * float64(v)
		}
		rms[i] = math.Sqrt(e / float64(w))
		peak = max(peak, rms[i])
	}
	floor := peak * math.Pow(10, o.SilenceDB/20)

	labels := make([]int, n) // firmware index per frame, 0 for no pitch
	d := make([]float64, tauMax+2)
	for i := range labels {
		if rms[i] <= floor || peak == 0 {
			continue
		}
		if hz := yin(samples[i*hop:], w, tauMin, tauMax, o.Threshold, d); hz > 0 {
			labels[i] = HzIndex(hz * float64(rate))
		}
	}
	// Frame i looks at the audio around i*hop + w/2.
	return segment(median(labels, 5), max(1, o.MinNoteMS/hopMS), w*500/rate, len(samples)*1000/rate), nil
}

// yin returns the pitch of x[:w] in cycles per sample, or 0 when the frame
// is aperiodic. d is scratch space of tauMax+2 values.
func yin(x []float32, w, tauMin, tauMax int, threshold float64, d []float64) float64 {
	// Steps 2 and 3: difference function and cumulative mean normalization.
	d[0] = 1
	sum := 0.0
	for tau := 1; tau <= tauMax+1; tau++ {
		s := 0.0
		for j := range w {
			v := float64(x[j]) - float64(x[j+tau])
			s += v * v
		}
		sum += s
		d[tau] = 1
		if sum > 0 {
			d[tau] = s * float64(tau) / sum
		}
	}
	// Step 4: the first dip below the threshold, down to its local minimum.
	for tau := tauMin; tau <= tauMax; tau++ {
		if d[tau] >= threshold {
			continue
		}
		for tau < tauMax && d[tau+1] < d[tau] {
			tau++
		}
		// Step 5: parabolic interpolation.
		t := float64(tau)
		if den := d[tau-1] - 2*d[tau] + d[tau+1]; den > 0 {
			t += (d[tau-1] - d[tau+1]) / (2 * den)
		}
		return 1 / t
	}
	return 0
}

// median filters labels with an odd window, to remove one-frame glitches.
func median(labels []int, win int) []int {
	out := make([]int, len(labels))
	buf := make([]int, 0, win)
	for i := range labels {
		buf = append(buf[:0], labels[max(0, i-win/2):min(len(labels), i+win/2+1)]...)
		slices.Sort(buf)
		out[i] = buf[len(buf)/2]
	}
	return out
}

// segment turns frame labels into notes. A segment shorter than minFrames
// joins the segment before it. padMS is the time before the first frame,
// and totalMS is the length of the audio.
func segment(labels []int, minFrames, padMS, totalMS int) []Note {
	type seg struct{ label, frames int }
	var segs []seg
	for _, l := range labels {
		switch {
		case len(segs) > 0 && segs[len(segs)-1].label == l:
			segs[len(segs)-1].frames++
		default:
			segs = append(segs, seg{l, 1})
		}
	}
	var out []seg
	for i, s := range segs {
		switch {
		case s.frames < minFrames && len(out) > 0:
			out[len(out)-1].frames += s.frames
		case s.frames < minFrames && i+1 < len(segs) && s.label != 0: // a short rest at the start stays
			segs[i+1].frames += s.frames
		case len(out) > 0 && out[len(out)-1].label == s.label:
			out[len(out)-1].frames += s.frames
		default:
			out = append(out, s)
		}
	}
	var notes []Note
	used := padMS
	for _, s := range out {
		ms := s.frames * hopMS
		notes = append(notes, Note{Index: s.label, Rest: s.label == 0, MS: ms})
		used += ms
	}
	if len(notes) > 0 {
		notes[0].MS += padMS
	}
	if len(notes) > 0 && totalMS > used { // frames do not cover the tail of the audio
		notes[len(notes)-1].MS += totalMS - used
	}
	return notes
}

func cmp0(v, def float64) float64 {
	if v == 0 {
		return def
	}
	return v
}
