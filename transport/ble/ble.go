// Package ble is the Bluetooth LE transport (BlueZ on Linux, CoreBluetooth on
// macOS, WinRT on Windows) through tinygo.org/x/bluetooth.
package ble

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"tinygo.org/x/bluetooth"

	"github.com/cr2007/go-opendisplay/protocol"
)

var (
	adapter    = bluetooth.DefaultAdapter
	enableOnce sync.Once
	enableErr  error
	serviceID  = bluetooth.New16BitUUID(protocol.ManufacturerID)
)

func enable() error {
	enableOnce.Do(func() { enableErr = adapter.Enable() })
	return enableErr
}

// Found is one advertising OpenDisplay device.
type Found struct {
	Address string
	Name    string
	RSSI    int16
	// MSD is the manufacturer data for company 0x2446, without the company ID.
	MSD  []byte
	addr bluetooth.Address
}

func isOpenDisplay(r bluetooth.ScanResult) ([]byte, bool) {
	for _, m := range r.ManufacturerData() {
		if m.CompanyID == protocol.ManufacturerID {
			return m.Data, true
		}
	}
	return nil, r.HasServiceUUID(serviceID)
}

// Scan reports OpenDisplay advertisements until ctx ends. fn runs for every
// advertisement, so a device can appear more than once.
func Scan(ctx context.Context, fn func(Found)) error {
	if err := enable(); err != nil {
		return fmt.Errorf("enable bluetooth adapter: %w", err)
	}
	return scanRetry(ctx, func() error { return scanOnce(ctx, fn) })
}

var scanPause = 250 * time.Millisecond

func scanRetry(ctx context.Context, scan func() error) error {
	for {
		err := scan()
		if err == nil || ctx.Err() != nil ||
			!strings.Contains(err.Error(), "scan was stopped unexpectedly") && !strings.Contains(err.Error(), "already in progress") {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(scanPause):
		}
	}
}

// stopOnDone calls stop when ctx ends. The function it returns ends the watch.
func stopOnDone(ctx context.Context, stop func()) (release func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-done:
		}
	}()
	return func() { close(done) }
}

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
	err := adapter.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		if ctx.Err() != nil {
			stop()
			return
		}
		if msd, ok := isOpenDisplay(r); ok {
			fn(Found{r.Address.String(), r.LocalName(), r.RSSI, append([]byte(nil), msd...), r.Address})
		}
	})
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		endDiscovery()
	}
	return err
}

// Matches reports whether target is the address (any letter case) or the
// exact advertised name of f.
func (f Found) Matches(target string) bool {
	return strings.EqualFold(f.Address, target) || f.Name == target
}

// Find scans for a device by address (AA:BB:...) or advertised name.
func Find(ctx context.Context, target string) (Found, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var hit *Found
	err := Scan(ctx, func(f Found) {
		if hit == nil && f.Matches(target) {
			hit = &f
			cancel()
		}
	})
	if hit != nil {
		return *hit, nil
	}
	if err != nil {
		return Found{}, err
	}
	return Found{}, fmt.Errorf("%w: %s did not answer the scan", ErrNotFound, target)
}

// ErrNotFound is returned when no display answers a scan.
var ErrNotFound = errors.New("ble: display not found")

// SeveralError is returned by FindOnly when more than one display answers.
// Found lists them, the strongest signal first.
type SeveralError struct{ Found []Found }

func (e *SeveralError) Error() string {
	return fmt.Sprintf("ble: %d displays are in range", len(e.Found))
}

// FindOnly scans until ctx ends and returns the only display that answered.
// Give ctx a deadline; the CLI uses 5 s.
func FindOnly(ctx context.Context) (Found, error) {
	seen := map[string]Found{}
	err := Scan(ctx, func(f Found) { seen[f.Address] = f })
	if err != nil {
		return Found{}, err
	}
	return only(slices.Collect(maps.Values(seen)))
}

