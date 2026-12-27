package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// keyed gives a fake BlueZ with a claimed display, and the file of its key. The
// test fails when a command ends and leaves its link open.
func keyed(t *testing.T) (s *bluezsim.Sim, file string, key []byte) {
	t.Helper()
	s, file, key = bluezsim.Start(t, mono.config()), filepath.Join(t.TempDir(), "display.key"), bytes.Repeat([]byte{1}, 16)
	if err := errors.Join(s.Display.SetKey(key), opendisplay.SaveKey(file, key)); err != nil {
		t.Fatal(err)
	}
	var open atomic.Int32
	s.Log(func(_ uint32, what string) {
		switch what {
		case "connect":
			open.Add(1)
		case "disconnect":
			open.Add(-1)
		}
	})
	t.Cleanup(func() {
		if n := open.Load(); n != 0 {
			t.Errorf("%d links are open after the last command", n)
		}
	})
	return s, file, key
}

func TestRotateKeepsEachKeyOnDisk(t *testing.T) {
	t.Parallel()
	s, file, _ := keyed(t)
	rotate := func() (int, string) {
		return output(t, cliOn(t, s)("rotate-key", "-d", bluezsim.Address, "-key-file", file))
	}
	// Step 1: with no place for the old key, the new key stays as FILE.new.
	blocker := filepath.Join(file+".old", "x")
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out := rotate()
	staged, _ := opendisplay.LoadKey(file+".new", "")
	kept := code == 1 && staged != nil && strings.Contains(out, "with .new added") && !strings.Contains(out, "Key rotated.")
	if !kept {
		t.Fatalf("exit %d, staged key %v; want 1, the key and its place\n%s", code, staged != nil, out)
	}
	if err := errors.Join(os.Remove(blocker), os.Remove(file+".old")); err != nil {
		t.Fatal(err)
	}
	// Step 2: the next rotation opens with the staged key and keeps it as FILE.old.
	code, out = rotate()
	now, _ := opendisplay.LoadKey(file, "")
	old, _ := opendisplay.LoadKey(file+".old", "")
	d, err := opendisplay.Open(s.Display.Connect(), now)
	rotated := code == 0 && strings.Contains(out, "Key rotated.") && err == nil && d.Encrypted() && bytes.Equal(old, staged)
	if !rotated {
		t.Fatalf("exit %d, open with the key file %v, FILE.old holds the key before %v\n%s", code, err, bytes.Equal(old, staged), out)
	}
}

func TestAnUnclaimedDisplayKeepsTheKeyFile(t *testing.T) {
	t.Parallel()
	s, file, key := keyed(t)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"unclaim", "-y"}, 0, "Unclaimed."},
		{[]string{"unclaim", "-y"}, 1, "already reports that it is unclaimed"},
		{[]string{"rotate-key"}, 1, "is unclaimed, so the key is not in use"},
	} {
		code, out := output(t, cliOn(t, s)(append(c.args, "-d", bluezsim.Address, "-key-file", file)...))
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q: exit %d, want %d and %q\n%s", c.args, code, c.code, c.want, out)
		}
		if _, err := opendisplay.Open(s.Display.Connect(), key); !errors.Is(err, opendisplay.ErrUnclaimed) {
			t.Errorf("the display after unclaim: %v, want ErrUnclaimed", err)
		}
		if got, _ := opendisplay.LoadKey(file, ""); !bytes.Equal(got, key) {
			t.Error("the key file of the user is gone")
		}
	}
}

// configFile writes c to a JSON file and gives its path.
func configFile(t *testing.T, c *config.Config) string {
	t.Helper()
	js, err := config.ExportJSON(c)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(file, js, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestKeyCommandsStopBeforeAChange(t *testing.T) {
	t.Parallel()
	s, _, key := keyed(t)
	c := mono.config()
	good := configFile(t, c)
	c.Security = &config.SecurityConfig{EncryptionEnabled: 1}
	zeroKey := configFile(t, c)
	for _, c := range []struct {
		args []string
		home string
		code int
		want string
	}{
		{[]string{"claim", "-code"}, "", 1, "no key file"},
		{[]string{"rotate-key"}, "", 1, "no key file"},
		{[]string{"unclaim"}, t.TempDir(), 2, "pass -y"},
		{[]string{"claim", "-code"}, t.TempDir(), 1, "already claimed"},
		{[]string{"write-config", "-y", zeroKey}, t.TempDir(), 1, "all-zero key"},
		{[]string{"write-config", "-y", good}, t.TempDir(), 1, "needs its key"},
	} {
		cmd := cliOn(t, s)(append([]string{c.args[0], "-d", bluezsim.Address}, c.args[1:]...)...)
		cmd.Env = append(cmd.Env, "HOME="+c.home)
		if code, out := output(t, cmd); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%q, home %q: exit %d, want %d and %q\n%s", c.args, c.home, code, c.code, c.want, out)
		}
	}
	if _, err := opendisplay.Open(s.Display.Connect(), key); err != nil {
		t.Errorf("the display lost its key: %v", err)
	}
}

// askedOn runs cmd on a terminal until it shows question.
func askedOn(t *testing.T, cmd *exec.Cmd, question string) *tuitest.Terminal {
	t.Helper()
	term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(120, 20), tuitest.WithEnv(cmd.Env...))
	if err := term.WaitForText(question, slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	return term
}

func TestUnclaimAsksFirst(t *testing.T) {
	t.Parallel()
	s, file, key := keyed(t)
	for _, c := range []struct {
		answer, want string
		code         int
		claimed      bool
	}{{"n", "not confirmed, the display keeps its key", 1, true}, {"y", "Unclaimed.", 0, false}} {
		term := askedOn(t, cliOn(t, s)("unclaim", "-d", bluezsim.Address, "-key-file", file), "[y/N]")
		if err := term.SendKeys(c.answer, tuitest.Enter); err != nil {
			t.Fatal(err)
		}
		if code, err := term.WaitExit(slow * 20 * time.Second); err != nil || code != c.code {
			t.Fatalf("answer %s: exit %d, %v; want %d\n%s", c.answer, code, err, c.code, term.Screen().Text())
		}
		if err := term.WaitForText(c.want, 5*time.Second); err != nil {
			t.Error(err)
		}
		if _, err := opendisplay.Open(s.Display.Connect(), key); (err == nil) != c.claimed {
			t.Errorf("answer %s: open with the key gives %v, want a claimed display: %v", c.answer, err, c.claimed)
		}
	}
}

func TestClaimAsksForTheCodeAndTheButton(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	const acceptPending = 0x10
	s.Display.ClaimMode(acceptPending)
	file := filepath.Join(t.TempDir(), "display.key")
	term := askedOn(t, cliOn(t, s)("claim", "-d", bluezsim.Address, "-key-file", file), "Type the 6-digit code")
	if err := term.SendKeys(s.Display.ClaimCode(), tuitest.Enter); err != nil {
		t.Fatal(err)
	}
	if err := term.WaitForText("Hold the button on the display", slow*20*time.Second); err != nil {
		t.Fatal(err)
	}
	s.Display.ClaimMode(0)
	if code, err := term.WaitExit(slow * 20 * time.Second); err != nil || code != 1 {
		t.Errorf("exit %d, %v; want 1, because the display left the claim\n%s", code, err, term.Screen().Text())
	}
}
