//go:build !linux

package ble

import (
	"context"
	"sync"

	"tinygo.org/x/bluetooth"

	"github.com/cr2007/go-opendisplay/internal/termtext"
	"github.com/cr2007/go-opendisplay/protocol"
)

// isOpenDisplay reports whether r is from a display and gives its manufacturer data.
// The data is nil when only the service UUID matches.
func isOpenDisplay(r bluetooth.ScanResult) ([]byte, bool) {
	for _, m := range r.ManufacturerData() {
		if m.CompanyID == protocol.ManufacturerID {
			return m.Data, true
		}
	}
	return nil, r.HasServiceUUID(serviceID)
}

// scanOnce scans until ctx ends and calls fn for each OpenDisplay advert. The
// name in the report is safe to print. No call of fn runs after it returns.
func scanOnce(ctx context.Context, fn func(Found)) error {
	var (
		mu      sync.Mutex
		stopped bool
	)
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = stopped || adapter.StopScan() == nil
	}
	defer stopOnDone(ctx, stop)()
	report, end := joined(fn)
	defer end()
	err := adapter.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		if ctx.Err() != nil {
			stop()
			return
		}
		if msd, ok := isOpenDisplay(r); ok {
			report(Found{Address: r.Address.String(), Name: termtext.Clean(r.LocalName()), RSSI: r.RSSI, MSD: append([]byte(nil), msd...), addr: r.Address})
		}
	})
	if ctx.Err() != nil {
		return nil
	}
	return err
}
