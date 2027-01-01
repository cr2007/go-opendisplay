package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type missedClose struct {
	net.Conn
	deadline time.Time
	missed   bool
	t        *testing.T
}

func (c *missedClose) SetReadDeadline(t time.Time) error {
	c.deadline = t
	return c.Conn.SetReadDeadline(t)
}

// Read misses a close that comes while it waits, as on Windows: it ends only
// at its deadline. The next Read sees the close at once.
func (c *missedClose) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != io.EOF || c.missed {
		return n, err
	}
	c.missed = true
	if c.deadline.IsZero() {
		c.t.Error("a read with no deadline missed the close: on Windows it never ends")
		return 0, err
	}
	time.Sleep(time.Until(c.deadline))
	return 0, os.ErrDeadlineExceeded
}

func TestTimedConnSeesAMissedClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		here, there := net.Pipe()
		go func() {
			time.Sleep(time.Minute)
			_ = writeFrame(there, frameOut, []byte("late"))
			there.Close()
		}()
		r := bufio.NewReader(timedConn{&missedClose{Conn: here, t: t}})
		typ, p, err := readFrame(r)
		wrongFrame := err != nil || typ != frameOut || string(p) != "late"
		if wrongFrame {
			t.Fatalf("a frame after a minute: got %c %q, %v", typ, p, err)
		}
		if _, _, err := readFrame(r); !errors.Is(err, io.EOF) {
			t.Fatalf("after the close: %v, want EOF", err)
		}
	})
}

func TestServeStopsTheCommandAtAMissedClose(t *testing.T) {
	sv := fakeServe(t)
	started := make(chan struct{}, 1)
	wait = func(ctx context.Context, _ time.Duration) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	t.Cleanup(func() { wait = sleepCtx })
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	server, client := net.Pipe()
	go func() { _, _ = io.Copy(io.Discard, client) }()
	go func() {
		melody := strings.Repeat("A5:100 C6:100 ", 125)
		_ = json.NewEncoder(client).Encode(request{Args: []string{"buzz", "-melody=" + melody, "--"}, Cwd: cwd})
		<-started
		client.Close()
	}()
	sv.s.handle(context.Background(), &missedClose{Conn: server, t: t})
}
