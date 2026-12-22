package advert

import (
	"math/rand/v2"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
)

func ladder() *PressTracker {
	return PressTrackerFor([]config.BinaryInputs{{InputType: 3, ButtonDataByteIndex: 0}})
}

func feedSeq(tr *PressTracker, bs ...byte) [][]Press {
	var out [][]Press
	tr.Feed(v1(0, false, bs[0]))
	for i, b := range bs {
		out = append(out, tr.Feed(v1(i, false, b)))
	}
	return out
}

func TestPressTrackerForLadderReset(t *testing.T) {
	got := feedSeq(ladder(), 0x00, 0x89, 0x09, 0x92, 0x12, 0x8a, 0x0a)
	p := got[5]
	notOnePressOfID2 := len(p) != 1 || p[0].ButtonID != 2 || p[0].Count != 1
	if notOnePressOfID2 {
		t.Fatalf("press after the 5 s reset gave %+v, want one press of id 2", p)
	}
}

func TestPressTrackerForLadderSharedCount(t *testing.T) {
	got := feedSeq(ladder(), 0x00, 0x8a, 0x0a, 0x91, 0x11, 0x9a, 0x1a)
	for _, n := range []int{1, 3, 5} {
		if p := got[n]; len(p) != 1 || p[0].Count != 1 {
			t.Fatalf("report %d gave %+v, want one press", n, p)
		}
	}
}

func TestPressTrackerForLadderOtherIDAfterReset(t *testing.T) {
	got := feedSeq(ladder(), 0x00, 0x8a, 0x0a, 0x09)
	if p := got[3]; len(p) != 1 || p[0].ButtonID != 1 {
		t.Fatalf("release-only tap of id 1 after the reset gave %+v", p)
	}
}

func TestPressTrackerForGPIOKeepsOwnCounts(t *testing.T) {
	tr := PressTrackerFor([]config.BinaryInputs{{InputType: 1, ButtonDataByteIndex: 0}, {InputType: 1, ButtonDataByteIndex: 0}})
	if len(tr.index) != 1 || tr.shared[0] {
		t.Fatalf("index %v shared %v, want one GPIO byte", tr.index, tr.shared)
	}
	got := feedSeq(tr, 0x0a, 0x91, 0x11, 0x92, 0x12)
	if p := got[3]; len(p) != 1 || p[0].Count != 1 {
		t.Fatalf("GPIO press gave %+v", p)
	}
}

// FuzzPressTrackerLadder models an ADC ladder: one count for all buttons, which
// restarts at 1 after a pause. Each press shows in at least one advert.
func FuzzPressTrackerLadder(f *testing.F) {
	f.Add(uint64(1), []byte{0x12, 0x11, 0x52, 0x52, 0x0a})
	f.Add(uint64(3), recorded)
	f.Fuzz(func(t *testing.T, seed uint64, plan []byte) {
		r := rand.New(rand.NewPCG(seed, 0))
		tr := ladder()
		var got, want [8]int
		count, loop, b0 := 0, 0, byte(0)
		send := func() {
			for _, p := range tr.Feed(v1(loop, false, b0)) {
				got[p.ButtonID] += p.Count
			}
		}
		send()
		send()
		for _, step := range plan {
			id := int(step & 7)
			if step&0x10 != 0 {
				count = 0
			}
			count = (count + 1) & 15
			want[id]++
			press := byte(id) | byte(count)<<3
			needsReleaseFirst := step&0x40 == 0 || press == 0 || press == b0
			if needsReleaseFirst {
				loop++
				b0 = press | 0x80
				send()
			}
			loop++
			b0 = press
			for range 1 + r.IntN(3) {
				send()
			}
		}
		if got != want {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}
