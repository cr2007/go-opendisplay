//go:build linux

package ble

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
	"github.com/cr2007/go-opendisplay/opendisplaytest"
	"github.com/cr2007/go-opendisplay/protocol"
)

const (
	actOK = iota
	actDelay
	actBusy
	actAbort
	actRefuse
	actHang
	actCancel
	actCount
)

const (
	holdFor = 100 * time.Millisecond
	slack   = 200 * time.Millisecond
	settle  = time.Second
	hang    = 20 * time.Second
)

var (
	faultMethods = []string{"SetDiscoveryFilter", "StartDiscovery", "StopDiscovery", "Connect", "Disconnect", "StartNotify", "StopNotify", "WriteValue"}
	strictCancel = []string{"StartDiscovery", "Connect", "StartNotify"}
	replyOps     = []uint16{protocol.CmdFirmwareVersion, protocol.CmdConfigRead, protocol.CmdBuzzer}
)

type bzCall struct {
	method string
	act    int
	at     time.Time
	work   time.Duration
}

type workClock struct{ ns atomic.Int64 }

// run counts in w the time in which the machine serves this process, until ctx ends. A D-Bus
// round trip after a sleep of 5 ms adds its real time, 10 ms at most.
func (w *workClock) run(ctx context.Context, bluez dbus.BusObject) {
	for last := time.Now(); ctx.Err() == nil; {
		time.Sleep(5 * time.Millisecond)
		_ = bluez.Call("org.freedesktop.DBus.Peer.Ping", 0).Err
		now := time.Now()
		w.ns.Add(int64(min(now.Sub(last), 10*time.Millisecond)))
		last = now
	}
}

// now gives the time that w counted.
func (w *workClock) now() time.Duration { return time.Duration(w.ns.Load()) }

type scanCtx struct{ context.Context }

