// Package ble is the Bluetooth LE transport (BlueZ on Linux, CoreBluetooth on
// macOS, WinRT on Windows). It uses tinygo.org/x/bluetooth. On Linux, the scan,
// the notifications and the drop watch use BlueZ over D-Bus directly.
package ble

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"tinygo.org/x/bluetooth"

	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/protocol"
)

var (
	adapter       = bluetooth.DefaultAdapter
	enableAdapter = adapter.Enable
	enableMu      sync.Mutex
	enabled       bool
	serviceID     = bluetooth.New16BitUUID(protocol.ManufacturerID)
)

// enable starts the adapter on the first call that succeeds. It keeps no
// failure, so a later call tries again.
func enable() error {
	enableMu.Lock()
	defer enableMu.Unlock()
	if enabled {
		return nil
	}
	err := enableAdapter()
	enabled = err == nil
	return err
}

// Found is one OpenDisplay device from a scan: it advertises, or it is
// connected (see Cached).
type Found struct {
	Address string
	Name    string
	RSSI    int16
	// MSD is the manufacturer data for company 0x2446, without the company ID.
	MSD []byte
	// Cached is true for a display that BlueZ had a link to when the scan
	// started. It sends no adverts then, so MSD can be old: a button tracker skips it.
	Cached bool
	addr   bluetooth.Address
}

// Scan reports OpenDisplay devices until ctx ends. fn runs for each report, so a
// device can appear more than once. On Linux, only new advert data gives a
// report. fn must not block: it runs on the goroutine that reads the scan. An
// error of BlueZ after a report does not count when ctx ended.
func Scan(ctx context.Context, fn func(Found)) error {
	if err := enable(); err != nil {
		return fmt.Errorf("enable bluetooth adapter: %w", err)
	}
	var found atomic.Bool
	report := func(f Found) {
		found.Store(true)
		fn(f)
	}
	err := scanRetry(ctx, func() error { return scanOnce(ctx, report) })
	ranToTheEnd := err == nil || ctx.Err() != nil && found.Load()
	if ranToTheEnd {
		return nil
	}
	return fmt.Errorf("scan: %w", err)
}

var scanPause = 250 * time.Millisecond

