package ble

import (
	"errors"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

type closeCounter struct {
	opendisplay.Transport
	closes int
}

func (c *closeCounter) Close() error { c.closes++; return nil }

func TestOpenFoundClosesOnError(t *testing.T) {
	for _, want := range []error{opendisplay.ErrUnclaimed, errors.New("wrong key")} {
		conn := &closeCounter{}
		dial = func(Found) (opendisplay.Transport, error) { return conn, nil }
		openKeyFile = func(opendisplay.Transport, string, string) (*opendisplay.Device, bool, error) {
			return &opendisplay.Device{}, false, want
		}
		t.Cleanup(func() {
			dial = func(f Found) (opendisplay.Transport, error) { return Connect(f) }
			openKeyFile = opendisplay.OpenKeyFile
		})
		d, err := OpenFound(Found{Address: "AA:BB:CC:DD:EE:FF"}, "")
		if d != nil || !errors.Is(err, want) || conn.closes != 1 {
			t.Errorf("error %v: device %v, err %v, %d closes; want nil, the error, 1 close", want, d, err, conn.closes)
		}
	}
}

func TestOpenFoundDialError(t *testing.T) {
	want := errors.New("no link")
	dial = func(Found) (opendisplay.Transport, error) { return nil, want }
	t.Cleanup(func() { dial = func(f Found) (opendisplay.Transport, error) { return Connect(f) } })
	if d, err := OpenFound(Found{}, ""); d != nil || !errors.Is(err, want) {
		t.Fatalf("device %v, err %v; want nil and the dial error", d, err)
	}
}
