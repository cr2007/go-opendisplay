package ble

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestWriteWithinEdges(t *testing.T) {
	refused := errors.New("refused")
	for _, c := range []struct {
		name         string
		answer, drop time.Duration
		err, want    error
		closed       bool
		after        time.Duration
	}{
		{name: "answer just in time", answer: writeTimeout - 1, after: writeTimeout - 1},
		{name: "refusal", answer: time.Second, err: refused, want: refused, after: time.Second},
		{name: "answer too late", answer: writeTimeout + 1, want: errWriteHeld, closed: true, after: writeTimeout},
		{name: "answer just after a drop", answer: time.Second + 1, drop: time.Second, closed: true, after: time.Second + 1},
		{name: "drop with no answer", answer: time.Hour, drop: time.Second, want: errLinkClosed, closed: true, after: time.Second + dropGrace},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				conn := &Conn{notes: make(chan []byte), gone: make(chan struct{})}
				if c.drop > 0 {
					time.AfterFunc(c.drop, conn.shut)
				}
				start := time.Now()
				err := conn.writeWithin(func() error { time.Sleep(c.answer); return c.err })
				asWanted := errors.Is(err, c.want) && time.Since(start) == c.after && conn.Closed() == c.closed
				if took := time.Since(start); !asWanted {
					t.Errorf("got %v after %v, closed %v; want %v after %v, closed %v", err, took, conn.Closed(), c.want, c.after, c.closed)
				}
				time.Sleep(c.answer)
			})
		})
	}
}
