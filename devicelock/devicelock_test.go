package devicelock

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTryMakesFolder(t *testing.T) {
	rel, err := Try(filepath.Join(t.TempDir(), "a", "b.lock"))
	if err != nil {
		t.Fatal(err)
	}
	rel()
}

func TestPath(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux only")
	}
	t.Setenv("XDG_RUNTIME_DIR", "/r")
	if got := Path(); got != "/r/opendisplay-device.lock" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if got, want := Path(), fmt.Sprintf("/run/user/%d/opendisplay-device.lock", os.Getuid()); got != want {
		t.Fatalf("no XDG_RUNTIME_DIR: got %q, want %q", got, want)
	}
}

func TestReleaseTwice(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	rel, err := Try(p)
	if err != nil {
		t.Fatal(err)
	}
	rel()
	rel2, err := Try(p)
	if err != nil {
		t.Fatal(err)
	}
	rel()
	if _, err := Try(p); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second release of the first lock freed the new one: %v", err)
	}
	rel2()
}

// TestHelperHoldsLock is the helper process of TestTryAcrossProcesses.
func TestHelperHoldsLock(t *testing.T) {
	p := os.Getenv("DEVICELOCK_HELPER")
	if p == "" {
		t.Skip("helper only")
	}
	rel, err := Try(p)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestTryAcrossProcesses(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsLock$")
	cmd.Env = append(os.Environ(), "DEVICELOCK_HELPER="+p)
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
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		in.Close()
		_ = cmd.Wait()
		t.Fatalf("the helper did not take the lock: %q", line)
	}
	if _, err := Try(p); !errors.Is(err, ErrBusy) {
		t.Errorf("while held: want ErrBusy, got %v", err)
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	rel, err := Try(p)
	if err != nil {
		t.Fatalf("after the helper ended: %v", err)
	}
	rel()
}
