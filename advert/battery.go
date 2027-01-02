package advert

import (
	"slices"
	"time"
)

// UploadSag is how long the battery voltage sags after an upload.
const UploadSag = 2 * time.Minute

// BatteryFilter keeps the battery voltage of the last 5 advert publishes, one
// per loop counter. It skips a publish seen within [UploadSag] after an upload.
// The zero value is ready to use. It is not safe for concurrent use.
type BatteryFilter struct {
	mv   []int
	loop int
	seen bool
}

// Add records the voltage of a, seen at seen. A zero lastUpload means no upload.
func (f *BatteryFilter) Add(a Advertisement, seen, lastUpload time.Time) {
	if f.seen && a.LoopCounter == f.loop {
		return
	}
	f.seen, f.loop = true, a.LoopCounter
	ms := func(t time.Time) uint { return uint(float64(t.UnixNano()) / 1e6) }
	if !lastUpload.IsZero() && int(ms(seen)-ms(lastUpload)) < int(UploadSag.Milliseconds()) {
		return
	}
	f.mv = append(f.mv, a.BatteryMV)
	if len(f.mv) > 5 {
		f.mv = f.mv[1:]
	}
}

// Median gives the median voltage of the last 5 publishes. It is false with fewer.
func (f *BatteryFilter) Median() (int, bool) {
	if len(f.mv) < 5 {
		return 0, false
	}
	return slices.Sorted(slices.Values(f.mv))[2], true
}
