package advert

import (
	"testing"
	"testing/synctest"
	"time"
)

// TestPressTrackerCopyLateByBlueZCacheGivesNoPress drops a reboot advert that
// comes 40 s late: BlueZ keeps a device for 30 s (TemporaryTimeout).
func TestPressTrackerCopyLateByBlueZCacheGivesNoPress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := restarted()
		time.Sleep(40 * time.Second)
		if got := tr.Feed(v1(0, true, 0x0a)); got != nil {
			t.Fatalf("a reboot advert 40 s late gave %+v, want no press", got)
		}
	})
}

// TestPressTrackerRestartAfterShortestSleepGivesWakeClick counts a restart
// 60 s later, the shortest deep sleep cycle that the firmware accepts.
func TestPressTrackerRestartAfterShortestSleepGivesWakeClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := restarted()
		time.Sleep(60 * time.Second)
		got := tr.Feed(v1(0, true, 0x0a))
		notWakeClick := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
		if notWakeClick {
			t.Fatalf("a restart 60 s later gave %+v, want the wake click", got)
		}
	})
}

// TestPressTrackerForgetsOldRebootReports keeps only the reboot reports of the
// late copy window, so a long scan with the flag set does not grow the tracker.
func TestPressTrackerForgetsOldRebootReports(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr := NewPressTracker(0)
		tr.Feed(v1(0, true, 0))
		for i := range 100 {
			tr.Feed(v1(i%16, true, byte(i)))
			time.Sleep(10 * time.Second)
		}
		if n := len(tr.booted); n > 5 {
			t.Fatalf("the tracker keeps %d reboot reports, want at most 5 (45 s at one each 10 s)", n)
		}
	})
}

// TestPressTrackerLateCopyWindowEndsAt45s counts a restart exactly 45 s
// later, and keeps no reboot report of that age.
func TestPressTrackerLateCopyWindowEndsAt45s(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tr, other := restarted(), restarted()
		time.Sleep(lateCopyAge)
		got := tr.Feed(v1(0, true, 0x0a))
		other.Feed(v1(1, true, 0x0b))
		notWakeClick := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
		if notWakeClick || len(other.booted) != 1 {
			t.Fatalf("a restart %v later gave %+v; a new reboot report keeps %d, want the wake click and 1", lateCopyAge, got, len(other.booted))
		}
	})
}
