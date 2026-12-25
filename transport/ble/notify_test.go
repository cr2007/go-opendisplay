package ble

import (
	"errors"
	"testing"
)

func TestLinkFrame(t *testing.T) {
	for _, c := range []struct {
		mtu  uint16
		err  error
		goos string
		want int
	}{
		{23, nil, "linux", 20},
		{103, nil, "linux", 100},
		{247, nil, "linux", 244},
		{517, nil, "windows", 244},
		{182, nil, "darwin", 182},
		{512, nil, "darwin", 244},
		{20, nil, "linux", 20},
		{0, nil, "linux", 244},
		{23, errors.New("no MTU"), "linux", 244},
	} {
		if got := linkFrame(c.mtu, c.err, c.goos); got != c.want {
			t.Errorf("MTU %d, error %v, %s: %d, want %d", c.mtu, c.err, c.goos, got, c.want)
		}
	}
}

func TestNotifyPayload(t *testing.T) {
	for _, c := range []struct {
		mtu  uint16
		err  error
		goos string
		want int
	}{
		{247, nil, "linux", 244},
		{23, nil, "linux", 20},
		{185, nil, "windows", 182},
		{182, nil, "darwin", 182},
		{2, nil, "linux", 20},
		{0, nil, "darwin", 20},
		{247, errors.New("no MTU"), "linux", 20},
	} {
		if got := notifyPayload(c.mtu, c.err, c.goos); got != c.want {
			t.Errorf("MTU %d, error %v, %s: %d, want %d", c.mtu, c.err, c.goos, got, c.want)
		}
	}
}

func TestUntrackKeepsANewerLink(t *testing.T) {
	old, cur := &Conn{addr: "untrack-test"}, &Conn{addr: "untrack-test"}
	track(old)
	track(cur)
	untrack(old)
	connsMu.Lock()
	kept := conns["untrack-test"]
	connsMu.Unlock()
	untrack(cur)
	connsMu.Lock()
	_, left := conns["untrack-test"]
	connsMu.Unlock()
	if kept != cur || left {
		t.Fatalf("untrack of the old link kept %p (want the new %p); untrack of the new link left it: %v", kept, cur, left)
	}
}
