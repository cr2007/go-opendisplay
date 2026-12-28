package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cr2007/go-opendisplay/devicelock"
)

// resetDeviceLock frees the lock of this process when the test ends. Call it
// after t.TempDir, so the lock file closes before the folder goes (Windows).
func resetDeviceLock(t *testing.T) {
	t.Cleanup(freeDeviceLock)
}

// TestHelperHoldsDeviceLock is the helper process of holdInOtherProcess.
func TestHelperHoldsDeviceLock(t *testing.T) {
	p := os.Getenv("OD_LOCK_HELPER")
	if p == "" {
		t.Skip("helper only")
	}
	rel, err := devicelock.Try(p)
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	os.Stdout.WriteString("held\n")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func holdInOtherProcess(t *testing.T, p string) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldsDeviceLock$")
	cmd.Env = append(os.Environ(), "OD_LOCK_HELPER="+p)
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
	t.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	if line, _ := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("the helper did not take the lock: %q", line)
	}
}

func TestHoldDeviceLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "device.lock")
	resetDeviceLock(t)
	if err := holdDeviceLock(p); err != nil {
		t.Fatal(err)
	}
	if err := holdDeviceLock(p); err != nil {
		t.Fatalf("a second open in the same process: %v", err)
	}
	if deviceLock.release == nil {
		t.Fatal("the CLI did not keep the lock")
	}
}

func TestHoldDeviceLockRefusesBusy(t *testing.T) {
	p := filepath.Join(t.TempDir(), "device.lock")
	resetDeviceLock(t)
	holdInOtherProcess(t, p)
	if err := holdDeviceLock(p); !errors.Is(err, errDeviceBusy) {
		t.Fatalf("got %v, want errDeviceBusy", err)
	}
}

// TestHelperOpensUnderParent is the child of TestHoldDeviceLockHeldByParent.
func TestHelperOpensUnderParent(t *testing.T) {
	p := os.Getenv("OD_LOCK_CHILD")
	if p == "" {
		t.Skip("helper only")
	}
	if err := holdDeviceLock(p); err != nil {
		t.Fatal(err)
	}
}

func TestHoldDeviceLockHeldByParent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	p := filepath.Join(t.TempDir(), "device.lock")
	holdInOtherProcess(t, p)
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperOpensUnderParent$")
	cmd.Env = append(os.Environ(), "OD_LOCK_CHILD="+p)
	cmd.ExtraFiles = []*os.File{os.Stdin}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("a lock file that a parent has open (flock(1) with fd 3 replaced): %v\n%s", err, out)
	}
}

func TestHoldDeviceLockGoesOnWithNoFolder(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	resetDeviceLock(t)
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := holdDeviceLock(filepath.Join(file, "device.lock")); err != nil {
		t.Fatalf("a lock file that cannot be made stopped the command: %v", err)
	}
}

func TestHoldDeviceLockInAnOpenFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs file modes that hold for this user")
	}
	dir := t.TempDir()
	resetDeviceLock(t)
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(dir, "foreign.lock")
	if err := os.WriteFile(foreign, nil, 0); err != nil {
		t.Fatal(err)
	}
	if err := holdDeviceLock(foreign); err != nil || deviceLock.release != nil {
		t.Errorf("a lock file that this user cannot open: %v, held %t; want no lock and no error", err, deviceLock.release != nil)
	}
	p := filepath.Join(dir, "device.lock")
	holdInOtherProcess(t, p)
	if err := holdDeviceLock(p); !errors.Is(err, errDeviceBusy) {
		t.Errorf("a program holds the lock in a folder open to all: %v, want errDeviceBusy", err)
	}
}

func TestFindRefusesBusyBeforeTheScan(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	p := devicelock.Path()
	if p == "" {
		t.Skip("no device lock on this system")
	}
	resetDeviceLock(t)
	holdInOtherProcess(t, p)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (&devFlags{}).find(ctx); !errors.Is(err, errDeviceBusy) {
		t.Fatalf("got %v, want errDeviceBusy", err)
	}
}
