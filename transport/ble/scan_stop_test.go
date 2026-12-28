package ble

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestStopperTriesAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		stop, _ := stopper(func() error {
			if calls++; calls < 3 {
				return errors.New("not scanning")
			}
			return nil
		})
		stop()
		stop()
		if calls != 3 {
			t.Errorf("%d calls, want 3: two before the scan runs, and no call after a success", calls)
		}
	})
}

func TestStopperEndWaitsForTheStop(t *testing.T) {
	// Step 1: end the scan while its stop still runs.
	calls, stopped := 0, false
	entered := make(chan struct{})
	stop, end := stopper(func() error {
		calls++
		close(entered)
		time.Sleep(50 * time.Millisecond)
		stopped = true
		return nil
	})
	go stop()
	<-entered
	end()
	if !stopped {
		t.Error("end came back before the running stop, which can then stop the next scan")
	}
	// Step 2: a stop after the end must do nothing.
	stop()
	if calls != 1 {
		t.Errorf("%d calls, want 1", calls)
	}
}

func TestStopperEndsWithTheScan(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stop, end := stopper(func() error { return errors.New("not scanning") })
		done := make(chan struct{})
		go func() { stop(); close(done) }()
		time.Sleep(time.Second)
		end()
		<-done
	})
}
