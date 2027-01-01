package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/devicelock"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

type served struct {
	s     *shell
	fd    *fakeDisplay
	opens *int
	conns chan net.Conn
}

func fakeServe(t *testing.T) *served {
	t.Helper()
	s, fd, opens, _, _ := fakeShell(t)
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	path, err := socketPath(true)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := listenSocket(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s.served = true
	s.held = ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}
	sv := &served{s, fd, opens, make(chan net.Conn)}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			sv.conns <- c
		}
	}()
	return sv
}

func (sv *served) call(t *testing.T, ctx context.Context, args ...string) (code int, ok bool, out, errOut string, err error) {
	t.Helper()
	c := commands[slices.IndexFunc(commands, func(c *command) bool { return c.name == args[0] })]
	var o, e bytes.Buffer
	done := make(chan struct{})
	go func() {
		code, ok, err = forward(ctx, c, args[1:], &o, &e, false)
		close(done)
	}()
	for {
		select {
		case conn := <-sv.conns:
			sv.s.handle(context.Background(), conn)
		case <-done:
			return code, ok, o.String(), e.String(), err
		}
	}
}

func TestServeForwards(t *testing.T) {
	sv := fakeServe(t)
	fd, opens := sv.fd, sv.opens
	ctx := context.Background()
	code, ok, out, errOut, err := sv.call(t, ctx, "buzz")
	wrongBuzz := !ok || err != nil || code != 0 || !strings.Contains(out, "Buzzer 0 plays 880 Hz")
	if wrongBuzz {
		t.Fatalf("buzz: code %d, ok %v, err %v\nout %q\nerr %q", code, ok, err, out, errOut)
	}
	code, _, out, _, _ = sv.call(t, ctx, "info", "-json")
	if code != 0 || !strings.Contains(out, `"firmware": "2.27.1"`) {
		t.Fatalf("info: code %d, out %q", code, out)
	}
	wrongCounts := fd.buzzes != 1 || fd.configReads != 1 || *opens != 2
	if wrongCounts {
		t.Fatalf("%d buzzes, %d config reads, %d opens; want 1, 1 and 2", fd.buzzes, fd.configReads, *opens)
	}
}

func TestServeUsageError(t *testing.T) {
	sv := fakeServe(t)
	code, ok, _, errOut, _ := sv.call(t, context.Background(), "buzz", "-tone", "50")
	wrongUsageError := !ok || code != 2 || !strings.Contains(errOut, "error: -tone 50 Hz") || !strings.Contains(errOut, `hint: run "opendisplay help buzz"`) || strings.Contains(errOut, "restart serve")
	if wrongUsageError {
		t.Fatalf("code %d, ok %v, stderr %q; want 2 with the error and the CLI hint, and no restart hint for the same build", code, ok, errOut)
	}
}

func TestServeSaysThatItDoesNotUseTheKeyFile(t *testing.T) {
	sv := fakeServe(t)
	const note = "did not use -key-file"
	if code, _, _, errOut, _ := sv.call(t, context.Background(), "info", "-key-file", "none.key"); code != 0 || !strings.Contains(errOut, note) {
		t.Errorf("code %d, stderr %q; want 0 and %q", code, errOut, note)
	}
	t.Setenv("OPENDISPLAY_KEY_FILE", "none.key")
	if _, _, _, errOut, _ := sv.call(t, context.Background(), "info"); strings.Contains(errOut, note) {
		t.Errorf("stderr %q; want no note for the variable, which a user sets one time for all calls", errOut)
	}
}

func TestServeLocalUsageError(t *testing.T) {
	sv := fakeServe(t)
	fd := sv.fd
	if _, ok, _, _, _ := sv.call(t, context.Background(), "buzz", "-nosuch"); ok {
		t.Fatal("a flag error went to serve")
	}
	if _, ok, _, _, _ := sv.call(t, context.Background(), "buzz", "extra", "-h"); ok {
		t.Fatal("a help request went to serve")
	}
	if fd.buzzes != 0 {
		t.Fatal("the display buzzed")
	}
}

func TestServeRelativePath(t *testing.T) {
	sv := fakeServe(t)
	caller := t.TempDir()
	t.Chdir(caller)
	other := t.TempDir()
	if code, _, _, errOut, _ := sv.call(t, context.Background(), "export-config", "c.json"); code != 0 {
		t.Fatalf("export-config: code %d\n%s", code, errOut)
	}
	t.Chdir(other)
	if _, err := os.Stat(filepath.Join(caller, "c.json")); err != nil {
		t.Fatalf("no file in the folder of the caller: %v", err)
	}
}

