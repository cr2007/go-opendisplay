package ble

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestOpenTakesTheDisplayOfTheOnlyKey(t *testing.T) {
	own := filepath.Join(os.Getenv("HOME"), "own.key")
	if os.Getenv("OD_BLE_CHILD") != "" {
		// Step 2: Only the default key ends the 5 s search early.
		for path, early := range map[string]bool{"": true, own: false} {
			start := time.Now()
			d, _, err := Open(t.Context(), "", path)
			took := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			if took < 5*time.Second != early {
				t.Errorf("own key file %v: open after %v, want early %v", path != "", took, early)
			}
			if err := d.Close(); err != nil {
				t.Error(err)
			}
		}
		return
	}
	// Step 1: Save the key of the display as the only default key file, and as an own file.
	t.Setenv("HOME", t.TempDir())
	own = filepath.Join(os.Getenv("HOME"), "own.key")
	s, key := startSim(t), bytes.Repeat([]byte{1}, 16)
	if err := errors.Join(s.Display.SetKey(key), opendisplay.SaveKey(own, key), opendisplay.SaveKey(opendisplay.KeyPath(bluezsim.Address), key)); err != nil {
		t.Fatal(err)
	}
	inChild(t, s.Bus)
}
