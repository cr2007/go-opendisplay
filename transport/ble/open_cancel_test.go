package ble

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	opendisplay "github.com/cr2007/go-opendisplay"
)

// openWithKey runs OpenWith on a fake link and gives its result and the number
// of closes. key stands for the key check; closed ends when the link closes.
func openWithKey(ctx context.Context, t *testing.T, key func(closed <-chan struct{}) error) (Opened, *atomic.Int32, error) {
	t.Helper()
	var closes atomic.Int32
	closed := make(chan struct{})
	conn := &Conn{release: sync.OnceValue(func() error { closes.Add(1); close(closed); return nil })}
	dial = func(context.Context, Found) (*Conn, error) { return conn, nil }
	openKeyFile = func(opendisplay.Transport, string, string) (*opendisplay.Device, bool, error) {
		return &opendisplay.Device{}, false, key(closed)
	}
	defer func() { dial, openKeyFile = connect, opendisplay.OpenKeyFile }()
	o, err := OpenWith(ctx, Found{Address: "AA:BB:CC:DD:EE:FF"}, OpenOptions{Target: "AA:BB:CC:DD:EE:FF"})
	return o, &closes, err
}

func TestCancelEndsTheKeyCheck(t *testing.T) {
	for name, answer := range map[string]error{"link error": opendisplay.ErrDisconnected, "good answer at the same time": nil} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				o, closes, err := openWithKey(ctx, t, func(closed <-chan struct{}) error { cancel(); <-closed; return answer })
				if !errors.Is(err, context.Canceled) || o.Device != nil {
					t.Errorf("device %v, error %v; want no device and the end of ctx", o.Device, err)
				}
				keptAnswer := answer == nil || errors.Is(err, answer)
				if !keptAnswer || closes.Load() != 1 {
					t.Errorf("error %v, %d closes; want it to hold %v, and 1 close", err, closes.Load(), answer)
				}
			})
		})
	}
}

func TestCancelAfterTheOpenKeepsTheLink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		o, closes, err := openWithKey(ctx, t, func(<-chan struct{}) error { return nil })
		cancel()
		synctest.Wait()
		kept := err == nil && o.Device != nil && closes.Load() == 0
		if !kept {
			t.Errorf("device %v, error %v, %d closes; want an open link that the caller keeps", o.Device, err, closes.Load())
		}
	})
}
