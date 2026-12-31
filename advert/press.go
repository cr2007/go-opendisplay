package advert

import (
	"maps"
	"slices"
	"time"

	"github.com/cr2007/go-opendisplay/config"
)

// Press is a button press that a [PressTracker] found. Count is 1, or more
// when reports between two presses were missed.
type Press struct {
	ByteIndex int
	ButtonID  int
	Count     int
}

// PressTracker turns the button bytes of adverts and ReadMSD records into presses.
// The baseline is the first report that comes twice in a row: a press before it
// does not count, and a cached first report cannot be the baseline.
// It is not safe for concurrent use.
type PressTracker struct {
	index   []int
	shared  []bool
	slots   []*pressSlot
	recent  []string
	booted  map[string]time.Time
	pending string
	loop    int
	reboot  bool
	seen    bool
}

type pressSlot struct {
	raw    byte
	shared bool
	counts [8]int
}

const (
	unknownCount = -1
	recentKeys   = 8
	adcLadder    = 3
	lateCopyAge  = 45 * time.Second
)

// NewPressTracker returns a tracker for the given dynamic byte indices of GPIO
// buttons, as the device config assigns them (binary input button_data_byte_index).
// A repeated index counts once. Use [PressTrackerFor] when the config is at hand.
func NewPressTracker(byteIndices ...int) *PressTracker {
	t := &PressTracker{}
	for _, i := range byteIndices {
		t.add(i, false)
	}
	t.slots = make([]*pressSlot, len(t.index))
	return t
}

// PressTrackerFor returns a tracker for the binary inputs of a device config.
// The buttons of an ADC ladder (input type 3) share one count.
func PressTrackerFor(inputs []config.BinaryInputs) *PressTracker {
	t := &PressTracker{}
	for _, in := range inputs {
		t.add(int(in.ButtonDataByteIndex), in.InputType == adcLadder)
	}
	t.slots = make([]*pressSlot, len(t.index))
	return t
}

// add tracks byte index i once; shared marks a byte whose buttons share one count.
func (t *PressTracker) add(i int, shared bool) {
	n := slices.Index(t.index, i)
	if n < 0 {
		t.index, t.shared = append(t.index, i), append(t.shared, false)
		n = len(t.index) - 1
	}
	t.shared[n] = t.shared[n] || shared
}

// Feed reads one report and returns the presses since the last report, or nil.
// It drops a stale report and changes nothing: not the last one, but equal to one
// of the last 8 (with the reboot flag: to a flag report of the last 45 s); or 1 to
// 4 loop steps behind the last, unless it is the first with the reboot flag.
func (t *PressTracker) Feed(a Advertisement) []Press {
	if !a.slots() {
		return nil
	}
	// Step 1: set the baseline from a repeated report, and drop a stale report.
	first, rebooted, ok := t.accept(a)
	if !ok {
		return nil
	}
	var out []Press
	for n, i := range t.index {
		if i < 0 || i >= len(a.DynamicData) {
			continue
		}
		if t.slots[n] == nil || rebooted {
			t.slots[n] = newPressSlot(rebooted, t.shared[n])
		}
		if c := t.slots[n].update(DecodeButtonEvent(a.DynamicData[i], i), first); c > 0 {
			out = append(out, Press{ByteIndex: i, ButtonID: int(a.DynamicData[i] & 7), Count: c})
		}
	}
	return out
}

// accept checks a and keeps it as the last report. It is false for a report to drop.
func (t *PressTracker) accept(a Advertisement) (first, rebooted, ok bool) {
	k := t.key(a)
	if !t.seen && k != t.pending {
		t.pending = k
		return false, false, false
	}
	if t.seen && t.stale(a, k) {
		return false, false, false
	}
	first, rebooted = !t.seen, t.seen && a.RebootFlag && !t.reboot && !t.saved(k)
	t.seen, t.loop, t.reboot = true, a.LoopCounter, a.RebootFlag
	if len(t.recent) == 0 || t.recent[len(t.recent)-1] != k {
		t.recent = append(t.recent, k)
		if len(t.recent) > recentKeys {
			t.recent = t.recent[1:]
		}
	}
	if a.RebootFlag {
		if t.booted == nil {
			t.booted = map[string]time.Time{}
		}
		now := time.Now().Round(0)
		maps.DeleteFunc(t.booted, func(_ string, at time.Time) bool { return now.Sub(at) >= lateCopyAge })
		t.booted[k] = now
	}
	return first, rebooted, true
}

// saved reports that key k with a new reboot flag is a config save and not a restart: it has
// the buttons and counts of the last report, and a count is above 1. A restart sets them to 0.
func (t *PressTracker) saved(k string) bool {
	last := t.recent[len(t.recent)-1]
	same := slices.EqualFunc([]byte(k[1:]), []byte(last[1:]), func(a, b byte) bool { return a&0x7f == b&0x7f })
	return same && slices.ContainsFunc([]byte(k[1:]), func(b byte) bool { return DecodeButtonEvent(b, 0).PressCount > 1 })
}

func (t *PressTracker) key(a Advertisement) string {
	b := []byte{byte(a.LoopCounter)}
	if a.RebootFlag {
		b[0] |= 0x80
	}
	for _, i := range t.index {
		if i >= 0 && i < len(a.DynamicData) {
			b = append(b, a.DynamicData[i])
		}
	}
	return string(b)
}

// stale reports a report behind the last one, or a repeat of an older one.
// A new reboot flag restarts the loop counter, so then only a repeat is stale.
func (t *PressTracker) stale(a Advertisement, k string) bool {
	seen := slices.Contains(t.recent, k)
	if a.RebootFlag {
		seen = time.Since(t.booted[k]) < lateCopyAge
	}
	old := k != t.recent[len(t.recent)-1] && seen
	if a.RebootFlag && !t.reboot {
		return old
	}
	behind := (t.loop - a.LoopCounter) & 15
	return old || behind >= 1 && behind <= 4
}

// newPressSlot gives a slot with unknown counts, or after a reboot the boot state: byte 0, all counts 0.
func newPressSlot(boot, shared bool) *pressSlot {
	s := &pressSlot{shared: shared}
	if !boot {
		s.counts = [8]int{unknownCount, unknownCount, unknownCount, unknownCount, unknownCount, unknownCount, unknownCount, unknownCount}
	}
	return s
}

// update stores e and returns the number of new presses it shows; a baseline shows none.
// Byte 0 after a byte other than 0x80 shows a restart: the other counts are then unknown.
// A shared slot keeps its one count in counts[0].
func (s *pressSlot) update(e ButtonEvent, baseline bool) int {
	c := e.ButtonID
	if s.shared {
		c = 0
	}
	last, known := s.raw, s.counts[c]
	s.raw, s.counts[c] = e.Raw, e.PressCount
	switch {
	case baseline:
		return 0
	case e.Raw == 0 && last != 0x80:
		*s = *newPressSlot(false, s.shared)
		s.counts[0] = 0
		return 0
	case known == unknownCount:
		return 1
	case e.PressCount != known:
		return s.step(known, e.PressCount)
	case e.Pressed && last == e.Raw&0x7f, s.shared && e.Raw&7 != last&7:
		return 1
	}
	return 0
}

// step gives the presses from count known to count n. A shared count restarts
// at 1 after a pause, so there it gives the smaller of the step and n.
func (s *pressSlot) step(known, n int) int {
	d := (n - known) & 15
	if s.shared && n > 0 {
		return min(d, n)
	}
	return d
}
