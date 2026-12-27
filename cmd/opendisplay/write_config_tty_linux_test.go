package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Gaurav-Gosain/tuitest"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestWriteConfigAsksFirst(t *testing.T) {
	js, err := config.ExportJSON(mono.config())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(file, js, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		answer, want string
		code         int
		connects     bool
	}{
		{"n", "not confirmed, nothing written", 1, false},
		{"", "not confirmed, nothing written", 1, false},
		{"y", "Config written.", 0, true},
	} {
		t.Run("answer "+c.answer, func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, mono.config())
			connected := make(chan bool, 1)
			s.Log(func(_ uint32, event string) {
				if event == "connect" {
					select {
					case connected <- true:
					default:
					}
				}
			})
			cmd := cliOn(t, s)("write-config", "-d", bluezsim.Address, file)
			term := tuitest.StartT(t, cmd.Args, tuitest.WithSize(120, 20), tuitest.WithEnv(cmd.Env...))
			if err := term.WaitForText("[y/N]", slow*20*time.Second); err != nil {
				t.Fatal(err)
			}
			if err := term.SendKeys(c.answer, tuitest.Enter); err != nil {
				t.Fatal(err)
			}
			code, err := term.WaitExit(slow * 20 * time.Second)
			if err != nil || code != c.code {
				t.Fatalf("exit %d, %v; want %d\n%s", code, err, c.code, term.Screen().Text())
			}
			if err := term.WaitForText(c.want, 5*time.Second); err != nil {
				t.Error(err)
			}
			if got := len(connected) > 0; got != c.connects {
				t.Errorf("connected %v, want %v", got, c.connects)
			}
		})
	}
}
