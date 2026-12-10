package advert

import (
	"testing"
	"time"
)

func TestBatteryFilter(t *testing.T) {
	up := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var f BatteryFilter
	for i, c := range []struct{ mv, want int }{{3500, 0}, {3700, 0}, {3720, 0}, {3710, 0}, {3730, 0}, {3740, 3720}, {3800, 3730}} {
		seen := up.Add(time.Duration(i+1) * time.Minute)
		f.Add(Advertisement{BatteryMV: c.mv, LoopCounter: i}, seen, up)
		f.Add(Advertisement{BatteryMV: c.mv + 90, LoopCounter: i}, seen.Add(time.Second), up)
		if mv, ok := f.Median(); mv != c.want || ok != (c.want > 0) {
			t.Errorf("publish %d: median %d %v, want %d", i, mv, ok, c.want)
		}
	}
}

func TestBatteryFilterNoUpload(t *testing.T) {
	var f BatteryFilter
	for i := range 5 {
		f.Add(Advertisement{BatteryMV: 3600 + i, LoopCounter: i}, time.Now(), time.Time{})
	}
	if mv, ok := f.Median(); !ok || mv != 3602 {
		t.Fatalf("median %d %v, want 3602 true", mv, ok)
	}
}
