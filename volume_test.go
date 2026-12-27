package opendisplay

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/protocol"
)

// buzzerConfig gives the golden full config, which has one buzzer.
func buzzerConfig(t *testing.T) *config.Config {
	t.Helper()
	b, err := os.ReadFile("config/testdata/full.input.bin")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(b, false)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSetBuzzerVolume(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	c := buzzerConfig(t)
	want := *c
	want.Buzzers = slices.Clone(c.Buzzers)
	want.Buzzers[0].DutyPercent = 10
	raw, err := config.Serialize(&want)
	if err != nil {
		t.Fatal(err)
	}
	first, rest := protocol.ConfigWrite(raw)
	if err := d.SetBuzzerVolume(c, 10); err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(fw.cfgFrames, append([][]byte{first}, rest...), bytes.Equal) {
		t.Fatal("the written config is not the config with volume 10")
	}
	if fw.reboots != 1 || c.Buzzers[0].DutyPercent != 10 {
		t.Fatalf("%d reboots, c volume %d; want 1 and 10", fw.reboots, c.Buzzers[0].DutyPercent)
	}
}

func TestSetBuzzerVolumeRefuses(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	c := buzzerConfig(t)
	old := c.Buzzers[0].DutyPercent
	for _, p := range []int{-1, 0, MaxBuzzerVolume + 1} {
		if err := d.SetBuzzerVolume(c, p); err == nil {
			t.Fatalf("volume %d accepted", p)
		}
	}
	if err := d.SetBuzzerVolume(&config.Config{}, 10); err == nil {
		t.Fatal("a config with no buzzer accepted")
	}
	changed := c.Buzzers[0].DutyPercent != old || len(fw.cfgFrames) != 0 || fw.reboots != 0
	if changed {
		t.Fatal("a refused call changed the config or the display")
	}
}

func TestCommandAfterConfigWriteOpensNewSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{7}, 16)
	d := openFake(t, fw)
	if err := d.SetBuzzerVolume(buzzerConfig(t), 10); err != nil || fw.reboots != 1 {
		t.Fatalf("volume on an encrypted 2.x display: %v, %d reboots; want a new session, then 1 reboot", err, fw.reboots)
	}
	d = openFake(t, fw)
	if err := d.WriteConfig(make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadMSD(); err != nil {
		t.Fatalf("read after a config write: %v; want a new session, then the reply", err)
	}
}

type lostSaveACK struct{ *fakeFW }

func (l lostSaveACK) Write(frame []byte, withResponse bool) error {
	saves, n := l.saves, len(l.notes)
	err := l.fakeFW.Write(frame, withResponse)
	for l.saves > saves && len(l.notes) > n {
		<-l.notes
	}
	return err
}

func TestRebootAfterALostConfigReply(t *testing.T) {
	key := bytes.Repeat([]byte{4}, 16)
	for name, c := range map[string]struct {
		fw   func(t *testing.T) *fakeFW
		size int
	}{
		"2.x session, one frame": {func(t *testing.T) *fakeFW { fw := newFakeFW(t); fw.key = key; return fw }, 10},
		"2.x session, chunks":    {func(t *testing.T) *fakeFW { fw := newFakeFW(t); fw.key = key; return fw }, 300},
		"2.x plaintext":          {newFakeFW, 300},
		"SEC2":                   {func(t *testing.T) *fakeFW { fw := sec2Fake(t, key, secClaimed); fw.key = key; return fw }, 300},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := c.fw(t)
				d, err := Open(lostSaveACK{fw}, fw.key)
				if err != nil {
					t.Fatal(err)
				}
				before := d.sess
				if err := d.WriteConfig(make([]byte, c.size)); !errors.Is(err, ErrTimeout) || fw.saves != 1 {
					t.Fatalf("write: %v, %d saves; want ErrTimeout and 1 save", err, fw.saves)
				}
				if err := d.Reboot(); err != nil || fw.reboots != 1 {
					t.Errorf("reboot: %v, %d restarts; want 1 restart", err, fw.reboots)
				}
				if kept := d.sess == before; kept != (d.sess == nil || d.sec2) {
					t.Errorf("session kept: %v; want a new one only for 2.x", kept)
				}
			})
		})
	}
}

func TestLostSec2SessionInAConfigWriteStaysLost(t *testing.T) {
	key := bytes.Repeat([]byte{4}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	fw.sec2.sess = nil
	if err := d.WriteConfig(make([]byte, 300)); !errors.Is(err, ErrSessionLost) {
		t.Fatalf("write: %v, want ErrSessionLost", err)
	}
	if err := d.Reboot(); err != nil || fw.reboots != 1 {
		t.Errorf("reboot: %v, %d restarts; want a new session, then 1 restart", err, fw.reboots)
	}
}

func TestTooLargeConfigWriteKeepsTheSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	d := openFake(t, fw)
	d.t = &smallLink{fakeFW: fw, max: 100}
	if err := d.WriteConfig(make([]byte, 300)); err == nil || d.lost {
		t.Fatalf("write on a small link: %v, session lost %v; want an error and the session kept: no frame went out", err, d.lost)
	}
}

func TestConfigWriteKeepsASec2Session(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	d, err := Open(sec2Fake(t, key, secClaimed), key)
	if err != nil {
		t.Fatal(err)
	}
	old := d.sess
	if err := d.WriteConfig(make([]byte, 10)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadMSD(); err != nil || d.sess != old {
		t.Fatalf("read after a config write: %v, new session %v; want the reply in the old session", err, d.sess != old)
	}
}
