package advert

import (
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// restarted gives a tracker that saw a restart, its wake click, and 9 presses of button 2.
func restarted() *PressTracker {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(0, true, 0x0a))
	pressNine(tr)
	return tr
}

func pressNine(tr *PressTracker) {
	for i := range 9 {
		tr.Feed(v1(1+i, false, 0x12+byte(i)*8))
	}
}

func TestPressTrackerOldRebootAdvertGivesNoPress(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(0, true, 0x0a))
	for i, b := range []byte{0x12, 0x92, 0x12, 0x92, 0x12, 0x92, 0x12, 0x92, 0x12} {
		tr.Feed(v1(1+i, false, b))
	}
	if got := tr.Feed(v1(0, true, 0x0a)); got != nil {
		t.Fatalf("old reboot advert gave %+v, want no press", got)
	}
}

func TestPressTrackerLateRebootAdvertKeepsCounts(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(0, true, 0x0a))
	for i := range 8 {
		tr.Feed(v1(1+i, false, 0x2a))
	}
	late := tr.Feed(v1(0, true, 0x0a))
	next := tr.Feed(v1(9, false, 0x2a))
	if late != nil || next != nil {
		t.Fatalf("late %+v, next %+v; want no press", late, next)
	}
}

func TestPressTrackerLateSecondRebootAdvert(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(0, true, 0x0a))
	tr.Feed(v1(1, true, 0x0a))
	for i := range 8 {
		tr.Feed(v1(2+i, false, 0x2a))
	}
	late := tr.Feed(v1(1, true, 0x0a))
	next := tr.Feed(v1(10, false, 0x2a))
	if late != nil || next != nil {
		t.Fatalf("late %+v, next %+v; want no press", late, next)
	}
}

func TestPressTrackerLateRebootAdvertInRebootWindow(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	for i := range 10 {
		tr.Feed(v1(i, true, 0x0a+byte(i)*8))
	}
	if got := tr.Feed(v1(0, true, 0x0a)); got != nil {
		t.Fatalf("late first reboot advert gave %+v", got)
	}
}

func TestPressTrackerLaterRestartGivesWakeClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := restarted()
		for n := 2; n <= 3; n++ {
			time.Sleep(time.Minute)
			got := tr.Feed(v1(0, true, 0x0a))
			notWakeClick := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
			if notWakeClick {
				t.Fatalf("restart %d with the same advert gave %+v, want the wake click", n, got)
			}
			pressNine(tr)
		}
	})
}

func TestPressTrackerRestartSoonInReportsGivesWakeClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPressTracker(0)
		tr.Feed(v1(3, false, 0x3a))
		tr.Feed(v1(3, false, 0x3a))
		tr.Feed(v1(0, true, 0x0a))
		tr.Feed(v1(1, false, 0x0a))
		time.Sleep(time.Minute)
		if got := tr.Feed(v1(0, true, 0x0a)); len(got) != 1 {
			t.Fatalf("second restart with the same advert gave %+v, want the wake click", got)
		}
	})
}

func TestPressTrackerQuickRestartWithOtherAdvert(t *testing.T) {
	got := restarted().Feed(v1(0, true, 0x09))
	if len(got) != 1 || got[0].ButtonID != 1 {
		t.Fatalf("restart by button 1 gave %+v, want its wake click", got)
	}
}

func TestPressTrackerRestartWithFlagStillSetIsMissed(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(0, true, 0x0a))
	tr.Feed(v1(1, true, 0x12))
	tr.Feed(v1(2, true, 0x1a))
	if got := tr.Feed(v1(0, true, 0x0a)); got != nil {
		t.Fatalf("second restart with no connect gave %+v, want no press (known limit, ADR 11 item 12)", got)
	}
}

// FuzzPressTrackerReboot checks that each press counts once over restarts a minute apart, connects,
// config saves and late flag adverts. It skips the limits of ADR 11 item 12: byte 0 for a press, a
// new report with the bytes of an older one, and a save at count 0 or 1.
func FuzzPressTrackerReboot(f *testing.F) {
	f.Add(uint64(1), []byte{0x00, 0x09, 0x40, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x02, 0x22})
	f.Add(uint64(7), []byte{0x01, 0x01, 0x80, 0x02, 0x41, 0x81})
	f.Add(uint64(7), []byte{0x03, 0x03, 0x40, 0x13, 0x02})
	f.Fuzz(func(t *testing.T, seed uint64, plan []byte) {
		synctest.Test(t, func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 0))
			tr := NewPressTracker(0)
			tr.Feed(v1(0, false, 0x00))
			tr.Feed(v1(0, false, 0x00))
			got, want := 0, 0
			var counts [8]int
			var booted []Advertisement
			plain, before := map[[2]int]bool{}, map[[2]int]bool{}
			loop, flag, b0 := 0, false, byte(0)
			feed := func(a Advertisement) {
				for _, p := range tr.Feed(a) {
					got += p.Count
				}
			}
			send := func() {
				a := v1(loop, flag, b0)
				same := func(o Advertisement) bool {
					return o.LoopCounter == a.LoopCounter && o.DynamicData[0] == b0
				}
				if flag {
					if slices.ContainsFunc(booted, same) {
						t.Skip("16 presses wrapped the loop counter and the count")
					}
					booted = append(booted, a)
				} else if key := [2]int{a.LoopCounter, int(b0)}; before[key] {
					t.Skip("same bytes as before the last restart")
				} else {
					plain[key] = true
				}
				feed(a)
				loop++
			}
			press := func(id int, down byte) {
				counts[id] = (counts[id] + 1) & 15
				want++
				b0 = byte(id) | byte(counts[id])<<3 | down
				if b0 == 0 {
					t.Skip("the 16th press of id 0 looks like a restart")
				}
				send()
			}
			connect := func() {
				flag = false
				send()
			}
			restart := func(id int) {
				connect()
				time.Sleep(time.Minute)
				maps.Copy(before, plain)
				counts, booted, loop, flag = [8]int{}, nil, 0, true
				press(id, 0)
			}
			save := func(id int) {
				press(id, 0x80)
				b0, flag = b0&0x7f, true
				send()
			}
			restart(2)
			for _, step := range plan {
				id := int(step & 7)
				switch {
				case step&0x80 != 0:
					restart(id)
				case step&0x40 != 0:
					connect()
				case step&0x10 != 0 && counts[id]%15 > 0:
					save(id)
				default:
					press(id, 0)
				}
				if step&0x20 != 0 {
					feed(booted[r.IntN(len(booted))])
				}
			}
			if got != want {
				t.Fatalf("got %d presses, want %d", got, want)
			}
		})
	})
}
