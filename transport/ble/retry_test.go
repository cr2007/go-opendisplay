package ble

import (
	"errors"
	"testing"
	"time"
)

// A connect that BlueZ never answers ends at the deadline: the pending connect
// is canceled, and a link that comes up late is closed again.
func TestConnectWithin(t *testing.T) {
	old := connectTimeout
	connectTimeout = 20 * time.Millisecond
	t.Cleanup(func() { connectTimeout = old })

	answer := make(chan struct{})
	canceled, closed := 0, make(chan int, 1)
	_, err := connectWithin(func() (int, error) {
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

	v, err := connectWithin(func() (int, error) { return 1, nil }, func() { t.Fatal("cancel on a fast connect") }, func(int) {})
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
