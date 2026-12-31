package main

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func power(mode uint8, sleep uint16) *config.Config {
	return &config.Config{Power: &config.PowerOption{PowerMode: mode, DeepSleepTimeSeconds: sleep}}
}

// serveFor runs serve for 300 ms with the given keep time, and call in the background.
func serveFor(t *testing.T, s *shell, keep time.Duration, call func(addr string)) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	old := keepAlive
	keepAlive = keep
	t.Cleanup(func() { keepAlive = old })
	time.AfterFunc(slow*300*time.Millisecond, func() { ln.Close() })
	go call(ln.Addr().String())
	if err := s.serveOn(t.Context(), ln); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestServeKeepsTheLinkWithCallsThatSendNothing(t *testing.T) {
	s, fd, _, _, _ := fakeShell(t)
	l, _ := s.open(t.Context())
	l.cfg, l.conn = power(1, 0), &ble.Conn{}
	s.l = l
	serveFor(t, s, slow*50*time.Millisecond, func(addr string) {
		for {
			c, err := net.Dial("tcp", addr)
			if err != nil {
				return
			}
			c.Close()
			time.Sleep(5 * time.Millisecond)
		}
	})
	if fd.msdReads < 2 {
		t.Errorf("%d commands on a link whose calls send nothing, want 2 or more", fd.msdReads)
	}
}

func TestKeepAliveIsBelowTheFirmwareLimit(t *testing.T) {
	if keepAlive > 100*time.Second {
		t.Errorf("keepAlive is %v; the firmware drops a silent client after 120 s", keepAlive)
	}
}

func TestServeKeepsAnIdleLink(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  *config.Config
		lost bool
		keep bool
	}{
		{"battery", power(1, 0), false, true},
		{"USB with a sleep time", power(2, 600), false, true},
		{"battery with deep sleep", power(1, 600), false, false},
		{"no power block", &config.Config{}, false, true},
		{"config not known after raw", nil, false, true},
		{"lost link", power(1, 0), true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, fd, opens, _, _ := fakeShell(t)
			l, _ := s.open(t.Context())
			l.cfg, l.conn, l.closing = c.cfg, &ble.Conn{}, c.lost
			s.l, *opens = l, 0
			serveFor(t, s, 10*time.Millisecond, func(string) {})
			kept := fd.msdReads >= 2
			if kept != c.keep || *opens != 0 {
				t.Errorf("%d commands on the idle link and %d new links, want keep %v and 0", fd.msdReads, *opens, c.keep)
			}
		})
	}
}
