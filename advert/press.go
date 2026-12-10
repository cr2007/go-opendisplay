package advert

import "slices"

// Press is a button press that a [PressTracker] found. Count is 1, or more
// when reports between two presses were missed.
type Press struct {
	ByteIndex int
	ButtonID  int
	Count     int
}

// PressTracker turns the button bytes of adverts and ReadMSD records into presses.
// The first report sets the baseline; a press before it does not count.
// It is not safe for concurrent use.
type PressTracker struct {
	index  []int
	slots  []*pressSlot
	loop   int
	reboot bool
	seen   bool
}

type pressSlot struct {
	raw    byte
	counts [8]int
}

const unknownCount = -1

// NewPressTracker returns a tracker for the given dynamic byte indices, as the
// device config assigns them to buttons (binary input button_data_byte_index).
// A repeated index counts once.
func NewPressTracker(byteIndices ...int) *PressTracker {
	t := &PressTracker{}
	for _, i := range byteIndices {
		if !slices.Contains(t.index, i) {
			t.index = append(t.index, i)
		}
	}
	t.slots = make([]*pressSlot, len(t.index))
	return t
}

// Feed reads one report and returns the presses since the last report, or nil.
// It drops a report whose loop counter is 1 to 4 behind the last one (a stale
// advert), unless the report is the first with the reboot flag.
func (t *PressTracker) Feed(a Advertisement) []Press {
	if !a.slots() {
		return nil
	}
	// Step 1: drop a stale report, and see a new reboot.
	rebooted := t.seen && a.RebootFlag && !t.reboot
	behind := (t.loop - a.LoopCounter) & 15
	stale := t.seen && !rebooted && behind >= 1 && behind <= 4
	first := !t.seen
	t.seen, t.loop, t.reboot = true, a.LoopCounter, a.RebootFlag
	if stale {
		return nil
	}
	// Step 2: compare each button byte with the last one.
	var out []Press
	for k, i := range t.index {
		if i < 0 || i >= len(a.DynamicData) {
			continue
		}
		if t.slots[k] == nil || rebooted {
			t.slots[k] = newPressSlot(rebooted)
		}
		s := t.slots[k]
		if n := s.update(DecodeButtonEvent(a.DynamicData[i], i), first); n > 0 {
			out = append(out, Press{ByteIndex: i, ButtonID: int(a.DynamicData[i] & 7), Count: n})
		}
	}
	return out
}

// newPressSlot gives a slot with unknown counts, or after a reboot the boot state: byte 0, all counts 0.
func newPressSlot(boot bool) *pressSlot {
	s := &pressSlot{}
	if !boot {
		s.counts = [8]int{unknownCount, unknownCount, unknownCount, unknownCount, unknownCount, unknownCount, unknownCount, unknownCount}
	}
	return s
}

// update stores e and returns the number of new presses it shows; a baseline shows none.
func (s *pressSlot) update(e ButtonEvent, baseline bool) int {
	last, known := s.raw, s.counts[e.ButtonID]
	s.raw, s.counts[e.ButtonID] = e.Raw, e.PressCount
	switch {
	case baseline:
		return 0
	case known == unknownCount:
		return 1
	case e.PressCount != known:
		return (e.PressCount - known) & 15
	case e.Pressed && last == e.Raw&0x7f:
		return 1
	}
	return 0
}
