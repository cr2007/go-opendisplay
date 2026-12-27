package opendisplay

import (
	"bytes"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/protocol"
)

func TestReadConfigAfterLostPart(t *testing.T) {
	cfg := bytes.Repeat([]byte{1, 2, 3, 4, 5}, 80)
	lose := func(n int) func(int, [][]byte) [][]byte {
		return func(read int, f [][]byte) [][]byte {
			if read > n {
				return f
			}
			return append(f[:1:1], f[2:]...)
		}
	}
	for _, c := range []struct {
		name  string
		link  func(int, [][]byte) [][]byte
		reads int
		err   error
		limit time.Duration
	}{
		{"nothing lost", nil, 1, nil, 0},
		{"a part twice", func(_ int, f [][]byte) [][]byte { return append(f[:2:2], f[1:]...) }, 1, nil, 0},
		{"a part of an older read first", func(_ int, f [][]byte) [][]byte { return append(f[4:5:5], f...) }, 1, nil, 0},
		{"lost once", lose(1), 2, nil, 6 * time.Second},
		{"lost twice", lose(2), 3, nil, 12 * time.Second},
		{"lost each time", lose(9), 3, ErrTimeout, 17 * time.Second},
		{"no answer", func(int, [][]byte) [][]byte { return nil }, 1, ErrTimeout, 5 * time.Second},
		{"no config", func(int, [][]byte) [][]byte { return [][]byte{{0xFF, 0x40, 0, 0}} }, 1, ErrNoConfig, 0},
		{"another part with the same number", func(read int, f [][]byte) [][]byte {
			if read > 1 {
				return f
			}
			return append(f[:2:2], append(bytes.Clone(f[1][:4]), 9, 9), f[2], f[3], f[4])
		}, 2, nil, time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFakeFW(t)
				fw.cfg, fw.cfgLink = cfg, c.link
				d := openFake(t, fw)
				start := time.Now()
				got, err := d.ReadConfig()
				took := time.Since(start)
				wrongEnd := !errors.Is(err, c.err) || fw.cfgReads != c.reads || took > c.limit
				if wrongEnd {
					t.Fatalf("error %v after %d reads and %v, want %v after %d reads and %v at most", err, fw.cfgReads, took, c.err, c.reads, c.limit)
				}
				if c.err == nil && !bytes.Equal(got, cfg) {
					t.Fatalf("%d bytes, want the %d bytes of the display", len(got), len(cfg))
				}
				if _, err := d.FirmwareVersion(); c.err == nil && err != nil {
					t.Fatalf("the command after the read: %v", err)
				}
			})
		})
	}
}

// TestReadConfigEndsOnRepeats checks that a display that sends one part
// without end does not hold the read.
func TestReadConfigEndsOnRepeats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFakeFW(t)
		fw.cfg = make([]byte, 400)
		fw.cfgLink = func(_ int, f [][]byte) [][]byte { return f[:1] }
		d := openFake(t, fw)
		part := protocol.Frame(protocol.CmdConfigRead, []byte{0, 0, 0x90, 1}, make([]byte, 94))
		stop := make(chan struct{})
		go func() {
			for {
				select {
				case <-stop:
					return
				case <-time.After(time.Second):
					fw.reply(part)
				}
			}
		}()
		start := time.Now()
		got := make(chan error, 1)
		go func() { _, err := d.ReadConfig(); got <- err }()
		select {
		case err := <-got:
			if !errors.Is(err, ErrTimeout) {
				t.Errorf("error %v after %v, want ErrTimeout", err, time.Since(start))
			}
		case <-time.After(5 * time.Minute):
			t.Error("the read still runs after 5 minutes")
			close(fw.notes)
			<-got
			fw.notes = make(chan []byte, 4096)
		}
		close(stop)
	})
}