func TestServeOtherDisplay(t *testing.T) {
	sv := fakeServe(t)
	fd := sv.fd
	t.Setenv("OPENDISPLAY_DEVICE", "")
	if _, ok, _, _, _ := sv.call(t, context.Background(), "buzz", "-d", "11:22:33:44:55:66"); ok {
		t.Fatal("serve ran a command for another display")
	}
	if _, ok, _, _, _ := sv.call(t, context.Background(), "buzz", "-d", "aa:bb:cc:dd:ee:ff"); !ok {
		t.Fatal("serve refused its own display")
	}
	t.Setenv("OPENDISPLAY_DEVICE", "11:22:33:44:55:66")
	if _, ok, _, _, _ := sv.call(t, context.Background(), "buzz"); ok {
		t.Fatal("serve ran a command for the display in $OPENDISPLAY_DEVICE")
	}
	if fd.buzzes != 1 {
		t.Fatalf("%d buzzes, want 1", fd.buzzes)
	}
}

func TestServeAbsent(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	var o, e bytes.Buffer
	if _, ok, err := forward(context.Background(), buzzCmd, nil, &o, &e, false); ok || err != nil {
		t.Fatalf("ok %v, err %v; want no serve and no error", ok, err)
	}
}

func TestServeCancel(t *testing.T) {
	sv := fakeServe(t)
	fd := sv.fd
	started := make(chan struct{}, 1)
	wait = func(ctx context.Context, _ time.Duration) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	t.Cleanup(func() { wait = sleepCtx })
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	melody := strings.Repeat("A5:100 C6:100 ", 125)
	if _, _, _, _, err := sv.call(t, ctx, "buzz", "-melody", melody); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	wait = sleepCtx
	if code, _, _, errOut, _ := sv.call(t, context.Background(), "buzz"); code != 0 {
		t.Fatalf("serve does not take a command after a cancel: %s", errOut)
	}
	if fd.buzzes != 3 || fd.steps[1] != 0 {
		t.Fatalf("buzzer frames of %v steps, want 3: the melody frame, a stop frame of 0 steps, the beep", fd.steps)
	}
}

func TestServeUploadWaitsForTheMelody(t *testing.T) {
	sv := fakeServe(t)
	p := panel{0, 64, 32}
	raw, err := config.Serialize(p.config())
	if err != nil {
		t.Fatal(err)
	}
	sv.fd.cfg = raw
	var sent time.Time
	sv.fd.onStart = func() { sent = time.Now() }
	img := stripes(t, p, "a.png")
	// Step 1: Play one note through serve.
	start := time.Now()
	if code, _, _, errOut, _ := sv.call(t, context.Background(), "buzz", "-ms", "500"); code != 0 {
		t.Fatalf("buzz: code %d\n%s", code, errOut)
	}
	// Step 2: Upload through serve; the frame must start after the note.
	if code, _, _, errOut, _ := sv.call(t, context.Background(), "upload", img); code != 0 {
		t.Fatalf("upload: code %d\n%s", code, errOut)
	}
	note := payload.BuzzerSingleTone(defaultHz, 500, 1).MaxPlayTime()
	if got := sent.Sub(start); sent.IsZero() || got < note {
		t.Errorf("the upload started %v after the buzz, want %v or more (spec/tla BuzzHeld.cfg)", got, note)
	}
}

func TestListenSocket(t *testing.T) {
	fakeServe(t)
	path, err := socketPath(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := listenSocket(path); err == nil {
		t.Fatal("a second serve took the socket")
	}
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	ln, err = listenSocket(p)
	if err != nil {
		t.Fatalf("stale socket: %v", err)
	}
	ln.Close()
}

func TestServeNeedsTheLockToChangeTheSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	if devicelock.Path() == "" {
		t.Skip("no device lock on this system")
	}
	resetDeviceLock(t)
	path, err := socketPath(true)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	stale, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	serveShell = func(context.Context, *devFlags) (*shell, error) { return nil, errDeviceBusy }
	t.Cleanup(func() { serveShell = connectShell })
	holdInOtherProcess(t, devicelock.Path())
	if err := serveFlags(flag.NewFlagSet("serve", flag.ContinueOnError))(context.Background(), nil, nil); !errors.Is(err, errDeviceBusy) {
		t.Fatalf("got %v, want errDeviceBusy", err)
	}
	if now, err := os.Lstat(path); err != nil || !os.SameFile(now, stale) {
		t.Fatalf("serve changed the socket file with no lock: %v", err)
	}
}

