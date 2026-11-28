package ble

import (
	"errors"
	"testing"
)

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
