package payload

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	anchorHz          = 13.75
	durationUnitMS    = 5
	stepsPerOctave    = 24
	c0Index           = 6
	maxMelodySteps    = 120
	maxNoteDurationMS = 1275
	stepSlipMS        = 10
	patternGapMS      = 20
)

var noteSemitones = map[byte]int{'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11}

var validFracs = map[int]bool{1: true, 2: true, 4: true, 8: true, 16: true, 32: true}

// HzToIndex converts Hz to the firmware quarter-tone index, the inverse of
// Freq(idx) = 13.75 * 2^(idx/24). Zero or negative Hz gives 0 (silence).
func HzToIndex(hz int) int {
	if hz <= 0 {
		return 0
	}
	idx := int(math.RoundToEven(stepsPerOctave * math.Log2(float64(hz)/anchorHz)))
	return max(1, min(255, idx))
}

// MsToUnits converts milliseconds to 5 ms duration units, clamped to 1-255.
func MsToUnits(ms int) int {
	return max(1, min(255, int(math.RoundToEven(float64(ms)/durationUnitMS))))
}

// splitNote splits an upper-case note name: a letter A-G, one of "#SB" or
// nothing, an octave with an optional "-", and one of "+P" or nothing.
func splitNote(s string) (accidental, octave string, quarter, ok bool) {
	if s == "" || !strings.Contains("ABCDEFG", s[:1]) {
		return "", "", false, false
	}
	octave = s[1:]
	if octave != "" && strings.Contains("#SB", octave[:1]) {
		accidental, octave = octave[:1], octave[1:]
	}
	if octave, quarter = strings.CutSuffix(octave, "+"); !quarter {
		octave, quarter = strings.CutSuffix(octave, "P")
	}
	return accidental, octave, quarter, isDigits(strings.TrimPrefix(octave, "-"))
}

// NoteToIndex converts a note name to its firmware quarter-tone index.
//
// Grammar, case-insensitive: letter (A-G), optional accidental (# or s for
// sharp, b for flat), octave (-1 to 10), optional quarter-tone (+ or p).
// R and REST give 0. Examples: A4 is 120, C#5 is 128, A4+ is 121.
// Only ASCII digits are accepted.
func NoteToIndex(name string) (int, error) {
	// Step 1: give 0 for a rest.
	text := strings.ToUpper(strings.TrimSpace(name))
	if text == "R" || text == "REST" {
		return 0, nil
	}
	// Step 2: match the note name.
	accidental, octaveText, quarter, ok := splitNote(text)
	if !ok {
		unknownLetter := text != "" && unicode.IsLetter(rune(text[0])) && !strings.ContainsRune("ABCDEFG", rune(text[0]))
		if unknownLetter {
			return 0, fmt.Errorf("payload: unknown note letter %q", text[:1])
		}
		return 0, fmt.Errorf("payload: invalid note name %q", name)
	}
	// Step 3: compute the semitone and the octave.
	semi := noteSemitones[text[0]]
	switch accidental {
	case "#", "S":
		semi++
	case "B":
		semi--
	}
	octave, err := strconv.Atoi(octaveText)
	octaveOutOfRange := err != nil || octave < -1 || octave > 10
	if octaveOutOfRange {
		return 0, fmt.Errorf("payload: octave %s out of range (-1..10)", octaveText)
	}
	// Step 4: compute and check the index.
	idx := c0Index + stepsPerOctave*octave + 2*semi
	if quarter {
		idx++
	}
	if idx < 1 || idx > 255 {
		return 0, fmt.Errorf("payload: note %q maps to index %d, outside 1..255", name, idx)
	}
	return idx, nil
}

// BuzzerStep is one tone: frequency index 0 (silence) to 255, for a duration
// in 5 ms units (0-255). The firmware skips a step of 0 units.
type BuzzerStep struct {
	FrequencyIndex uint8
	DurationUnits  uint8
}

// BuzzerPattern is a sequence of steps.
type BuzzerPattern struct {
	Steps []BuzzerStep
}

// BuzzerActivateConfig is the payload of buzzer activate (0x0077).
type BuzzerActivateConfig struct {
	Patterns     []BuzzerPattern
	OuterRepeats int // 0-255; the firmware plays 0 once
}

// Bytes encodes c as [repeats][n_patterns] then [n_steps][freq][dur]... per pattern.
func (c BuzzerActivateConfig) Bytes() ([]byte, error) {
	if c.OuterRepeats < 0 || c.OuterRepeats > 255 {
		return nil, fmt.Errorf("payload: outer repeats %d out of range (0..255)", c.OuterRepeats)
	}
	if len(c.Patterns) > 255 {
		return nil, fmt.Errorf("payload: %d patterns, more than 255", len(c.Patterns))
	}
	b := []byte{byte(c.OuterRepeats), byte(len(c.Patterns))}
	for _, p := range c.Patterns {
		if len(p.Steps) > 255 {
			return nil, fmt.Errorf("payload: %d steps in a pattern, more than 255", len(p.Steps))
		}
		b = append(b, byte(len(p.Steps)))
		for _, s := range p.Steps {
			b = append(b, s.FrequencyIndex, s.DurationUnits)
		}
	}
	return b, nil
}

// MaxPlayTime gives the longest time that the firmware plays c: each step with
// 10 ms of loop delay, 20 ms after each pattern, and each repeat (0 plays once).
func (c BuzzerActivateConfig) MaxPlayTime() time.Duration {
	ms := int64(0)
	for _, p := range c.Patterns {
		ms += patternGapMS
		for _, s := range p.Steps {
			ms += int64(s.DurationUnits)*durationUnitMS + stepSlipMS
		}
	}
	return time.Duration(ms*int64(max(1, c.OuterRepeats))) * time.Millisecond
}

// BuzzerSingleTone builds a one-step config from Hz and milliseconds.
// A repeat count below 1 becomes 1.
func BuzzerSingleTone(hz, ms, repeats int) BuzzerActivateConfig {
	step := BuzzerStep{uint8(HzToIndex(hz)), uint8(MsToUnits(ms))}
	return BuzzerActivateConfig{Patterns: []BuzzerPattern{{Steps: []BuzzerStep{step}}}, OuterRepeats: max(1, repeats)}
}

// MelodyOptions controls BuzzerMelody. Start from DefaultMelodyOptions.
type MelodyOptions struct {
	Tempo         int // beats per minute, more than 0; only affects /frac durations
	Repeats       int // whole-melody repeats, 1-255
	DefaultMS     int // duration of a token with no marker, when DefaultLength is 0
	DefaultLength int // note fraction for a token with no marker; 0 means not set
}

// DefaultMelodyOptions returns tempo 120, 1 repeat, 200 ms default duration.
func DefaultMelodyOptions() MelodyOptions {
	return MelodyOptions{Tempo: 120, Repeats: 1, DefaultMS: 200}
}

// BuzzerMelody builds a one-pattern config from compact melody notation.
//
// Tokens are separated by whitespace or commas. Each token is item[duration].
// The item is a raw index (0-255), R or REST, or a note name (see
// NoteToIndex). The duration is ":ms" or "/frac" with frac 1, 2, 4, 8, 16
// or 32, plus an optional "." (dotted) or "t" (triplet). A "/frac" duration is
// (4 * 60000 / tempo) / frac ms. A duration above 1275 ms is an error.
func BuzzerMelody(notes string, o MelodyOptions) (BuzzerActivateConfig, error) {
	if o.Tempo <= 0 {
		return BuzzerActivateConfig{}, fmt.Errorf("payload: tempo must be positive, got %d", o.Tempo)
	}
	if o.Repeats < 1 || o.Repeats > 255 {
		return BuzzerActivateConfig{}, fmt.Errorf("payload: repeats must be in 1..255, got %d", o.Repeats)
	}
	if o.DefaultLength != 0 && !validFracs[o.DefaultLength] {
		return BuzzerActivateConfig{}, fmt.Errorf("payload: default length must be 1, 2, 4, 8, 16 or 32, got %d", o.DefaultLength)
	}
	if strings.Contains(notes, "|") {
		return BuzzerActivateConfig{}, errors.New("payload: multi-pattern not supported in compact form")
	}
	tokens := strings.FieldsFunc(notes, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(tokens) == 0 {
		return BuzzerActivateConfig{}, errors.New("payload: melody is empty")
	}
	if len(tokens) > maxMelodySteps {
		return BuzzerActivateConfig{}, fmt.Errorf("payload: melody has %d steps, exceeding the %d-step limit", len(tokens), maxMelodySteps)
	}
	steps := make([]BuzzerStep, len(tokens))
	for i, tok := range tokens {
		s, err := parseToken(tok, o)
		if err != nil {
			return BuzzerActivateConfig{}, fmt.Errorf("payload: token %d %q: %w", i+1, tok, err)
		}
		steps[i] = s
	}
	return BuzzerActivateConfig{Patterns: []BuzzerPattern{{Steps: steps}}, OuterRepeats: o.Repeats}, nil
}

// isDigits reports whether s is not empty and has only ASCII digits.
func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// parseToken gives the step of one melody token: a note, rest or raw index, then a duration.
func parseToken(tok string, o MelodyOptions) (BuzzerStep, error) {
	// Step 1: split the note from the duration.
	item, marker := tok, ""
	if i := strings.IndexAny(tok, ":/"); i >= 0 {
		item, marker = tok[:i], tok[i:]
	}
	// Step 2: find the frequency index.
	var index int
	switch u := strings.ToUpper(item); {
	case item == "":
		return BuzzerStep{}, errors.New("missing note before duration")
	case u == "R" || u == "REST":
	case item[0] >= '0' && item[0] <= '9':
		if !isDigits(item) {
			return BuzzerStep{}, fmt.Errorf("invalid raw index %q", item)
		}
		n, err := strconv.Atoi(item)
		if err != nil || n > 255 {
			return BuzzerStep{}, fmt.Errorf("raw index %s out of range (0..255)", item)
		}
		index = n
	default:
		n, err := NoteToIndex(item)
		if err != nil {
			return BuzzerStep{}, err
		}
		index = n
	}
	// Step 3: find the duration.
	ms, err := durationMS(marker, o)
	if err != nil {
		return BuzzerStep{}, err
	}
	return BuzzerStep{uint8(index), uint8(MsToUnits(int(math.RoundToEven(ms))))}, nil
}

// fractionMS gives the milliseconds of a 1/frac note at tempo quarter notes per minute.
func fractionMS(frac int, dotted, triplet bool, tempo int) float64 {
	ms := (4 * 60000 / float64(tempo)) / float64(frac)
	if dotted {
		ms *= 1.5
	}
	if triplet {
		ms *= 2.0 / 3.0
	}
	return ms
}

// durationMS gives the milliseconds of a ":ms" or "/frac" marker.
// An empty marker gives the default of o.
func durationMS(marker string, o MelodyOptions) (float64, error) {
	// Step 1: use the default or a ms value.
	var ms float64
	switch {
	case marker == "" && o.DefaultLength != 0:
		ms = fractionMS(o.DefaultLength, false, false, o.Tempo)
	case marker == "":
		ms = float64(o.DefaultMS)
	case marker[0] == ':':
		if !isDigits(marker[1:]) {
			return 0, fmt.Errorf("invalid duration %q", marker)
		}
		n, err := strconv.Atoi(marker[1:])
		if err != nil {
			n = math.MaxInt
		}
		if n < 1 {
			return 0, fmt.Errorf("duration %q must be at least 1 ms", marker)
		}
		ms = float64(n)
	// Step 2: parse a note fraction.
	default:
		digits := strings.TrimRight(marker[1:], ".t")
		modifier := marker[1+len(digits):]
		if !isDigits(digits) {
			return 0, fmt.Errorf("invalid duration %q", marker)
		}
		frac, err := strconv.Atoi(digits)
		if err != nil || !validFracs[frac] {
			return 0, fmt.Errorf("invalid note fraction %s (allowed: 1, 2, 4, 8, 16, 32)", digits)
		}
		dotted, triplet := strings.Contains(modifier, "."), strings.Contains(modifier, "t")
		if dotted && triplet {
			return 0, errors.New("dotted '.' and triplet 't' modifiers cannot be combined")
		}
		if len(modifier) > 1 {
			return 0, fmt.Errorf("invalid duration modifier %q", modifier)
		}
		ms = fractionMS(frac, dotted, triplet, o.Tempo)
	}
	// Step 3: check the upper limit.
	if ms > maxNoteDurationMS {
		return 0, fmt.Errorf("duration %.0f ms exceeds %d ms", ms, maxNoteDurationMS)
	}
	return ms, nil
}
