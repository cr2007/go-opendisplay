// Package ble is the Bluetooth LE transport (BlueZ on Linux, CoreBluetooth on
// macOS, WinRT on Windows) through tinygo.org/x/bluetooth.
package ble

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"tinygo.org/x/bluetooth"

	"github.com/cr2007/go-opendisplay/protocol"
)

var (
	adapter    = bluetooth.DefaultAdapter
	enableOnce sync.Once
	enableErr  error
	serviceID  = bluetooth.New16BitUUID(protocol.ManufacturerID) // 0x2446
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

// scanPause is the wait before a scan starts again.
var scanPause = 250 * time.Millisecond

// scanRetry runs scan again while ctx runs and BlueZ stopped the discovery
// under it, or refused to start it while the last one still ends
// (btd_error_busy in start_discovery). Calls in a row hit both.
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

// scanOnce runs one scan until ctx ends or tinygo returns.
func scanOnce(ctx context.Context, fn func(Found)) error {
	// tinygo's StopScan closes a channel with no lock, so the two callers
	// below take turns: a second close panics. A stop before the scan starts
	// fails, so only a stop that succeeds counts.
	var (
		mu      sync.Mutex
		stopped bool
	)
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = stopped || adapter.StopScan() == nil
	}
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := adapter.Scan(func(_ *bluetooth.Adapter, r bluetooth.ScanResult) {
		if ctx.Err() != nil {
			stop() // the ctx may end before Scan starts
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
		endDiscovery() // so the next Scan can start
	}
	return err
}

// Find scans for a device by address (AA:BB:...) or advertised name.
func Find(ctx context.Context, target string) (Found, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var hit *Found
	err := Scan(ctx, func(f Found) {
		if hit == nil && (strings.EqualFold(f.Address, target) || f.Name == target) {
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
	return Found{}, fmt.Errorf("device %s not found during scan", target)
}

// Conn is a connected OpenDisplay GATT link. It implements opendisplay.Transport.
type Conn struct {
	dev   bluetooth.Device
	char  bluetooth.DeviceCharacteristic
	notes chan []byte
	addr  string
	// shared: BlueZ had the link before Connect, so another program may use it.
	shared bool
	stop   func() // ends the drop watch
	quiet  func() // ends the notifications

	mu      sync.Mutex
	closed  bool
	release func() error // the body of Close; it runs once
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

// A connect that BlueZ aborts during the link setup is tried again, as
// bleak-retry-connector does for py-opendisplay: 4 attempts, 0.25 s apart.
var (
	connectAttempts = 4
	connectBackoff  = 250 * time.Millisecond
	transientErrors = []string{"le-connection-abort-by-local", "br-connection-canceled"}
)

// connectRetry calls connect until it succeeds, fails with an error that is
// not transient, or uses all attempts.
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

// tinygo calls BlueZ Device1.Connect and waits with no deadline. After an
// adapter power cycle, BlueZ answered only after about 2 minutes.
var connectTimeout = 20 * time.Second

// connectWithin runs connect with a deadline. At the deadline it calls cancel;
// a connect that still succeeds later goes to closeLate.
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

// The adapter holds one connection handler, so one handler serves every Conn.
var (
	connsMu sync.Mutex
	conns   = map[string]*Conn{}
)

// listenDrops installs the handler that closes a Conn when its link drops. It
// must run before the first adapter.Connect: on Windows, tinygo copies the
// handler into each device when it connects (gap_windows.go:600), so a later
// handler never hears about that link.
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
		case c.notes <- append([]byte(nil), b...): // the stack reuses b
		default: // the reader is stuck; never block the BLE stack while holding c.mu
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
		return nil // the link is already gone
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
