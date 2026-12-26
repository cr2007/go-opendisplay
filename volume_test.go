package opendisplay

import (
	"bytes"
	"os"
	"slices"
	"testing"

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
