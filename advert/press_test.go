package advert

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func v1(loop int, reboot bool, b0 byte) Advertisement {
	dyn := make([]byte, 11)
	dyn[0] = b0
	return Advertisement{Format: FormatV1, LoopCounter: loop & 15, RebootFlag: reboot, DynamicData: dyn}
}

var recorded = []byte{0x0a, 0x92, 0x12, 0x9a, 0x1a, 0xa2, 0x22, 0xaa, 0x2a, 0x89, 0x09, 0x91, 0x11, 0x88, 0x08, 0xb2, 0x32, 0xba, 0x3a, 0x99, 0x19}

func feedAll(tr *PressTracker, bs []byte) []int {
	var ids []int
	tr.Feed(v1(0, false, bs[0]))
	for i, b := range bs {
		for _, p := range tr.Feed(v1(i, false, b)) {
			for range p.Count {
				ids = append(ids, p.ButtonID)
			}
		}
	}
	return ids
}

func TestPressTrackerRecorded(t *testing.T) {
	want := []int{2, 2, 2, 2, 1, 1, 0, 2, 2, 1}
	if got := feedAll(NewPressTracker(0), recorded); !slices.Equal(got, want) {
		t.Fatalf("all adverts: got %v, want %v", got, want)
	}
	var releases []byte
	for _, b := range recorded {
		if b&0x80 == 0 {
			releases = append(releases, b)
		}
	}
	if got := feedAll(NewPressTracker(0), releases); !slices.Equal(got, want) {
		t.Fatalf("releases only: got %v, want %v", got, want)
	}
}

func TestPressTrackerFirstPressOfNewIDIsReleaseOnly(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(0, false, 0x19))
	tr.Feed(v1(0, false, 0x19))
	got := tr.Feed(v1(1, false, 0x3a))
	notOnePressOfID2 := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
	if notOnePressOfID2 {
		t.Fatalf("got %+v, want one press of id 2", got)
	}
}

func TestPressTrackerIgnoresStaleAdvert(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(4, false, 0x2a))
	tr.Feed(v1(4, false, 0x2a))
	tr.Feed(v1(5, false, 0x89))
	if got := tr.Feed(v1(4, false, 0x2a)); got != nil {
		t.Fatalf("stale advert gave %+v", got)
	}
	if got := tr.Feed(v1(5, false, 0x89)); got != nil {
		t.Fatalf("repeat after stale advert gave %+v", got)
	}
}

func TestPressTrackerConfigSaveGivesNoPress(t *testing.T) {
	for _, b := range []byte{0x12, 0x1a, 0x7a, 0x92} {
		tr := NewPressTracker(0)
		tr.Feed(v1(3, false, b))
		tr.Feed(v1(3, false, b))
		if got := tr.Feed(v1(4, true, b)); got != nil {
			t.Errorf("byte %#02x after a config save gave %+v, want no press", b, got)
		}
		if got := tr.Feed(v1(5, true, b+8)); b != 0x7a && len(got) != 1 {
			t.Errorf("the press after the save gave %+v, want 1 press", got)
		}
	}
}

func TestPressTrackerConfigSaveAtARelease(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x12))
	tr.Feed(v1(3, false, 0x12))
	if got := tr.Feed(v1(4, false, 0x9a)); len(got) != 1 {
		t.Fatalf("the press gave %+v, want 1 press", got)
	}
	if got := tr.Feed(v1(5, true, 0x1a)); got != nil {
		t.Errorf("the release after a config save gave %+v, want no press", got)
	}
}

func TestPressTrackerRebootCountsWakeClick(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	got := tr.Feed(v1(0, true, 0x0a))
	notWakeClick := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
	if notWakeClick {
		t.Fatalf("got %+v, want the wake click of id 2", got)
	}
	if got := tr.Feed(v1(1, true, 0x0a)); got != nil {
		t.Fatalf("repeat with the reboot flag gave %+v", got)
	}
}

func TestPressTrackerSharedCountReset(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(0, false, 0x09))
	tr.Feed(v1(0, false, 0x09))
	got := tr.Feed(v1(1, false, 0x89))
	if len(got) != 1 || got[0].ButtonID != 1 {
		t.Fatalf("got %+v, want a press of id 1 after the 5 s count reset", got)
	}
}

func TestPressTrackerSkipsOtherBytesAndPayloads(t *testing.T) {
	tr := NewPressTracker(0)
	a := v1(0, false, 0x0a)
	a.DynamicData[3] = 0x55
	tr.Feed(a)
	tr.Feed(a)
	a = v1(1, false, 0x0a)
	a.DynamicData[3] = 0x77
	if got := tr.Feed(a); got != nil {
		t.Fatalf("change of a sensor byte gave %+v", got)
	}
	if got := tr.Feed(Advertisement{Format: FormatLegacy}); got != nil {
		t.Fatalf("legacy payload gave %+v", got)
	}
}

