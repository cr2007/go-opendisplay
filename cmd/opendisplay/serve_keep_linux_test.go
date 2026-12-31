package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func init() {
	if d, err := time.ParseDuration(os.Getenv("OD_KEEP")); err == nil {
		keepAlive = d
	}
}

func TestServeStopsWhileTheKeepHangs(t *testing.T) {
	t.Parallel()
	// Step 1: Hold the first write on the idle link.
	s := bluezsim.Start(t, mono.config())
	serving, held, release := make(chan struct{}), make(chan struct{}, 9), make(chan struct{})
	defer close(release)
	s.Hook(func(_ uint32, method string) *dbus.Error {
		select {
		case <-serving:
			if method == "WriteValue" {
				held <- struct{}{}
				<-release
			}
		default:
		}
		return nil
	})
	srv := cliOn(t, s)("serve", "-d", bluezsim.Address)
	srv.Env = append(srv.Env, "OD_KEEP=50ms")
	pipe, err := srv.StderrPipe()
	if err := errors.Join(err, srv.Start()); err != nil {
		t.Fatal(err)
	}
	kill := time.AfterFunc(slow*30*time.Second, func() { _ = srv.Process.Kill() })
	defer kill.Stop()
	out := bufio.NewReader(pipe)
	for line := ""; !strings.HasPrefix(line, "Serving"); {
		if line, err = out.ReadString('\n'); err != nil {
			t.Fatal(err)
		}
	}
	close(serving)
	<-held
	// Step 2: A stop must not wait for that write.
	start := time.Now()
	if err := srv.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(out)
	err = srv.Wait()
	badStop := err != nil || time.Since(start) > slow*8*time.Second || !strings.Contains(string(rest), "Stopped.")
	if badStop {
		t.Errorf("serve ended with %v after %v, want no error at once\n%s", err, time.Since(start), rest)
	}
}
