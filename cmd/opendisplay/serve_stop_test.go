package main

import (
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
	go io.Copy(io.Discard, client)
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
	case <-time.After(5 * time.Second):
		t.Fatal("handle still runs the command after serve was stopped")
	}
}