func TestServeSaysThatServeRuns(t *testing.T) {
	fakeServe(t)
	err := serveFlags(flag.NewFlagSet("serve", flag.ContinueOnError))(context.Background(), nil, nil)
	if err == nil || !strings.Contains(err.Error(), "serve already runs") {
		t.Fatalf("got %v, want \"serve already runs\"", err)
	}
}

func TestServeHalfRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, client := net.Pipe()
		defer client.Close()
		go func() { _, _ = client.Write([]byte(`{"Args":`)) }()
		start := time.Now()
		(&shell{}).handle(t.Context(), server)
		if took := time.Since(start); took != requestTimeout {
			t.Errorf("handle waited %v for the rest of the request, want %v", took, requestTimeout)
		}
	})
}

func TestServeKeyFileStaysInStartFolder(t *testing.T) {
	start := t.TempDir()
	t.Chdir(start)
	for _, tc := range []struct{ flag, env, want string }{
		{"k.key", "", filepath.Join(start, "k.key")},
		{"", "e.key", filepath.Join(start, "e.key")},
		{"", "", ""},
	} {
		t.Setenv("OPENDISPLAY_KEY_FILE", tc.env)
		d := &devFlags{keyFile: tc.flag}
		if err := d.pinKeyFile(); err != nil {
			t.Fatal(err)
		}
		if d.keyFile != tc.want {
			t.Errorf("flag %q, env %q: key file %q, want %q", tc.flag, tc.env, d.keyFile, tc.want)
		}
	}
}

func TestServeConnectFailureLetsWaitingCallsFallBack(t *testing.T) {
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("TMPDIR", dir)
	resetDeviceLock(t)
	type result struct {
		ok   bool
		err  error
		lock error
	}
	done := make(chan result, 1)
	noDisplay := errors.New("no display in range")
	serveShell = func(context.Context, *devFlags) (*shell, error) {
		if err := holdDeviceLock(devicelock.Path()); err != nil {
			return nil, err
		}
		go func() {
			var o, e bytes.Buffer
			_, ok, err := forward(context.Background(), buzzCmd, nil, &o, &e, false)
			r := result{ok: ok, err: err}
			if p := devicelock.Path(); p != "" {
				var free func()
				if free, r.lock = devicelock.Try(p); free != nil {
					free()
				}
			}
			done <- r
		}()
		time.Sleep(300 * time.Millisecond)
		return nil, noDisplay
	}
	t.Cleanup(func() { serveShell = connectShell })
	if err := serveFlags(flag.NewFlagSet("serve", flag.ContinueOnError))(context.Background(), nil, nil); !errors.Is(err, noDisplay) {
		t.Fatalf("serve error %v, want the connect error", err)
	}
	select {
	case r := <-done:
		if r.ok || r.err != nil {
			t.Errorf("call that waited for serve: ok %v, err %v; want a fall back to its own link", r.ok, r.err)
		}
		if r.lock != nil {
			t.Errorf("the device lock for the call that falls back: %v", r.lock)
		}
	case <-time.After(slow * 20 * time.Second):
		t.Fatal("the call that waited for serve did not end")
	}
}

func TestServeOnFailsUnlessTheContextEnds(t *testing.T) {
	var e bytes.Buffer
	stderr = &e
	t.Cleanup(func() { stderr = os.Stderr })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (&shell{}).serveOn(ctx, ln); err != nil || !strings.Contains(e.String(), "Stopped.") {
		t.Fatalf("stop by the context: err %v, stderr %q; want no error and Stopped.", err, e.String())
	}
	if err := (&shell{}).serveOn(context.Background(), ln); err == nil {
		t.Fatal("serve ended with no error when Accept failed")
	}
}

func TestServeDropsACallerThatDoesNotRead(t *testing.T) {
	old := writeTimeout
	t.Cleanup(func() { writeTimeout = old })
	writeTimeout = slow * 100 * time.Millisecond
	sv := fakeServe(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"", "other"} {
		server, client := net.Pipe()
		defer client.Close()
		go func() { _ = json.NewEncoder(client).Encode(request{Args: []string{"buzz"}, Cwd: cwd, Target: target}) }()
		done := make(chan struct{})
		go func() {
			sv.s.handle(context.Background(), server)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(slow * 20 * time.Second):
			t.Fatalf("target %q: serve waits for a caller that does not read", target)
		}
	}
	code, ok, _, errOut, err := sv.call(t, context.Background(), "buzz")
	if failed := !ok || err != nil || code != 0; failed {
		t.Fatalf("the next call: code %d, ok %v, err %v\n%s", code, ok, err, errOut)
	}
}
