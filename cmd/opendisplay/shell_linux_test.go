package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// waitFor waits until out holds want.
func waitFor(t *testing.T, out *lockedBuffer, want string) {
	t.Helper()
	for deadline := time.Now().Add(slow * 20 * time.Second); !strings.Contains(out.String(), want); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in:\n%s", want, out.String())
		}
	}
}

func TestShellReadsTheConfigAgainAfterAReconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("scans for 5 s")
	}
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	cmd, out := cliOn(t, s)("shell", "-d", bluezsim.Address), &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = out, out
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	// Step 1: read the volume.
	_, _ = io.WriteString(in, "volume\n")
	waitFor(t, out, "volume: 50%")
	// Step 2: another client, with its own lock folder, writes a new volume and drops the link.
	if code, got := output(t, cliOn(t, s)("volume", "-set", "10", "-d", bluezsim.Address)); code != 0 {
		t.Fatalf("volume -set: exit %d\n%s", code, got)
	}
	// Step 3: the shell connects again after it sees the drop, and reads the new volume.
	for deadline := time.Now().Add(slow * 20 * time.Second); !strings.Contains(out.String(), "volume: 10%"); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no new volume in:\n%s", out.String())
		}
		_, _ = io.WriteString(in, "volume\n")
	}
}
