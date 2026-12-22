package advert

import "testing"

func TestPressTrackerOldRebootAdvertCountsAgain(t *testing.T) {
	tr := NewPressTracker(0)
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(3, false, 0x3a))
	tr.Feed(v1(0, true, 0x0a))
	for i, b := range []byte{0x12, 0x92, 0x12, 0x92, 0x12, 0x92, 0x12, 0x92, 0x12} {
		tr.Feed(v1(1+i, false, b))
	}
	got := tr.Feed(v1(0, true, 0x0a))
	notWakeClick := len(got) != 1 || got[0].ButtonID != 2 || got[0].Count != 1
	if notWakeClick {
		t.Fatalf("old reboot advert gave %+v, want the wake click again (known limit, issue #2)", got)
	}
}
