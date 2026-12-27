package opendisplay

import (
	"bytes"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/config"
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
	other := func(f [][]byte) [][]byte {
		return append(f[:2:2], append(bytes.Clone(f[1][:4]), 9, 9), f[2], f[3], f[4])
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
			return other(f)
		}, 2, nil, time.Second},
		{"lost, then other data: the first error", func(read int, f [][]byte) [][]byte {
			if read == 1 {
				return lose(1)(read, f)
			}
			return other(f)
		}, 3, ErrTimeout, 7 * time.Second},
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

func TestWriteConfigRefusesABigConfig(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	if err := d.WriteConfig(make([]byte, 1<<16+300)); err == nil || len(fw.cfgFrames) > 0 {
		t.Errorf("error %v after %d frames, want a refusal before the first frame: the size field has 16 bits", err, len(fw.cfgFrames))
	}
	if err := d.WriteConfig(make([]byte, config.MaxConfigSize)); err != nil {
		t.Errorf("a config of the maximum size: %v", err)
	}
}

func TestWriteConfigSetsTheNewSessionTime(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	d := openFake(t, fw)
	raw, err := config.Serialize(&config.Config{
		System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
		Security: &config.SecurityConfig{EncryptionEnabled: 1, EncryptionKey: config.EncryptionKey(fw.key), SessionTimeoutSeconds: 60},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.WriteConfig(raw); err != nil || d.timeout != time.Minute {
		t.Errorf("error %v and a session time of %v, want the 60 s of the new config", err, d.timeout)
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

func TestReadConfigDoesNotRepeatARefusedRead(t *testing.T) {
	fw := newFakeFW(t)
	fw.cfg = []byte{1, 2, 3}
	fw.cfgLink = func(int, [][]byte) [][]byte { return [][]byte{{0xFF, 0x40, 3, 0}} }
	if _, err := openFake(t, fw).ReadConfig(); err == nil || fw.cfgReads != 1 {
		t.Fatalf("error %v after %d reads, want the refusal after 1", err, fw.cfgReads)
	}
}

func TestReadConfigDropsLatePartsBeforeTheNextRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFakeFW(t)
		fw.cfg = bytes.Repeat([]byte{1, 2, 3, 4, 5}, 80)
		fw.cfgLink = func(read int, f [][]byte) [][]byte {
			if read == 1 {
				bad := append(bytes.Clone(f[1][:4]), 9, 9)
				for _, late := range []time.Duration{200, 300} {
					time.AfterFunc(late*time.Millisecond, func() { fw.notes <- bad })
				}
				return append(f[:2:2], bad)
			}
			time.AfterFunc(400*time.Millisecond, func() {
				for _, c := range f {
					fw.notes <- c
				}
			})
			return nil
		}
		got, err := openFake(t, fw).ReadConfig()
		wrongRead := err != nil || !bytes.Equal(got, fw.cfg) || fw.cfgReads != 2
		if wrongRead {
			t.Fatalf("error %v after %d reads, %d bytes; want the config after 2 reads", err, fw.cfgReads, len(got))
		}
	})
}

func TestSec2SessionKeepsItsTimeAfterAConfigWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key := bytes.Repeat([]byte{7}, 16)
		fw := sec2Fake(t, key, secClaimed)
		d, err := Open(fw, key)
		if err != nil {
			t.Fatal(err)
		}
		life := d.sess.lifetime()
		raw, err := config.Serialize(&config.Config{
			System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
			Security: &config.SecurityConfig{EncryptionEnabled: 1, SessionTimeoutSeconds: uint16(2 * life / time.Second)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.WriteConfig(raw); err != nil {
			t.Fatal(err)
		}
		time.Sleep(life + time.Second)
		fw.sec2.sess = nil
		if _, err := d.ReadConfig(); err != nil {
			t.Errorf("a read after the life of the session: %v; want a new session first", err)
		}
	})
}
