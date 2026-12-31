package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestServeStopsRunningCommand(t *testing.T) {
	sv := fakeServe(t)
	started := make(chan struct{}, 1)
	wait = func(ctx context.Context, _ time.Duration) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	t.Cleanup(func() { wait = sleepCtx })
	server, client := net.Pipe()
	defer client.Close()
	var got []byte
	read := make(chan struct{})
	go func() { got, _ = io.ReadAll(client); close(read) }()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sv.s.handle(ctx, server); close(done) }()
	melody := strings.Repeat("A5:100 C6:100 ", 125)
	if err := json.NewEncoder(client).Encode(request{Args: []string{"buzz", "-melody=" + melody, "--"}, Cwd: cwd}); err != nil {
		t.Fatal(err)
	}
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(slow * 20 * time.Second):
		t.Fatal("handle still runs the command after serve was stopped")
	}
	<-read
	if !bytes.Contains(got, []byte("serve stopped before the command ended")) || !bytes.HasSuffix(got, []byte{frameExit, 0, 0, 0, 1, 1}) {
		t.Fatalf("the client got %q, want the reason and exit 1", got)
	}
}

func TestServeSkipsAClientThatLeftTheQueue(t *testing.T) {
	sv := fakeServe(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const n = 5
	for range n {
		c, err := dial()
		if err != nil {
			t.Fatal(err)
		}
		if err := json.NewEncoder(c).Encode(request{Args: []string{"buzz", "--"}, Cwd: cwd}); err != nil {
			t.Fatal(err)
		}
		c.Close()
		sv.s.handle(context.Background(), <-sv.conns)
	}
	if *sv.opens == n {
		t.Fatalf("serve started the command of all %d clients that had left; each one drops the link", n)
	}
	code, ok, _, _, err := sv.call(t, context.Background(), "buzz")
	notServed := code != 0 || !ok || err != nil
	if notServed {
		t.Fatalf("the next client: code %d, ok %v, err %v", code, ok, err)
	}
}
