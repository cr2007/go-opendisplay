//go:build oracle

// Package oracle runs tools/oracle/diff_worker.py (py-opendisplay) for the
// differential tests. Run them with: go test -tags oracle -run Diff ./...
package oracle

import (
	"bufio"
	"encoding/json"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// Worker is one running Python worker.
type Worker struct {
	in  io.WriteCloser
	out *bufio.Reader
}

// Start starts the worker with uv and stops it when the test ends.
func Start(t testing.TB) *Worker {
	t.Helper()
	root, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		if root == filepath.Dir(root) {
			t.Fatal("no go.mod above the test")
		}
		root = filepath.Dir(root)
	}
	// Step 1: list the worker folder, so that the Go test cache sees a change in it.
	if _, err := os.ReadDir(filepath.Join(root, "tools", "oracle")); err != nil {
		t.Fatal(err)
	}
	// Step 2: start the worker.
	cmd := exec.Command("uv", "run", "--frozen", "--project", "tools/oracle", "python", "tools/oracle/diff_worker.py")
	cmd.Dir, cmd.Stderr = root, os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		in.Close()
		cmd.Wait()
	})
	return &Worker{in: in, out: bufio.NewReaderSize(out, 1<<20)}
}

// Call sends req as one JSON line and decodes the reply line into resp.
func (w *Worker) Call(t testing.TB, req, resp any) {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.in.Write(append(b, '\n')); err != nil {
		t.Fatal(err)
	}
	line, err := w.out.ReadBytes('\n')
	if err != nil {
		t.Fatalf("worker: %v", err)
	}
	if err := json.Unmarshal(line, resp); err != nil {
		t.Fatalf("worker reply %.200s: %v", line, err)
	}
}

// Cases returns the case count (ORACLE_N, else n) and a random source
// seeded by ORACLE_SEED, else 1. It logs both, so a failure can be replayed.
func Cases(t testing.TB, n int) (int, *rand.Rand) {
	t.Helper()
	if v, err := strconv.Atoi(os.Getenv("ORACLE_N")); err == nil {
		n = v
	}
	seed, err := strconv.ParseUint(os.Getenv("ORACLE_SEED"), 10, 64)
	if err != nil {
		seed = 1
	}
	t.Logf("ORACLE_SEED=%d ORACLE_N=%d", seed, n)
	return n, rand.New(rand.NewPCG(seed, seed))
}