func only(seen []Found) (Found, error) {
	switch len(seen) {
	case 0:
		return Found{}, ErrNotFound
	case 1:
		return seen[0], nil
	}
	slices.SortFunc(seen, func(a, b Found) int {
		return cmp.Or(cmp.Compare(b.RSSI, a.RSSI), cmp.Compare(a.Address, b.Address))
	})
	return Found{}, &SeveralError{seen}
}

// Open finds a display by address or name ("" means the only display in
// range), connects, and opens it with opendisplay.OpenKeyFile and keyPath
// ("" means the default key file; then [opendisplay.CheckNamed] applies). It
// scans for up to 20 s (5 s for ""). To reconnect after
// [opendisplay.ErrDisconnected] or [opendisplay.ErrSessionLost], close the old
// device and call Open again.
func Open(ctx context.Context, target, keyPath string) (*opendisplay.Device, Found, error) {
	// Step 1: Find the display.
	wait := 20 * time.Second
	if target == "" {
		wait = 5 * time.Second
	}
	sctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var f Found
	var err error
	if target == "" {
		f, err = FindOnly(sctx)
	} else {
		f, err = Find(sctx, target)
	}
	if err = cmp.Or(ctx.Err(), err); err != nil {
		return nil, f, err
	}
	// Step 2: Refuse a display that a name found but that has no key.
	if keyPath == "" {
		if err := opendisplay.CheckNamed(target, f.Address); err != nil {
			return nil, f, err
		}
	}
	// Step 3: Connect and open it with its key.
	d, err := OpenFound(f, keyPath)
	return d, f, err
}

var (
	dial = func(f Found) (opendisplay.Transport, error) {
		c, err := Connect(f)
		if err != nil {
			return nil, err
		}
		return c, nil
	}
	openKeyFile = opendisplay.OpenKeyFile
)

// OpenFound connects to a display that a scan found and opens it with its key file
// ([opendisplay.OpenKeyFile]). On any error, [opendisplay.ErrUnclaimed] included, it closes the link.
func OpenFound(f Found, keyPath string) (*opendisplay.Device, error) {
	conn, err := dial(f)
	if err != nil {
		return nil, err
	}
	d, _, err := openKeyFile(conn, keyPath, f.Address)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return d, nil
}

// Conn is a connected OpenDisplay GATT link. It implements opendisplay.Transport.
type Conn struct {
	dev    bluetooth.Device
	char   bluetooth.DeviceCharacteristic
	notes  chan []byte
	addr   string
	shared bool
	stop   func()
	quiet  func()

	mu      sync.Mutex
	closed  bool
	release func() error
}

// Shared reports that BlueZ had the link before Connect. Another program can
// then use the same link, and each one reads the replies of the other.
func (c *Conn) Shared() bool { return c.shared }

// Dial finds and connects to a device, then subscribes to notifications.
func Dial(ctx context.Context, target string) (*Conn, error) {
	f, err := Find(ctx, target)
	if err != nil {
		return nil, err
	}
	return Connect(f)
}

var (
	connectAttempts = 4
	connectBackoff  = 250 * time.Millisecond
	transientErrors = []string{"le-connection-abort-by-local", "br-connection-canceled"}
)

func connectRetry[T any](connect func() (T, error)) (T, error) {
	for i := 1; ; i++ {
		v, err := connect()
		if err == nil || i == connectAttempts || !slices.ContainsFunc(transientErrors, func(s string) bool {
			return strings.Contains(err.Error(), s)
		}) {
			return v, err
		}
		time.Sleep(connectBackoff)
	}
}

var connectTimeout = 20 * time.Second

func connectWithin[T any](connect func() (T, error), cancel func(), closeLate func(T)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := connect()
		done <- result{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-time.After(connectTimeout):
		cancel()
		go func() {
			if r := <-done; r.err == nil {
				closeLate(r.v)
			}
		}()
		var zero T
		return zero, fmt.Errorf("no answer from BlueZ in %s", connectTimeout)
	}
}

