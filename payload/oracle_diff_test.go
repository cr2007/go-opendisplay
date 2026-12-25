//go:build oracle

package payload

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/oracle"
)

type pyOut struct {
	Out   []byte
	Error string
}

func agree(t *testing.T, what string, got []byte, err error, py pyOut) {
	t.Helper()
	if (err != nil) != (py.Error != "") || !bytes.Equal(got, py.Out) {
		t.Errorf("%s: Go %x err %v, Python %x err %q", what, got, err, py.Out, py.Error)
	}
}

func TestDiffLedBuild(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 3000)
	for i := range n {
		s := ledSpec{Mode: r.IntN(18) - 1, Brightness: r.IntN(18), Reserved: []int{0, 0, 255, 256, r.IntN(300)}[r.IntN(5)]}
		for range 3 {
			s.Steps = append(s.Steps, [4]int{r.IntN(258) - 1, r.IntN(18) - 1, r.IntN(18) - 1, r.IntN(258) - 1})
		}
		cfg := LedFlashConfig{Mode: s.Mode, Brightness: s.Brightness, GroupRepeats: LedRepeatForever, Reserved: s.Reserved}
		if r.IntN(4) != 0 {
			g := []int{0, 1, 2, 253, 254, 255, 256, r.IntN(300)}[r.IntN(8)]
			s.GroupRepeats, cfg.GroupRepeats = &g, g
		}
		for k, st := range s.Steps {
			cfg.Steps[k] = LedFlashStep{st[0], st[1], st[2], st[3]}
		}
		got, err := cfg.Bytes()
		var py pyOut
		w.Call(t, map[string]any{"op": "led_build", "mode": s.Mode, "brightness": s.Brightness, "steps": s.Steps,
			"group_repeats": s.GroupRepeats, "reserved": s.Reserved}, &py)
		agree(t, fmt.Sprintf("case %d %+v", i, s), got, err, py)
	}
}

func TestDiffLedParse(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 3000)
	for i := range n {
		data := make([]byte, []int{0, 11, 12, 12, 12, 13, r.IntN(20)}[r.IntN(7)])
		for j := range data {
			data[j] = byte(r.IntN(256))
		}
		var py struct {
			ledSpec
			Error string
		}
		w.Call(t, map[string]any{"op": "led_parse", "data": data}, &py)
		cfg, err := ParseLedFlash(data)
		if (err != nil) != (py.Error != "") {
			t.Errorf("case %d %x: Go err %v, Python err %q", i, data, err, py.Error)
			continue
		}
		if err != nil {
			continue
		}
		got := ledSpec{Mode: cfg.Mode, Brightness: cfg.Brightness, Reserved: cfg.Reserved}
		if cfg.GroupRepeats != LedRepeatForever {
			got.GroupRepeats = &cfg.GroupRepeats
		}
		for _, s := range cfg.Steps {
			got.Steps = append(got.Steps, [4]int{s.Color, s.FlashCount, s.LoopDelayUnits, s.InterDelayUnits})
		}
		if !reflect.DeepEqual(got, py.ledSpec) {
			t.Errorf("case %d %x: Go %+v, Python %+v", i, data, got, py.ledSpec)
		}
	}
}

func randomNote(r *rand.Rand) string {
	return string("ABCDEFGHRrabcxZ"[r.IntN(15)]) + []string{"", "#", "s", "b", "S", "B", "x", "##"}[r.IntN(8)] +
		fmt.Sprint(r.IntN(15)-3) + []string{"", "", "+", "p", "P", "q", "++"}[r.IntN(7)]
}

func TestDiffNoteToIndex(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 3000)
	for range n {
		name := randomNote(r)
		if r.IntN(5) == 0 {
			name = []string{"REST", "rest", "Rest", " ", "\t" + name, name + "\n", "", fmt.Sprint(r.IntN(300))}[r.IntN(8)]
		}
		got, err := NoteToIndex(name)
		var py struct {
			Index *int
			Error string
		}
		w.Call(t, map[string]any{"op": "note", "name": name}, &py)
		disagreesWithPython := (err != nil) != (py.Error != "") || (err == nil && got != *py.Index)
		if disagreesWithPython {
			t.Errorf("note %q: Go %d err %v, Python %v err %q", name, got, err, py.Index, py.Error)
		}
	}
}

func TestDiffMelody(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 3000)
	for i := range n {
		var toks []string
		for range 1 + r.IntN(10) {
			item := []string{randomNote(r), "A4", "C#5", "R", "0", "144", fmt.Sprint(r.IntN(300))}[r.IntN(7)]
			dur := []string{"", ":" + fmt.Sprint(r.IntN(1400)), "/" + fmt.Sprint([]int{1, 2, 4, 8, 16, 32, 3, 0}[r.IntN(8)]) + []string{"", ".", "t", "..", ".t"}[r.IntN(5)]}[r.IntN(3)]
			toks = append(toks, item+dur)
		}
		notes := strings.Join(toks, []string{" ", ",", ", ", "\t", "  "}[r.IntN(5)])
		opts := map[string]int{}
		o := DefaultMelodyOptions()
		if r.IntN(2) == 0 {
			o.Tempo = r.IntN(420) - 10
			opts["tempo"] = o.Tempo
		}
		if r.IntN(3) == 0 {
			o.DefaultLength = []int{1, 2, 4, 8, 16, 32, 3, 0}[r.IntN(8)]
			opts["default_length"] = o.DefaultLength
			if o.DefaultLength == 0 {
				o.DefaultLength = -1
			}
		}
		if r.IntN(3) == 0 {
			o.DefaultMS = r.IntN(1400) - 50
			opts["default_ms"] = o.DefaultMS
		}
		if r.IntN(3) == 0 {
			o.Repeats = r.IntN(260) - 2
			opts["repeats"] = o.Repeats
		}
		cfg, err := BuzzerMelody(notes, o)
		var got []byte
		if err == nil {
			got, err = cfg.Bytes()
		}
		var py pyOut
		w.Call(t, map[string]any{"op": "melody", "notes": notes, "opts": opts}, &py)
		agree(t, fmt.Sprintf("case %d %q %v", i, notes, opts), got, err, py)
	}
}

func TestDiffSingleTone(t *testing.T) {
	w := oracle.Start(t)
	n, r := oracle.Cases(t, 3000)
	for range n {
		hz, ms, rep := r.IntN(30000)-10, r.IntN(2000)-10, r.IntN(300)-5
		got, err := BuzzerSingleTone(hz, ms, rep).Bytes()
		var py pyOut
		w.Call(t, map[string]any{"op": "single_tone", "hz": hz, "ms": ms, "repeats": rep}, &py)
		agree(t, fmt.Sprintf("single tone %d %d %d", hz, ms, rep), got, err, py)
	}
}