// Err gives the error of a deadline when that is the cause, else the error of c.
func (c scanCtx) Err() error {
	if context.Cause(c.Context) == context.DeadlineExceeded {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

type faults struct {
	clock   workClock
	mu      sync.Mutex
	plan    map[string][]int
	log     []bzCall
	own     bool
	done    bool
	held    int
	passed  int
	links   int
	cancel  context.CancelFunc
	endScan context.CancelCauseFunc
	release chan struct{}
}

// start sets the faults of plan: pairs of a method and an action, 12 at
// most, and 2 at most that hold a call.
func (fl *faults) start(plan []byte, cancel context.CancelFunc) {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	fl.plan, fl.log, fl.own, fl.done = map[string][]int{}, nil, false, false
	fl.passed, fl.links, fl.cancel, fl.release = 0, 0, cancel, make(chan struct{})
	fl.endScan = func(error) {}
	holds := 0
	for i := 0; i+1 < len(plan) && i < 24; i += 2 {
		m, a := faultMethods[int(plan[i])%len(faultMethods)], int(plan[i+1])%actCount
		if a >= actHang && holds == 2 {
			a = actDelay
		}
		if a >= actHang {
			holds++
		}
		fl.plan[m] = append(fl.plan[m], a)
	}
}

// scan gives the context of a scan. It ends holdFor after BlueZ holds a call of the scan.
func (fl *faults) scan(ctx context.Context) context.Context {
	ctx, end := context.WithCancelCause(ctx)
	fl.mu.Lock()
	defer fl.mu.Unlock()
	fl.endScan = end
	return scanCtx{ctx}
}

// hook is the BlueZ hook: it applies the next planned action of method.
func (fl *faults) hook(_ uint32, method string) *dbus.Error {
	fl.mu.Lock()
	act := actOK
	q := fl.plan[method]
	useNextFault := !fl.own && !fl.done && len(q) > 0
	if useNextFault {
		act, fl.plan[method] = q[0], q[1:]
	}
	fl.log = append(fl.log, bzCall{method, act, time.Now(), fl.clock.now()})
	fl.held++
	cancel, release, endScan := fl.cancel, fl.release, fl.endScan
	fl.mu.Unlock()
	defer func() {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.held--
		refused := act == actBusy || act == actAbort || act == actRefuse
		if method == "Connect" && !refused {
			fl.passed++
		}
	}()
	switch act {
	case actDelay:
		time.Sleep(10 * time.Millisecond)
	case actBusy:
		return dbus.NewError("org.bluez.Error.InProgress", []any{"Operation already in progress"})
	case actAbort:
		return dbus.NewError("org.bluez.Error.Failed", []any{"le-connection-abort-by-local"})
	case actRefuse:
		return dbus.NewError("org.bluez.Error.NotReady", []any{"Resource Not Ready"})
	case actCancel:
		cancel()
		<-release
	case actHang:
		if method == "SetDiscoveryFilter" || method == "StartDiscovery" {
			time.AfterFunc(holdFor, func() { endScan(context.DeadlineExceeded) })
		}
		<-release
	}
	return nil
}

// end answers the held calls and stops the faults.
func (fl *faults) end() {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if !fl.done {
		fl.done = true
		close(fl.release)
	}
}

// ownCall runs fn, a call of the test itself, with no fault.
func (fl *faults) ownCall(fn func()) {
	fl.mu.Lock()
	fl.own = true
	fl.mu.Unlock()
	fn()
	fl.mu.Lock()
	fl.own = false
	fl.mu.Unlock()
}

// cost gives the longest time that the action of c can add to the operation
// that made c. A cancel at a strict method adds none: it ends the operation.
// Only a held StartDiscovery adds startGrace after the end of its scan.
func cost(c bzCall) time.Duration {
	strict := c.act == actCancel && slices.Contains(strictCancel, c.method)
	switch {
	case c.act >= actHang && c.method == "StartDiscovery":
		return startGrace
	case c.act == actOK, strict:
		return 0
	case c.act >= actHang && c.method == "Connect":
		return connectTimeout
	case c.act >= actHang && c.method == "Disconnect":
		return disconnectGrace
	case c.act >= actHang && c.method == "WriteValue":
		return writeTimeout
	case c.act >= actHang:
		return busTimeout
	}
	return 10 * time.Millisecond
}

// run runs op and fails when op ends after base plus the cost of its BlueZ
// calls, or after slack plus the cost of the later calls of a cancel, on the work clock.
func (fl *faults) run(t *testing.T, name string, base time.Duration, op func()) []bzCall {
	t.Helper()
	start, from, done := time.Now(), fl.clock.now(), make(chan struct{})
	go func() { defer close(done); op() }()
	select {
	case <-done:
	case <-time.After(hang):
		t.Fatalf("%s did not end; BlueZ calls: %v", name, fl.since(start, time.Now()))
	}
	end := fl.clock.now()
	calls := fl.since(start, time.Now())
	limit, by := from+base+slack, "its faults"
	for _, c := range calls {
		limit += cost(c)
	}
	for i, c := range calls {
		if c.act != actCancel || !slices.Contains(strictCancel, c.method) {
			continue
		}
		l := c.work + slack + cost(c)
		for _, later := range calls[i+1:] {
			l += cost(later)
		}
		if l < limit {
			limit, by = l, "a cancel at "+c.method
		}
	}
	if end > limit {
		t.Fatalf("%s ended after %v (%v of work), later than the limit %v of %s; BlueZ calls: %v", name, time.Since(start), end-from, limit-from, by, calls)
	}
	return calls
}

// since gives the BlueZ calls that started between from and to.
func (fl *faults) since(from, to time.Time) []bzCall {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	var out []bzCall
	for _, c := range fl.log {
		if !c.at.Before(from) && !c.at.After(to) {
			out = append(out, c)
		}
	}
	return out
}

// allCalls reports whether each call of calls is an action that ok allows.
func allCalls(calls []bzCall, ok func(bzCall) bool) bool {
	return !slices.ContainsFunc(calls, func(c bzCall) bool { return !ok(c) })
}

// String gives the method and the action of c.
func (c bzCall) String() string {
	return c.method + ":" + []string{"ok", "delay", "busy", "abort", "refuse", "hang", "cancel"}[c.act]
}

// replies gives the frames that a fake display with cfg sends for each
// opcode of replyOps, with no BLE between.
func replies(t testing.TB, cfg *config.Config) map[uint16][][]byte {
	d, err := opendisplaytest.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	l, m := d.Connect(), map[uint16][][]byte{}
	for _, op := range replyOps {
		if err := l.Write(protocol.Frame(op), true); err != nil {
			t.Fatal(err)
		}
		for len(l.Notifications()) > 0 {
			m[op] = append(m[op], <-l.Notifications())
		}
	}
	return m
}

// readNotes gives the first n notifications of c, and reports whether the
// channel closed. It stops after the hang limit.
func readNotes(c *Conn, n int) (got [][]byte, closed bool) {
	timeout := time.After(hang)
	for len(got) < n {
		select {
		case b, ok := <-c.Notifications():
			if !ok {
				return got, true
			}
			got = append(got, b)
		case <-timeout:
			return got, false
		}
	}
	return got, false
}

// notesClose reports whether the notifications of c close before the hang limit.
func notesClose(c *Conn) bool {
	_, closed := readNotes(c, math.MaxInt)
	return closed
}

// closeOnExec marks each open file above stderr close-on-exec, so that a
// child process does not keep the pipes of a fuzz worker open.
func closeOnExec(t testing.TB) {
	fds, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range fds {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
			syscall.CloseOnExec(fd)
		}
	}
}

// FuzzBlueZFaults checks the BLE transport on a fake BlueZ that fails, waits
// or cancels at the calls that the fuzzer picks.
func FuzzBlueZFaults(f *testing.F) {
	if testing.Short() {
		f.Skip("takes 6 s, and nobody tried it under QEMU")
	}
	// Step 1: Start the fake BlueZ after a scan that finds no bus.
	cfg := &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
		Displays: []config.DisplayConfig{{PixelWidth: 800, PixelHeight: 480}}}
	closeOnExec(f)
	s := bluezsim.Start(f, cfg)
	f.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+filepath.Join(f.TempDir(), "none"))
	if err := Scan(context.Background(), func(Found) {}); err == nil {
		f.Fatal("a scan with no bus gave no error")
	}
	f.Setenv("DBUS_SYSTEM_BUS_ADDRESS", s.Bus)
	old := []time.Duration{busTimeout, scanPause, connectTimeout, connectBackoff, disconnectGrace, startGrace, writeTimeout}
	f.Cleanup(func() {
		busTimeout, scanPause, connectTimeout, connectBackoff, disconnectGrace, startGrace, writeTimeout = old[0], old[1], old[2], old[3], old[4], old[5], old[6]
	})
	want := replies(f, cfg)
	other, err := dbus.Connect(s.Bus)
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { _ = other.Close() })
	// Step 2: Give each time limit the time of 100 BlueZ calls or more, because a busy machine answers late.
	start := time.Now()
	for range 100 {
		_ = other.Object("org.bluez", "/").Call("org.freedesktop.DBus.Peer.Ping", 0).Err
	}
	calls := time.Since(start)
	limit := func(ms time.Duration) time.Duration { return max(ms*time.Millisecond, calls) }
	busTimeout, connectTimeout, writeTimeout, disconnectGrace, startGrace = limit(400), limit(500), limit(400), limit(300), limit(100)
	scanPause, connectBackoff = 5*time.Millisecond, 5*time.Millisecond
	dev := other.Object("org.bluez", macPath(bluezsim.Address))
	fl := &faults{release: make(chan struct{})}
	clockCtx, stopClock := context.WithCancel(context.Background())
	f.Cleanup(stopClock)
	go fl.clock.run(clockCtx, other.Object("org.bluez", "/"))
	s.Hook(fl.hook)
	s.Log(func(_ uint32, event string) {
		if event == "connect" {
			fl.mu.Lock()
			fl.links++
			fl.mu.Unlock()
		}
	})
	// Step 3: Add the fixed cases: busy scans and aborts, holds, cancels, forged signals, a bus that closes and Disconnect faults.
	f.Add([]byte(nil), []byte{0, 1, 2}, byte(0))
	f.Add([]byte{1, actBusy, 1, actBusy, 0, actBusy, 3, actAbort, 3, actAbort, 3, actAbort}, []byte{1}, byte(0))
	f.Add([]byte{1, actHang}, []byte(nil), byte(0))
	f.Add([]byte{1, actCancel}, []byte(nil), byte(0))
	f.Add([]byte{2, actHang, 0, actOK, 0, actHang}, []byte{0}, byte(0))
	f.Add([]byte{3, actHang}, []byte(nil), byte(0))
	f.Add([]byte{3, actCancel}, []byte(nil), byte(0))
	f.Add([]byte{6, actHang}, []byte{1, 0, 1}, byte(1|2))
	f.Add([]byte(nil), []byte(nil), byte(4|5<<3))
	f.Add([]byte{4, actHang}, []byte{0}, byte(0))
	f.Add([]byte{4, actHang}, []byte(nil), byte(2))
	f.Add([]byte{5, actRefuse, 4, actHang}, []byte(nil), byte(0))
	f.Add([]byte{4, actCancel}, []byte(nil), byte(0))
	f.Add([]byte{4, actRefuse}, []byte{1}, byte(0))
	f.Add([]byte{7, actOK, 7, actHang}, []byte{0, 1}, byte(0))
	f.Add([]byte{7, actHang, 4, actHang}, []byte{0}, byte(0))
	f.Fuzz(func(t *testing.T, plan, writes []byte, flags byte) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		fl.start(plan, cancel)
		defer fl.end()
		// Step 4: Scan on a private bus that closes at a time the fuzzer picks.
		if flags&4 != 0 {
			bus, err := dbus.Connect(s.Bus)
			if err != nil {
				t.Fatal(err)
			}
			wait := time.Duration(flags>>3) * 10 * time.Millisecond
			var serr error
			fl.run(t, "a scan on a bus that closes", wait, func() {
				time.AfterFunc(wait, func() { _ = bus.Close() })
				serr = scanBus(ctx, bus, func(Found) {})
			})
			if serr == nil && ctx.Err() == nil {
				t.Fatal("a scan on a bus that closed gave no error")
			}
		}
		// Step 5: Find the display.
		var found Found
		var ferr error
		calls := fl.run(t, "Find", holdFor, func() { found, ferr = Find(fl.scan(ctx), bluezsim.Address) })
		transient := allCalls(calls, func(c bzCall) bool {
			return c.method == "StopDiscovery" || c.act <= actBusy
		})
		noRefusal := allCalls(calls, func(c bzCall) bool { return c.act < actBusy || c.act >= actHang })
		contextErr := errors.Is(ferr, context.Canceled) || errors.Is(ferr, context.DeadlineExceeded)
		switch {
		case contextErr:
			t.Fatalf("Find gave the context error %q, want ErrNotFound; BlueZ calls: %v", ferr, calls)
		case ferr != nil && transient && ctx.Err() == nil:
			t.Fatalf("Find after transient faults only gave %q, want the display; BlueZ calls: %v", ferr, calls)
		case ferr != nil && !errors.Is(ferr, ErrNotFound) && noRefusal:
			t.Fatalf("Find with no refusal gave %q, want ErrNotFound; BlueZ calls: %v", ferr, calls)
		}
		// Step 6: Connect.
		var c *Conn
		cerr := ferr
		if ferr == nil {
			calls = fl.run(t, "connect", 0, func() { c, cerr = connect(ctx, found) })
			aborts := 0
			clean := allCalls(calls, func(c bzCall) bool {
				if c.method == "Connect" && c.act == actAbort {
					aborts++
					return true
				}
				return c.act <= actDelay
			})
			missedLink := cerr != nil && clean && aborts < connectAttempts && ctx.Err() == nil
			if missedLink {
				t.Fatalf("connect after %d aborts gave %q, want a link; BlueZ calls: %v", aborts, cerr, calls)
			}
		}
		// Step 7: Forge BlueZ signals from another sender, write commands and read the replies in order.
		if cerr == nil {
			if flags&1 != 0 {
				char, err := charPath(context.Background(), other, devicePath(c), c.char.UUID().String())
				if err != nil {
					t.Fatal(err)
				}
				pc := "org.freedesktop.DBus.Properties.PropertiesChanged"
				_ = other.Emit(devicePath(c), pc, "org.bluez.Device1", map[string]dbus.Variant{"Connected": dbus.MakeVariant(false)}, []string{})
				_ = other.Emit(char, pc, "org.bluez.GattCharacteristic1", map[string]dbus.Variant{"Value": dbus.MakeVariant([]byte{0xEE, 0xEE})}, []string{})
				time.Sleep(50 * time.Millisecond)
			}
			var exp [][]byte
			heldWrite := false
			for _, b := range writes[:min(len(writes), 8)] {
				op := replyOps[int(b)%len(replyOps)]
				var werr error
				fl.run(t, "Write", 0, func() { werr = c.Write(protocol.Frame(op), true) })
				if werr != nil {
					heldWrite = errors.Is(werr, errWriteHeld)
					break
				}
				exp = append(exp, want[op]...)
			}
			if got, _ := readNotes(c, len(exp)); !slices.EqualFunc(got, exp, bytes.Equal) || c.Closed() != heldWrite {
				t.Fatalf("notifications %x, closed %v; want %x, and a closed link only after a held write (%v)", got, c.Closed(), exp, heldWrite)
			}
			// Step 8: Drop the link on the BlueZ side, or close it.
			if flags&2 != 0 {
				fl.ownCall(func() { _ = dev.Call("org.bluez.Device1.Disconnect", 0).Err })
				if !notesClose(c) {
					t.Fatal("a drop on the BlueZ side did not close the notifications")
				}
			}
			errs := make([]error, 3)
			calls = fl.run(t, "Close", 0, func() {
				var wg sync.WaitGroup
				for i := range errs {
					wg.Go(func() { errs[i] = c.Close() })
				}
				wg.Wait()
			})
			if !notesClose(c) {
				t.Fatal("Close did not close the notifications")
			}
			// Step 9: Three Close calls send one Disconnect and give one result, as its fault says.
			disconnects, act := 0, actOK
			for _, call := range calls {
				if call.method == "Disconnect" {
					disconnects, act = disconnects+1, call.act
				}
			}
			dropped, held, refusedClose := flags&2 != 0 || heldWrite, act >= actHang, act >= actBusy && act < actHang
			wantErr := !dropped && (held || refusedClose)
			first := fmt.Sprint(errs[0])
			sameErr := first == fmt.Sprint(errs[1]) && first == fmt.Sprint(errs[2])
			heldWithoutTimeout := held && !dropped && !strings.Contains(first, "no answer to Disconnect")
			switch {
			case disconnects != 1:
				t.Fatalf("%d Disconnect calls for 3 Close calls, want 1; BlueZ calls: %v", disconnects, calls)
			case !sameErr:
				t.Fatalf("Close errors %v, want one error 3 times", errs)
			case (errs[0] != nil) != wantErr, heldWithoutTimeout:
				t.Fatalf("Close gave %v with a Disconnect fault %d, dropped %v; BlueZ calls: %v", errs[0], act, dropped, calls)
			}
		}
		// Step 10: Answer the held calls. A link that comes late must close, unless BlueZ refused a disconnect.
		fl.end()
		refused := slices.ContainsFunc(fl.since(time.Time{}, time.Now()), func(c bzCall) bool {
			return c.method == "Disconnect" && c.act >= actBusy && c.act < actHang
		})
		var up bool
		for deadline := fl.clock.now() + settle; ; time.Sleep(5 * time.Millisecond) {
			fl.mu.Lock()
			quiet := fl.held == 0 && fl.passed == fl.links
			fl.mu.Unlock()
			up = dev.Call("org.freedesktop.DBus.Properties.Get", 0, "org.bluez.Device1", "Connected").Store(&up) == nil && up
			settled := quiet && (!up || refused)
			if settled || fl.clock.now() > deadline {
				break
			}
		}
		if up && !refused {
			t.Fatalf("the link is still up %v after the held calls ended; BlueZ calls: %v", settle, fl.since(time.Time{}, time.Now()))
		}
		fl.ownCall(func() { _ = dev.Call("org.bluez.Device1.Disconnect", 0).Err })
	})
}
