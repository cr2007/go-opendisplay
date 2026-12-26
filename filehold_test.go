package opendisplay

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

var errHeld = errors.New("held by another program")

func isHeld(err error) bool { return errors.Is(err, errHeld) }

func TestUntilFreeWaitsForTheOtherProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, calls := time.Now(), 0
		err := untilFree(isHeld, func() error {
			if calls++; time.Since(start) < 100*time.Millisecond {
				return errHeld
			}
			return nil
		})
		took := time.Since(start)
		waitGrows := took <= 200*time.Millisecond && calls <= 9
		if err != nil || !waitGrows {
			t.Fatalf("%v after %s and %d calls, want no error in at most 200ms and 9 calls", err, took, calls)
		}
	})
}

func TestUntilFreeGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		err := untilFree(isHeld, func() error { return errHeld })
		took := time.Since(start)
		stopsInTime := took >= 2*time.Second && took < 4*time.Second
		if !isHeld(err) || !stopsInTime {
			t.Fatalf("%v after %s, want the held error after 2 to 4 s", err, took)
		}
	})
}

func TestUntilFreeStopsAtAnotherError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start, other := time.Now(), errors.New("disk full")
		if err := untilFree(isHeld, func() error { return other }); err != other || time.Since(start) != 0 {
			t.Fatalf("%v after %s, want the first error at once", err, time.Since(start))
		}
	})
}
