package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
)

// exported writes the config of the fake display as a JSON file.
func exported(t *testing.T) string {
	t.Helper()
	js, err := config.ExportJSON(mono.config())
	path := filepath.Join(t.TempDir(), "config.json")
	if err := errors.Join(err, os.WriteFile(path, js, 0o600)); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheOnlyKeyEndsTheSearchEarly(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		args  []string
		env   string
		other bool
		early bool
	}{
		{"info", []string{"info"}, "", false, true},
		{"info with a second key", []string{"info"}, "", true, false},
		{"info with a key file", []string{"info", "-key-file", "KEY"}, "", false, false},
		{"info with a key file variable", []string{"info"}, "OPENDISPLAY_KEY_FILE=", false, false},
		{"rotate-key", []string{"rotate-key"}, "", false, false},
		{"write-config", []string{"write-config", "-y", "CONFIG"}, "", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, file, key := keyed(t)
			home := t.TempDir()
			keys := filepath.Join(home, ".config", "go-opendisplay", "keys")
			if err := opendisplay.SaveKey(filepath.Join(keys, "AABBCCDDEE01.key"), key); err != nil {
				t.Fatal(err)
			}
			if c.other {
				if err := opendisplay.SaveKey(filepath.Join(keys, "AABBCCDDEE02.key"), key); err != nil {
					t.Fatal(err)
				}
			}
			for i, a := range c.args {
				switch a {
				case "KEY":
					c.args[i] = file
				case "CONFIG":
					c.args[i] = exported(t)
				}
			}
			cmd := cliOn(t, s)(c.args...)
			cmd.Env = append(cmd.Env, "HOME="+home)
			if c.env != "" {
				cmd.Env = append(cmd.Env, c.env+file)
			}
			start := time.Now()
			code, out := output(t, cmd)
			early := time.Since(start) < 5*time.Second
			tooSlowToTell := c.early && slow > 1
			wrongTime := early != c.early && !tooSlowToTell
			if code != 0 || wrongTime {
				t.Errorf("exit %d after %v, want 0 and early %v\n%s", code, time.Since(start), c.early, out)
			}
		})
	}
}
