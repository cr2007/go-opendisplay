//go:build unix

package main

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestForwardToALostServeGivesAClearError checks the error of a call that serve
// never took: a socket that closes with no frame means that nothing started.
func TestForwardToALostServeGivesAClearError(t *testing.T) {
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	l, err := net.Listen("unix", filepath.Join(dir, "opendisplay.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	for try := range 300 {
		_, forwarded, err := forward(context.Background(), buzzCmd, nil, io.Discard, io.Discard, false)
		clearText := err != nil && strings.Contains(err.Error(), "serve closed the link before the command started")
		if !forwarded || !clearText {
			t.Fatalf("try %d: forwarded %t, error %v; want that nothing started", try, forwarded, err)
		}
	}
}
