package ble

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"tinygo.org/x/bluetooth"
)

func TestStopOnDoneLeavesNoGoroutine(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	before := runtime.NumGoroutine()
	for range 50 {
		stopOnDone(ctx, func() {})()
	}
	time.Sleep(50 * time.Millisecond)
	if n := runtime.NumGoroutine() - before; n > 5 {
		t.Fatalf("%d goroutines left after 50 released scans", n)
	}
}

func TestFoundRebooted(t *testing.T) {
	msd := make([]byte, 14)
	for _, c := range []struct {
		status byte
		msd    []byte
		want   bool
	}{{0x02, msd, true}, {0x00, msd, false}, {0x02, msd[:5], false}, {0x02, nil, false}} {
		m := append([]byte(nil), c.msd...)
		if len(m) == 14 {
			m[13] = c.status
		}
		if got := (Found{MSD: m}).Rebooted(); got != c.want {
			t.Errorf("status 0x%02x, %d bytes: %v, want %v", c.status, len(m), got, c.want)
		}
	}
}

func TestFoundMatches(t *testing.T) {
	f := Found{Address: "AA:BB:CC:DD:EE:FF", Name: "Desk"}
	for target, want := range map[string]bool{
		"AA:BB:CC:DD:EE:FF": true, "aa:bb:cc:dd:ee:ff": true, "Desk": true,
		"desk": false, "AA:BB": false, "": false,
	} {
		if got := f.Matches(target); got != want {
			t.Errorf("Matches(%q) = %v, want %v", target, got, want)
		}
	}
}

func TestStopOnDoneStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	release := stopOnDone(ctx, func() { close(stopped) })
	defer release()
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("stop not called after cancel")
	}
}

func TestConnectWithin(t *testing.T) {
	old := connectTimeout
	connectTimeout = 20 * time.Millisecond
	t.Cleanup(func() { connectTimeout = old })

	answer := make(chan struct{})
	canceled, closed := 0, make(chan int, 1)
	_, err := connectWithin(context.Background(), func() (int, error) {
		<-answer
		return 7, nil
	}, func() { canceled++; close(answer) }, func(v int) { closed <- v })
	if err == nil || canceled != 1 {
		t.Fatalf("error %v, %d cancels; want a timeout error and 1 cancel", err, canceled)
	}
	select {
	case v := <-closed:
		if v != 7 {
			t.Fatalf("closed %d, want the late link 7", v)
		}
	case <-time.After(time.Second):
		t.Fatal("the late link is not closed")
	}

	v, err := connectWithin(context.Background(), func() (int, error) { return 1, nil }, func() { t.Fatal("cancel on a fast connect") }, func(int) {})
	if v != 1 || err != nil {
		t.Fatalf("fast connect: %d, %v", v, err)
	}
}

func TestConnectRetry(t *testing.T) {
	old := connectBackoff
	connectBackoff = 0
	t.Cleanup(func() { connectBackoff = old })
	abort := errors.New("bluetooth: failed to connect: le-connection-abort-by-local")
	for _, c := range []struct {
		name      string
		fails     []error
		wantCalls int
		wantErr   bool
	}{
		{"transient then ok", []error{abort, abort}, 3, false},
		{"canceled then ok", []error{errors.New("br-connection-canceled")}, 2, false},
		{"other error is not retried", []error{errors.New("Device not found")}, 1, true},
		{"gives up after the last attempt", []error{abort, abort, abort, abort, abort}, connectAttempts, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			_, err := connectRetry(func() (int, error) {
				calls++
				if calls <= len(c.fails) {
					return 0, c.fails[calls-1]
				}
				return 1, nil
			})
			if calls != c.wantCalls || (err != nil) != c.wantErr {
				t.Fatalf("%d calls, error %v; want %d calls, error %v", calls, err, c.wantCalls, c.wantErr)
			}
		})
	}
}

func TestScanRetry(t *testing.T) {
	old := scanPause
	scanPause = time.Millisecond
	t.Cleanup(func() { scanPause = old })
	stopped := errors.New("bluetooth: scan was stopped unexpectedly")
	busy := errors.New("Operation already in progress")
	calls := 0
	err := scanRetry(context.Background(), func() error {
		calls++
		return []error{stopped, busy, nil}[calls-1]
	})
	if err != nil || calls != 3 {
		t.Fatalf("%d calls, error %v; want 3 calls and no error", calls, err)
	}
	calls = 0
	if err := scanRetry(context.Background(), func() error { calls++; return errors.New("Not Ready") }); err == nil || calls != 1 {
		t.Fatalf("other error: %d calls, error %v", calls, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	calls = 0
	if err := scanRetry(ctx, func() error { calls++; cancel(); return stopped }); err == nil || calls != 1 {
		t.Fatalf("ended context: %d calls, error %v", calls, err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	calls = 0
	err = scanRetry(ctx, func() error {
		if calls++; calls == 1 {
			return busy
		}
		cancel()
		return ctx.Err()
	})
	if err != busy || calls != 2 {
		t.Fatalf("the time ended inside the second try: %d calls, error %v; want 2 calls and the error of the first", calls, err)
	}
}

func TestEnableRetriesAfterFailure(t *testing.T) {
	old := enableAdapter
	t.Cleanup(func() { enableAdapter = old; enabled = false })
	enabled = false
	calls := 0
	enableAdapter = func() error {
		calls++
		if calls == 1 {
			return errors.New("adapter hci0 does not exist")
		}
		return nil
	}
	if err := enable(); err == nil {
		t.Fatal("first enable: no error")
	}
	for range 2 {
		if err := enable(); err != nil {
			t.Fatalf("enable after the adapter came up: %v", err)
		}
	}
	if calls != 2 {
		t.Fatalf("adapter enabled %d times, want 2 (no call after a success)", calls)
	}
}

func TestJoinedWaitsForTheScanCallback(t *testing.T) {
	var calls atomic.Int32
	entered := make(chan struct{})
	fn, end := joined(func(Found) {
		if calls.Add(1) == 1 {
			close(entered)
			time.Sleep(100 * time.Millisecond)
			calls.Add(10)
		}
	})
	go fn(Found{})
	<-entered
	end()
	fn(Found{})
	if n := calls.Load(); n != 11 {
		t.Errorf("state %d after end, want 11: the running call ended and no later one ran", n)
	}
}

func TestConnectWithNoDeviceIsAnError(t *testing.T) {
	dev := bluetooth.Device{}
	dev.Address.Set(map[bool]string{true: "00000000-0000-0000-0000-000000000001", false: "00:00:00:00:00:01"}[runtime.GOOS == "darwin"])
	if _, err := linked(dev, nil); err != nil {
		t.Errorf("a device gave %v", err)
	}
	refused := errors.New("refused")
	if _, err := linked(bluetooth.Device{}, refused); err != refused {
		t.Errorf("a refused connect gave %v, want its error", err)
	}
	if _, err := linked(bluetooth.Device{}, nil); err == nil {
		t.Error("an empty device gave no error")
	}
}
