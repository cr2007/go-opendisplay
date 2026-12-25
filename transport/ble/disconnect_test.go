package ble

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestDisconnectWithinEdges(t *testing.T) {
	refused := errors.New("org.bluez.Error.Failed")
	for _, c := range []struct {
		name    string
		answer  time.Duration
		err     error
		timeout bool
	}{
		{"at once", 0, nil, false},
		{"a refusal", time.Second, refused, false},
		{"just in time", disconnectGrace - time.Nanosecond, nil, false},
		{"a refusal just in time", disconnectGrace - time.Nanosecond, refused, false},
		{"just late", disconnectGrace + time.Nanosecond, nil, true},
		{"a refusal just late", disconnectGrace + time.Nanosecond, refused, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			// Step 1: In fake time, let BlueZ answer after c.answer.
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				err := disconnectWithin(func() error { time.Sleep(c.answer); return c.err })
				took := time.Since(start)
				// Step 2: The answer comes back up to the grace, then the timeout.
				timedOut := err != nil && strings.Contains(err.Error(), "no answer to Disconnect from BlueZ in 5s")
				wrongAnswer := !c.timeout && !errors.Is(err, c.err)
				if timedOut != c.timeout || wrongAnswer {
					t.Errorf("error %v, want the timeout %v or the answer %v", err, c.timeout, c.err)
				}
				if want := min(c.answer, disconnectGrace); took != want {
					t.Errorf("took %v, want %v", took, want)
				}
				// Step 3: Let a late answer come. synctest.Test fails if its goroutine then stays.
				time.Sleep(c.answer)
			})
		})
	}
}

func TestDisconnectWithinLeavesNoGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Step 1: BlueZ gets the call and holds it past the grace.
		asked, release := make(chan struct{}), make(chan struct{})
		err := disconnectWithin(func() error { close(asked); <-release; return nil })
		select {
		case <-asked:
		default:
			t.Error("BlueZ got no Disconnect")
		}
		if err == nil {
			t.Error("a held Disconnect gave no error")
		}
		// Step 2: BlueZ answers late. synctest.Test then fails if the call does not end.
		close(release)
	})
}