// Connect connects to a device found by Scan or Find.
func Connect(f Found) (*Conn, error) {
	listenDrops()
	shared := connected(f.addr)
	dev, err := connectRetry(func() (bluetooth.Device, error) {
		return connectWithin(func() (bluetooth.Device, error) {
			return adapter.Connect(f.addr, bluetooth.ConnectionParams{ConnectionTimeout: bluetooth.NewDuration(15 * time.Second)})
		}, func() { cancelConnect(f.addr) }, func(d bluetooth.Device) { _ = d.Disconnect() })
	})
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", f.Address, err)
	}
	c := &Conn{dev: dev, notes: make(chan []byte, 1024), addr: f.addr.String(), shared: shared}
	c.release = sync.OnceValue(c.disconnect)
	if err := c.setup(); err != nil {
		_ = dev.Disconnect()
		return nil, err
	}
	track(c)
	c.stop = watch(c)
	return c, nil
}

var (
	connsMu sync.Mutex
	conns   = map[string]*Conn{}
)

var listenDrops = sync.OnceFunc(func() {
	adapter.SetConnectionStateHandler(func(d bluetooth.Device, s bluetooth.ConnectionState) {
		if s.Connected {
			return
		}
		connsMu.Lock()
		c, ok := conns[d.Address.String()]
		delete(conns, d.Address.String())
		connsMu.Unlock()
		if ok {
			c.shut()
		}
	})
})

func track(c *Conn) {
	connsMu.Lock()
	conns[c.addr] = c
	connsMu.Unlock()
}

func (c *Conn) setup() error {
	svcs, err := c.dev.DiscoverServices([]bluetooth.UUID{serviceID})
	if err != nil || len(svcs) == 0 {
		return fmt.Errorf("service %s not found: %v", protocol.ServiceUUID, err)
	}
	chars, err := svcs[0].DiscoverCharacteristics(nil)
	if err != nil || len(chars) == 0 {
		return fmt.Errorf("no characteristic in service %s: %v", protocol.ServiceUUID, err)
	}
	c.char = chars[0]
	c.quiet, err = notify(c, func(b []byte) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closed {
			return
		}
		select {
		case c.notes <- append([]byte(nil), b...):
		default:
		}
	})
	return err
}

// Write sends one frame.
func (c *Conn) Write(frame []byte, withResponse bool) error {
	if c.Closed() {
		return errors.New("ble: link closed")
	}
	var err error
	if withResponse {
		_, err = c.char.Write(frame)
	} else {
		_, err = c.char.WriteWithoutResponse(frame)
	}
	return err
}

// Notifications delivers inbound frames; it is closed on disconnect.
func (c *Conn) Notifications() <-chan []byte { return c.notes }

// MaxFrame is the client frame ceiling (the HA native GATT write limit).
func (c *Conn) MaxFrame() int { return protocol.DefaultMaxFrame }

// Close stops notifications and disconnects. After a drop it still stops
// the notifications, so BlueZ does not keep the old subscription.
// Disconnect takes about 2 s. A second Close waits for the first one, so a
// reconnect does not find the old link still up and use it (a Ctrl-C in
// the shell or in serve closes from another goroutine).
func (c *Conn) Close() error { return c.release() }

func (c *Conn) disconnect() error {
	c.stop()
	c.mu.Lock()
	dropped := c.closed
	c.mu.Unlock()
	if c.quiet != nil {
		c.quiet()
	}
	connsMu.Lock()
	if conns[c.addr] == c {
		delete(conns, c.addr)
	}
	connsMu.Unlock()
	err := c.dev.Disconnect()
	c.shut()
	if dropped {
		return nil
	}
	return err
}

// Closed reports whether the link is closed: by Close, or by a drop.
func (c *Conn) Closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *Conn) shut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.notes)
	}
}