// scanRetry calls scan again after scanPause while it fails with a BlueZ
// discovery race and ctx lives. It gives the last result of scan; the end of
// ctx inside a BlueZ call is no error, but the race before it is.
func scanRetry(ctx context.Context, scan func() error) error {
	var race error
	for {
		err := scan()
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return race
		}
		noRetry := err == nil || ctx.Err() != nil ||
			!strings.Contains(err.Error(), "scan was stopped unexpectedly") && !strings.Contains(err.Error(), "already in progress")
		if noRetry {
			return err
		}
		race = err
		select {
		case <-ctx.Done():
			return race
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

// joined gives fn behind a lock, and end: it waits for a running call of fn,
// and later calls do nothing.
func joined(fn func(Found)) (call func(Found), end func()) {
	var mu sync.Mutex
	var ended bool
	call = func(f Found) {
		mu.Lock()
		defer mu.Unlock()
		if !ended {
			fn(f)
		}
	}
	end = func() {
		mu.Lock()
		defer mu.Unlock()
		ended = true
	}
	return call, end
}

// Rebooted reports the reboot flag of the advert in MSD: the display restarted or got a new
// config, and can show its boot screen. Set it in [opendisplay.UploadOptions].
func (f Found) Rebooted() bool {
	a, err := advert.Parse(f.MSD)
	return err == nil && a.RebootFlag
}

// Matches reports whether target is the address (any letter case) or the exact
// advertised name of f. A target in address form matches the address only.
func (f Found) Matches(target string) bool {
	return strings.EqualFold(f.Address, target) || f.Name == target && !isAddress(target)
}

// isAddress reports whether s is a MAC address with colons, or a UUID as macOS gives it.
func isAddress(s string) bool {
	var err error
	switch len(s) {
	case 17:
		_, err = bluetooth.ParseMAC(s)
	case 36:
		_, err = bluetooth.ParseUUID(s)
	default:
		return false
	}
	return err == nil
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
// Give ctx a deadline. [FindTarget] with target "" also waits for a display
// that answers late.
func FindOnly(ctx context.Context) (Found, error) {
	seen := map[string]Found{}
	err := Scan(ctx, func(f Found) { seen[f.Address] = f })
	if err != nil {
		return Found{}, err
	}
	return only(slices.Collect(maps.Values(seen)))
}

// findOnly gives the only display that scan reports. It scans 5 s; with no
// answer by then, it scans on to 5 s after the first answer, 20 s at most.
func findOnly(ctx context.Context, scan func(context.Context, func(Found)) error) (Found, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var mu sync.Mutex
	seen := map[string]Found{}
	late := false
	// Step 1: At 5 s, stop if a display answered.
	end := time.AfterFunc(5*time.Second, func() {
		mu.Lock()
		defer mu.Unlock()
		late = len(seen) == 0
		if !late {
			cancel()
		}
	})
	defer end.Stop()
	// Step 2: After a late first answer, wait 5 s more for a second display.
	err := scan(ctx, func(f Found) {
		mu.Lock()
		defer mu.Unlock()
		if late && len(seen) == 0 {
			end.Reset(5 * time.Second)
		}
		seen[f.Address] = f
	})
	if err != nil {
		return Found{}, err
	}
	return only(slices.Collect(maps.Values(seen)))
}

// only gives the one display in seen. It fails with [ErrNotFound] for none,
// and with a [SeveralError] that lists them, strongest first, for more.
func only(seen []Found) (Found, error) {
	switch len(seen) {
	case 0:
		return Found{}, ErrNotFound
	case 1:
		return seen[0], nil
	}
	sort.Slice(seen, func(i, j int) bool {
		return cmp.Or(cmp.Compare(seen[j].RSSI, seen[i].RSSI), cmp.Compare(seen[i].Address, seen[j].Address)) < 0
	})
	return Found{}, &SeveralError{seen}
}

// FindTarget finds a display by address or name ("" means the only display
// in range). It scans for up to 20 s. For "" it scans 5 s, or, when no display
// answered in that time, until 5 s after the first answer.
func FindTarget(ctx context.Context, target string) (Found, error) {
	limit := max(15*time.Second, min(20*time.Second, time.Duration(1e9*spare(ctx))))
	more := max(0, min(15*time.Second, time.Duration(1e9*spare(ctx))))
	sctx, cancel := context.WithTimeout(ctx, limit+more)
	defer cancel()
	var f Found
	var err error
	if target == "" {
		f, err = findOnly(sctx, Scan)
	} else {
		f, err = Find(sctx, target)
	}
	return f, cmp.Or(ctx.Err(), err)
}

// FindDefault finds the display for an empty target. With one key file in the default key
// folder, it gives the display of that key as soon as it answers, and any other one only
// after 20 s. With none or more, it is [FindTarget] with "".
func FindDefault(ctx context.Context) (Found, error) {
	f, err := findDefault(ctx, Scan)
	return f, cmp.Or(ctx.Err(), err)
}

// spare gives the seconds until the deadline of ctx. With no deadline it is +Inf.
func spare(ctx context.Context) float64 {
	if end, ok := ctx.Deadline(); ok {
		return time.Until(end).Seconds()
	}
	return math.Inf(1)
}

func findDefault(ctx context.Context, scan func(context.Context, func(Found)) error) (Found, error) {
	own := onlyKey()
	if own == "" {
		return findOnly(ctx, scan)
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var hit *Found
	seen := map[string]Found{}
	err := scan(ctx, func(f Found) {
		seen[f.Address] = f
		if hit == nil && opendisplay.KeyPath(f.Address) == own {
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
	return only(slices.Collect(maps.Values(seen)))
}

// onlyKey gives the path of the key file in the default key folder, or "" when the folder
// holds none or more than one.
func onlyKey() string {
	path := opendisplay.KeyPath("")
	if path == "" {
		return ""
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	only := ""
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".key") {
			continue
		}
		if only != "" {
			return ""
		}
		only = filepath.Join(filepath.Dir(path), e.Name())
	}
	return only
}

// Open finds a display with [FindTarget] and opens it with [OpenWith]. keyPath
// "" means the default key file, and then [opendisplay.CheckNamed] applies, and an empty
// target uses [FindDefault]. It reads no environment variable. To reconnect, close the
// device and call Open again.
func Open(ctx context.Context, target, keyPath string) (*opendisplay.Device, Found, error) {
	var f Found
	var err error
	if target == "" && keyPath == "" {
		f, err = FindDefault(ctx)
	} else {
		f, err = FindTarget(ctx, target)
	}
	if err != nil {
		return nil, f, err
	}
	o, err := OpenWith(ctx, f, OpenOptions{Target: target, KeyPath: keyPath})
	if o.Conn != nil {
		f = o.Conn.Found()
	}
	return o.Device, f, err
}

// OpenOptions are the settings of [OpenWith].
type OpenOptions struct {
	// Target is the address or name that found the display. It is the
	// argument of [opendisplay.CheckNamed], which runs when KeyPath is "".
	Target  string
	KeyPath string
	// Key, if set, opens the display in place of the key file, for a key that
	// the caller can read only one time. It never promotes a staged key.
	Key []byte
	// KeepUnclaimed keeps the link of a display that is not claimed and
	// returns no error: [opendisplay.Device.Unclaimed] is true then. Use
	// such a device only to claim it. KeyPath can then name a file that
	// does not exist yet.
	KeepUnclaimed bool
	// Connected, if set, runs with the link after the connect and before the
	// key is opened, so it also sees the link of a failed open.
	Connected func(*Conn)
}

// Opened is the result of [OpenWith]. On an error Device is nil and the link
// is closed. Promoted is true when the display used the staged key and the key
// file was changed to it, also when that change failed.
type Opened struct {
	Device   *opendisplay.Device
	Conn     *Conn
	Promoted bool
}

var (
	dial        = connect
	openKeyFile = opendisplay.OpenKeyFile
	openPlain   = opendisplay.Open
)

// OpenWith connects to a display that a scan found and opens it with its key
// file ([opendisplay.OpenKeyFile]). It closes the link on any error, except
// [opendisplay.ErrUnclaimed] with KeepUnclaimed, and when ctx ends before it returns.
func OpenWith(ctx context.Context, f Found, opt OpenOptions) (Opened, error) {
	// Step 1: Refuse a name match with no key file while other key files exist.
	if opt.KeyPath == "" && opt.Key == nil {
		if err := opendisplay.CheckNamed(opt.Target, f.Address); err != nil {
			return Opened{}, err
		}
	}
	conn, err := dial(ctx, f)
	if err != nil {
		return Opened{}, err
	}
	if opt.Connected != nil {
		opt.Connected(conn)
	}
	// Step 2: Open the key. The end of ctx closes the link until then.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	open := openKeyFile
	if opt.Key != nil {
		open = func(t opendisplay.Transport, _, _ string) (*opendisplay.Device, bool, error) {
			d, err := openPlain(t, opt.Key)
			return d, false, err
		}
	}
	d, promoted, err := open(conn, opt.KeyPath, f.Address)
	if opt.KeepUnclaimed && errors.Is(err, os.ErrNotExist) {
		d, err = openPlain(conn, nil)
	}
	if errors.Is(err, opendisplay.ErrUnclaimed) && opt.KeepUnclaimed {
		err = nil
	}
	if !stop() {
		err = errors.Join(ctx.Err(), err)
	}
	if err != nil {
		_ = conn.Close()
		d = nil
	}
	return Opened{Device: d, Conn: conn, Promoted: promoted}, err
}

// OpenFound connects to a display that a scan found and opens it with its key file
// ([opendisplay.OpenKeyFile]). On any error, [opendisplay.ErrUnclaimed] included, it closes the link.
func OpenFound(f Found, keyPath string) (*opendisplay.Device, error) {
	o, err := OpenWith(context.Background(), f, OpenOptions{Target: f.Address, KeyPath: keyPath})
	return o.Device, err
}

// Conn is a connected OpenDisplay GATT link. It implements opendisplay.Transport.
type Conn struct {
	dev    bluetooth.Device
	char   bluetooth.DeviceCharacteristic
	frame  int
	reply  int
	found  Found
	notes  chan []byte
	gone   chan struct{}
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

// Found gives the scan report before the connect. It is newer than the argument
// of [OpenWith] when the connect had to scan again.
func (c *Conn) Found() Found { return c.found }

var (
	connectAttempts = 4
	connectBackoff  = 250 * time.Millisecond
	transientErrors = []string{"le-connection-abort-by-local", "br-connection-canceled", objectGone}
)

const objectGone = "doesn't exist"

// connectRetry calls connect up to connectAttempts times while it fails with
// a transient BlueZ error. It gives the last result.
func connectRetry[T any](connect func() (T, error)) (T, error) {
	for i := 1; ; i++ {
		v, err := connect()
		noRetry := err == nil || i == connectAttempts || !slices.ContainsFunc(transientErrors, func(s string) bool {
			return strings.Contains(err.Error(), s)
		})
		if noRetry {
			return v, err
		}
		time.Sleep(connectBackoff)
	}
}

var connectTimeout = 20 * time.Second

// connectWithin gives the result of connect, or an error after connectTimeout
// or at the end of ctx. It then calls cancel, and closeLate gets a link that
// comes later.
func connectWithin[T any](ctx context.Context, connect func() (T, error), cancel func(), closeLate func(T)) (T, error) {
	type result struct {
		v   T
		err error
	}
	done := make(chan result, 1)
	go func() {
		v, err := connect()
		done <- result{v, err}
	}()
	var err error
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(connectTimeout):
		err = fmt.Errorf("no answer from BlueZ in %s", connectTimeout)
	}
	cancel()
	go func() {
		if r := <-done; r.err == nil {
			closeLate(r.v)
		}
	}()
	var zero T
	return zero, err
}

var disconnectGrace = 5 * time.Second

// disconnectWithin calls disconnect, a BlueZ Disconnect, and gives its answer,
// or an error after disconnectGrace. A held call then goes on in the background.
func disconnectWithin(disconnect func() error) error {
	grace := disconnectGrace
	done := make(chan error, 1)
	go func() { done <- disconnect() }()
	select {
	case err := <-done:
		return err
	case <-time.After(grace):
		return fmt.Errorf("no answer to Disconnect from BlueZ in %s", grace)
	}
}

// Connect connects to a device found by Scan or Find.
func Connect(f Found) (*Conn, error) { return connect(context.Background(), f) }

// connect is [Connect], which the end of ctx stops. When BlueZ removed the
// device object, it scans for f before the next attempt, and Conn.found is
// then the new report, except when the report before had the reboot flag.
func connect(ctx context.Context, f Found) (*Conn, error) {
	listenDrops()
	return connectRetry(func() (*Conn, error) {
		c, err := connectOnce(ctx, f)
		if err != nil && strings.Contains(err.Error(), objectGone) {
			again, serr := FindTarget(ctx, f.Address)
			if serr != nil {
				return nil, serr
			}
			if !f.Rebooted() {
				f = again
			}
		}
		return c, err
	})
}

// connectOnce makes one attempt of [Connect]: the link and its setup.
func connectOnce(ctx context.Context, f Found) (*Conn, error) {
	shared := connected(ctx, f.addr)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("connect %s: %w", f.Address, err)
	}
	dev, err := connectWithin(ctx, func() (bluetooth.Device, error) { return link(f.addr, shared) },
		func() { cancelConnect(f.addr) }, func(d bluetooth.Device) { _ = hangUp(d) })
	if err != nil {
		return nil, fmt.Errorf("connect %s: %w", f.Address, err)
	}
	c := &Conn{dev: dev, notes: make(chan []byte, 1024), gone: make(chan struct{}), found: f, addr: f.addr.String(), shared: shared}
	c.release = sync.OnceValue(c.disconnect)
	// Step 1: Track the link before the setup, so that a drop in it closes c.
	track(c)
	if err := c.setup(ctx); err != nil {
		untrack(c)
		_ = disconnectWithin(func() error { return hangUp(dev) })
		return nil, err
	}
	c.stop = watch(c)
	return c, nil
}

// link connects BlueZ and tinygo to addr. BlueZ can keep the link when the D-Bus connection
// closes in the connect, so link then ends it (ADR 8 item 38).
func link(addr bluetooth.Address, shared bool) (dev bluetooth.Device, err error) {
	a, err := newAdapter()
	if err != nil {
		return dev, err
	}
	defer func() {
		if err != nil && !refused(err) {
			cancelConnect(addr)
		}
	}()
	if !shared {
		if err := linkUp(addr); err != nil {
			return dev, err
		}
	}
	return linked(connectTinygo(a, addr))
}

// hangUp ends the link of dev, on a new D-Bus connection when BlueZ gave no answer.
func hangUp(dev bluetooth.Device) error {
	err := dev.Disconnect()
	if err != nil && !refused(err) {
		cancelConnect(dev.Address)
	}
	return err
}

// connectTinygo connects a to addr. tinygo panics when the D-Bus connection closes in the
// connect. That gives an error here (ADR 8 item 38).
func connectTinygo(a *bluetooth.Adapter, addr bluetooth.Address) (dev bluetooth.Device, err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if e, ok := r.(runtime.Error); !ok || e.Error() != "close of closed channel" {
			panic(r)
		}
		err = errors.New("the D-Bus connection closed in the connect")
	}()
	return a.Connect(addr, bluetooth.ConnectionParams{ConnectionTimeout: bluetooth.NewDuration(15 * time.Second)})
}

// linked gives dev, or an error when a connect gave neither a device nor an
// error, as tinygo does on macOS after a failed connect.
func linked(dev bluetooth.Device, err error) (bluetooth.Device, error) {
	if err == nil && dev.Address == (bluetooth.Address{}) {
		err = errors.New("the Bluetooth system gave no link")
	}
	return dev, err
}

var (
	connsMu sync.Mutex
	conns   = map[string]*Conn{}
)

var listenDrops = sync.OnceFunc(func() { adapter.SetConnectionStateHandler(onDrop) })

// onDrop closes the link of d when s says that it dropped.
func onDrop(d bluetooth.Device, s bluetooth.ConnectionState) {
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
}

// track records c as the link of its address, so that a drop closes it.
func track(c *Conn) {
	connsMu.Lock()
	conns[c.addr] = c
	connsMu.Unlock()
}

// untrack removes c from the links that a drop closes.
func untrack(c *Conn) {
	connsMu.Lock()
	defer connsMu.Unlock()
	if conns[c.addr] == c {
		delete(conns, c.addr)
	}
}

var errNoService = errors.New("the display does not offer it")

// setup finds the OpenDisplay characteristic and subscribes to its
// notifications. It fails when the service or the characteristic is missing,
// or when ctx ends first.
func (c *Conn) setup(ctx context.Context) error {
	// Step 1: Find the characteristic. tinygo takes no context there.
	dev := c.dev
	char, err := connectWithin(ctx, func() (bluetooth.DeviceCharacteristic, error) { return discover(dev) },
		func() {}, func(bluetooth.DeviceCharacteristic) {})
	if err != nil {
		return err
	}
	c.char = char
	mtu, err := connectWithin(ctx, c.char.GetMTU, func() {}, func(uint16) {})
	c.frame, c.reply = linkFrame(mtu, err, runtime.GOOS), notifyPayload(mtu, err, runtime.GOOS)
	// Step 2: Subscribe. A value that does not fit c.notes is lost.
	c.quiet, err = notify(ctx, c, func(b []byte) {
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
	if err != nil {
		return fmt.Errorf("subscribe to the display: %w", err)
	}
	return nil
}

// discover gives the OpenDisplay characteristic of dev.
func discover(dev bluetooth.Device) (bluetooth.DeviceCharacteristic, error) {
	var none bluetooth.DeviceCharacteristic
	svcs, err := dev.DiscoverServices([]bluetooth.UUID{serviceID})
	if err != nil || len(svcs) == 0 {
		return none, fmt.Errorf("find the display service: %w", cmp.Or(err, errNoService))
	}
	chars, err := svcs[0].DiscoverCharacteristics(nil)
	if err != nil || len(chars) == 0 {
		return none, fmt.Errorf("find the display characteristic: %w", cmp.Or(err, errNoService))
	}
	return chars[0], nil
}

var (
	errLinkClosed = errors.New("ble: link closed")
	errWriteHeld  = errors.New("no answer from the Bluetooth system")
	writeTimeout  = 35 * time.Second
	dropGrace     = 100 * time.Millisecond
)

// Write sends one frame. A write that gets no answer in 35 s fails and closes
// c, because the frame can still go out later.
func (c *Conn) Write(frame []byte, withResponse bool) error {
	if c.Closed() {
		return errLinkClosed
	}
	send := c.char.WriteWithoutResponse
	if withResponse {
		send = c.char.Write
	}
	if err := c.writeWithin(func() error { _, err := send(frame); return err }); err != nil {
		return fmt.Errorf("write to the display: %w", err)
	}
	return nil
}

// writeWithin gives the answer of write. It fails dropGrace after c closes,
// and it closes c and fails after writeTimeout. A held write then goes on in
// the background.
func (c *Conn) writeWithin(write func() error) error {
	done := make(chan error, 1)
	go func() { done <- write() }()
	limit := time.NewTimer(writeTimeout)
	defer limit.Stop()
	select {
	case err := <-done:
		return err
	case <-limit.C:
		c.shut()
		return errWriteHeld
	case <-c.gone:
	}
	select {
	case err := <-done:
		return err
	case <-time.After(dropGrace):
		return errLinkClosed
	}
}

// Notifications delivers inbound frames; it is closed on disconnect.
func (c *Conn) Notifications() <-chan []byte { return c.notes }

// MaxFrame is the largest frame for the ATT MTU of the link at connect: [Conn.NotifyPayload],
// at most 244. It is 244 when the stack does not say the MTU.
func (c *Conn) MaxFrame() int { return cmp.Or(c.frame, protocol.DefaultMaxFrame) }

// linkFrame gives the value of MaxFrame for the GetMTU result mtu and err.
func linkFrame(mtu uint16, err error, goos string) int {
	if err != nil || mtu < 20 {
		return protocol.DefaultMaxFrame
	}
	return min(notifyPayload(mtu, err, goos), protocol.DefaultMaxFrame)
}

// NotifyPayload is the largest notification that the link carries, from the
// ATT MTU at connect. It is 20, the size at the minimum MTU 23, when the stack
// does not say.
func (c *Conn) NotifyPayload() int { return max(c.reply, 20) }

// notifyPayload gives the notification size for the ATT MTU mtu: mtu minus 3,
// or mtu itself on darwin, and at least 20. It gives 20 when err is set.
func notifyPayload(mtu uint16, err error, goos string) int {
	if err != nil {
		return 20
	}
	if goos == "darwin" {
		return max(int(mtu), 20)
	}
	return max(int(mtu)-3, 20)
}

// Close stops the notifications, also after a drop, and disconnects, which
// takes about 2 s. A second Close, also from another goroutine, waits for the
// first one.
func (c *Conn) Close() error { return c.release() }

// disconnect stops the watch and the notifications, then disconnects. It
// gives the disconnect error, but no error after a drop.
func (c *Conn) disconnect() error {
	c.stop()
	c.mu.Lock()
	dropped := c.closed
	c.mu.Unlock()
	untrack(c)
	err := disconnectWithin(func() error {
		if c.quiet != nil {
			c.quiet()
		}
		return hangUp(c.dev)
	})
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

// shut closes the notification channel one time.
func (c *Conn) shut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.notes)
		close(c.gone)
	}
}