// FuzzPressTracker models GPIO buttons that share byte 0 and checks that each press
// counts once, when each press shows in at least one advert, adverts can repeat,
// and an older advert can come again.
func FuzzPressTracker(f *testing.F) {
	f.Add(uint64(1), recorded)
	f.Add(uint64(7), []byte{0x00, 0x13, 0x42, 0xff})
	f.Fuzz(func(t *testing.T, seed uint64, plan []byte) {
		r := rand.New(rand.NewPCG(seed, 0))
		var counts [8]int
		loop, b0 := 0, byte(0)
		tr := NewPressTracker(0)
		got, want := [8]int{}, [8]int{}
		type report struct {
			loop int
			b0   byte
		}
		var sent []report
		feed := func(r report) {
			for _, p := range tr.Feed(v1(r.loop, false, r.b0)) {
				got[p.ButtonID] += p.Count
			}
		}
		send := func() {
			sent = append(sent, report{loop, b0})
			feed(sent[len(sent)-1])
		}
		send()
		send()
		for _, step := range plan {
			id := int(step & 7)
			counts[id] = (counts[id] + 1) & 15
			want[id]++
			press := byte(id) | byte(counts[id])<<3
			loop++
			b0 = press | 0x80
			if step&0x40 == 0 || press == 0 {
				send()
			}
			loop++
			b0 = press
			send()
			for range r.IntN(3) {
				send()
			}
			if step&0x20 != 0 && len(sent) > 2 {
				feed(sent[len(sent)-2-r.IntN(min(len(sent)-2, 3))])
			}
		}
		if got != want {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
}

func TestPressTrackerRepeatedIndexCountsOnce(t *testing.T) {
	tr := NewPressTracker(0, 0)
	tr.Feed(v1(0, false, 0x0a))
	tr.Feed(v1(0, false, 0x0a))
	if got := tr.Feed(v1(1, false, 0x12)); len(got) != 1 {
		t.Fatalf("got %+v, want one press", got)
	}
}

func TestPressTrackerStaleRepeatStaysDropped(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(5, false, 0x2a))
	tr.Feed(v1(5, false, 0x2a))
	tr.Feed(v1(6, false, 0xb2))
	for range 2 {
		if got := tr.Feed(v1(5, false, 0x2a)); got != nil {
			t.Fatalf("stale advert or its repeat gave %+v", got)
		}
	}
	if got := tr.Feed(v1(7, false, 0x32)); got != nil {
		t.Fatalf("release of the counted press gave %+v", got)
	}
}

func TestPressTrackerDropsOldReplay(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(1, false, 0x0a))
	tr.Feed(v1(1, false, 0x0a))
	for i, b := range []byte{0x12, 0x1a, 0x22, 0x2a, 0x32} {
		tr.Feed(v1(2+i, false, b))
	}
	if got := tr.Feed(v1(1, false, 0x0a)); got != nil {
		t.Fatalf("replay of a report 5 publishes old gave %+v", got)
	}
}

func TestPressTrackerCachedFirstReportIsNoBaseline(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x12))
	for range 2 {
		if got := tr.Feed(v1(9, false, 0x08)); got != nil {
			t.Fatalf("fresh report after a cached one gave %+v", got)
		}
	}
	if got := tr.Feed(v1(10, false, 0x92)); len(got) != 1 || got[0].ButtonID != 2 {
		t.Fatalf("got %+v, want a press of id 2", got)
	}
}

func TestPressTrackerUnseenRestart(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(7, false, 0x19))
	tr.Feed(v1(7, false, 0x19))
	if got := tr.Feed(v1(0, false, 0x00)); got != nil {
		t.Fatalf("byte 0 after a restart gave %+v", got)
	}
	got := tr.Feed(v1(1, false, 0x0a))
	notOnePressOfID2 := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
	if notOnePressOfID2 {
		t.Fatalf("got %+v, want one press of id 2", got)
	}
	got = tr.Feed(v1(2, false, 0x09))
	notOnePressOfID1 := len(got) != 1 || got[0].ButtonID != 1 || got[0].Count != 1
	if notOnePressOfID1 {
		t.Fatalf("got %+v, want one press of id 1", got)
	}
}

func TestPressTrackerCountsMissedPresses(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(0, false, 0x09))
	tr.Feed(v1(0, false, 0x09))
	if got := tr.Feed(v1(1, false, 0x21)); len(got) != 1 || got[0].Count != 3 {
		t.Fatalf("count 1 then 4: %+v, want one Press with Count 3", got)
	}
}
