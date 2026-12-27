package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// TestPrintsStandOnTheirOwnLine checks on a terminal that no print joins the
// text of the status line.
func TestPrintsStandOnTheirOwnLine(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	state, key, img := filepath.Join(dir, "state"), filepath.Join(dir, "k"), stripes(t, mono, "a.png")
	if err := os.WriteFile(state, []byte("PDST junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("30313233343536373839616263646566\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, want string
		key        []byte
		args       []string
	}{
		{name: "volume", want: "Buzzer 0 volume: 50%", args: []string{"volume"}},
		{name: "damaged state", want: "State file", args: []string{"upload", "-dry-run", "-state", state, img}},
		{name: "open key file", want: "warning: other users", key: []byte("0123456789abcdef"), args: []string{"info", "-key-file", key}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, mono.config())
			if c.key != nil {
				if err := s.Display.SetKey(c.key); err != nil {
					t.Fatal(err)
				}
			}
			cmd := cliOn(t, s)(append([]string{c.args[0], "-d", bluezsim.Address}, c.args[1:]...)...)
			term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(200, 60), tuitest.WithEnv(cmd.Env...))
			if _, err := term.WaitExit(slow * 20 * time.Second); err != nil {
				t.Fatal(err)
			}
			if err := term.WaitForText(c.want, 5*time.Second); err != nil {
				t.Fatal(err)
			}
			for line := range strings.Lines(term.Screen().Text()) {
				if strings.Index(line, c.want) > 0 {
					t.Errorf("the terminal shows %q", strings.TrimSpace(line))
				}
			}
		})
	}
}
