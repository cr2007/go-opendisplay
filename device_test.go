package opendisplay

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

func TestFailedRenewKeepsSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	d := openFake(t, fw)
	d.SetSessionTimeout(time.Minute)
	d.sess.(*session).started = time.Now().Add(-time.Hour)
	fw.authFails = 1
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err == nil {
		t.Fatal("upload succeeded although the renew failed")
	}
	if !d.Encrypted() {
		t.Fatal("failed renew dropped the session")
	}
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.plain != 0 {
		t.Fatalf("%d commands went out in plaintext", fw.plain)
	}
}

func TestSealCounterIsUniqueAcrossGoroutines(t *testing.T) {
	s, err := newSession(bytes.Repeat([]byte{1}, 16), make([]byte, 16), make([]byte, 16), []byte{0, 0, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 500 {
				s.seal([]byte{0x00, 0x71, 1})
			}
		})
	}
	wg.Wait()
	if s.counter != 2000 {
		t.Fatalf("counter %d, want 2000: nonces repeated", s.counter)
	}
}

func TestDirectWritePanelBusyDoesNotRetry(t *testing.T) {
	fw := newFakeFW(t)
	fw.startNACK = []byte{0xFF, 0x70, 0x09, 0x00}
	d := openFake(t, fw)
	data := panel()
	err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{})
	if !errors.Is(err, ErrPanelBusy) {
		t.Fatalf("got %v, want ErrPanelBusy", err)
	}
	if fw.directStarts != 1 {
		t.Fatalf("START sent %d times, want 1", fw.directStarts)
	}
}

func TestPipeIgnoresACKForUnsentFrames(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	forged := []byte{0x00, 0x81, 40, 0xFF, 0xFF, 0xFF, 0xFF}
	fw.drop = func(idx, attempt int) bool {
		if idx == 0 && attempt == 1 {
			fw.notes <- forged
		}
		return attempt == 1 && idx >= 32 && idx <= 40
	}
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestRebootOnDroppedLinkSucceeds(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	fw.dropLink = true
	if err := d.Reboot(); err != nil {
		t.Fatalf("reboot on a dropped link: %v", err)
	}
}

func TestDeepSleepRejectsLongTimer(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	for _, s := range []int{70000, -1} {
		if err := d.DeepSleep(s); err == nil {
			t.Fatalf("%d s accepted", s)
		}
	}
	if fw.writes != 0 {
		t.Fatalf("%d frames sent", fw.writes)
	}
}

func TestSealedPayloadLimit(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{5}, 16)
	d := openFake(t, fw)
	before := fw.writes
	if _, err := d.Raw(append([]byte{0x00, 0x71}, make([]byte, 256)...), time.Second); err == nil {
		t.Fatal("256-byte payload accepted in a session")
	}
	if fw.writes != before {
		t.Fatal("the frame was sent")
	}
}

func TestClosedLinkReturnsDisconnected(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	close(fw.notes)
	if err := d.Reboot(); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("Reboot: %v, want ErrDisconnected", err)
	}
	if _, err := d.FirmwareVersion(); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("FirmwareVersion: %v, want ErrDisconnected", err)
	}
	if fw.writes != 0 {
		t.Fatalf("%d frames sent on a closed link", fw.writes)
	}
}

func TestDropDuringWriteReturnsDisconnected(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	fw.dropLink = true
	if _, err := d.FirmwareVersion(); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("FirmwareVersion: %v, want ErrDisconnected", err)
	}
}

func TestStrayChallengeIsSkipped(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{6}, 16)
	d := openFake(t, fw)
	fw.strayChallenge = true
	if _, err := d.FirmwareVersion(); err != nil {
		t.Fatalf("FirmwareVersion after a stray challenge: %v", err)
	}
}

func TestReadConfigSetsSessionTimeout(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	raw, err := config.Serialize(&config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}, Security: &config.SecurityConfig{SessionTimeoutSeconds: 600}})
	if err != nil {
		t.Fatal(err)
	}
	fw.cfg = raw
	d := openFake(t, fw)
	if _, err := d.ReadConfig(); err != nil {
		t.Fatal(err)
	}
	if d.timeout != 10*time.Minute {
		t.Fatalf("session timeout %v, want 10m", d.timeout)
	}
}

func TestConfigReadsAndParses(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	want := &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
		Security: &config.SecurityConfig{SessionTimeoutSeconds: 600}, Buzzers: []config.PassiveBuzzer{{DutyPercent: 30}}}
	raw, err := config.Serialize(want)
	if err != nil {
		t.Fatal(err)
	}
	fw.cfg = raw
	d := openFake(t, fw)
	c, err := d.Config()
	wrongConfig := err != nil || len(c.Buzzers) != 1 || c.Buzzers[0].DutyPercent != 30 || d.timeout != 10*time.Minute
	if wrongConfig {
		t.Fatalf("config %+v, error %v, session timeout %v; want one buzzer at 30%% and 10m", c, err, d.timeout)
	}
	fw.cfg = []byte{1, 2}
	if _, err := d.Config(); err == nil {
		t.Fatal("a config that does not parse gave no error")
	}
}

func TestFireAndForgetRenewsAndSeesLostSession(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	old := d.sess
	d.sess.(*sec2Session).started = time.Now().Add(-2 * time.Hour)
	err = d.Reboot()
	notRenewed := err != nil || d.sess == old || fw.reboots != 1
	if notRenewed {
		t.Fatalf("reboot on an old session: %v, renewed %v, reboots %d; want a renew, then the reboot", err, d.sess != old, fw.reboots)
	}
	if d, err = Open(fw, key); err != nil {
		t.Fatal(err)
	}
	fw.sec2.sess = nil
	if err := d.DeepSleep(60); !errors.Is(err, ErrSessionLost) {
		t.Fatalf("deep sleep after the display dropped the session: %v; want ErrSessionLost", err)
	}
}

func TestWriteRefusesFrameAboveLinkMax(t *testing.T) {
	cfg, err := payload.BuzzerMelody(strings.Repeat("A5:50 ", 120), payload.DefaultMelodyOptions())
	if err != nil {
		t.Fatal(err)
	}
	fw := newFakeFW(t)
	d := openFake(t, fw)
	sent := d.BytesSent()
	if err := d.Buzzer(0, cfg); err == nil || d.BytesSent() != sent {
		t.Fatalf("120-step melody: error %v, %d bytes sent; want a refusal before the write", err, d.BytesSent()-sent)
	}
}

func TestOpenKeepsOwnKeyCopy(t *testing.T) {
	key := bytes.Repeat([]byte{4}, 16)
	fw := newFakeFW(t)
	fw.key = bytes.Clone(key)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	clear(key)
	d.SetSessionTimeout(time.Minute)
	d.sess.(*session).started = time.Now().Add(-time.Hour)
	if _, err := d.FirmwareVersion(); err != nil {
		t.Fatalf("renew after the caller cleared its key: %v", err)
	}
}

func TestAuthStatusErrorIsNotIntegrity(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	fw.authError = true
	_, err := Open(fw, fw.key)
	var ae *protocol.AuthError
	wrongError := !errors.As(err, &ae) || ae.Status != protocol.AuthGeneric || errors.Is(err, ErrIntegrity)
	if wrongError {
		t.Fatalf("open: %v; want the AuthError with status 0xff and not ErrIntegrity", err)
	}
	if strings.Contains(err.Error(), "decrypt") || strings.Contains(err.Error(), "0xff") {
		t.Fatalf("open: %q; want a text that says what the display refused", err)
	}
}

func TestDeviceNACKsHaveReasons(t *testing.T) {
	led := payload.LedFlashConfig{Mode: 1, Brightness: 8, GroupRepeats: 1}
	buzz := payload.BuzzerActivateConfig{Patterns: []payload.BuzzerPattern{{Steps: []payload.BuzzerStep{{FrequencyIndex: 10, DurationUnits: 5}}}}, OuterRepeats: 1}
	for _, c := range []struct {
		name string
		code byte
		run  func(*Device) error
		want string
	}{
		{"LED", 0x02, func(d *Device) error { return d.LED(0, led) }, "no LED"},
		{"LED stop", 0x02, func(d *Device) error { return d.LEDStop(0) }, "another LED"},
		{"buzzer", 0x03, func(d *Device) error { return d.Buzzer(0, buzz) }, "no drive pin"},
		{"buzzer on BG22", 0x07, func(d *Device) error { return d.Buzzer(0, buzz) }, "no buzzer"},
		{"unknown code", 0x42, func(d *Device) error { return d.Buzzer(0, buzz) }, "refused (0x42)"},
	} {
		fw := newFakeFW(t)
		fw.deviceNACK = c.code
		if err := c.run(openFake(t, fw)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want a text with %q", c.name, err, c.want)
		}
	}
}

func TestUploadRenewsAShortSessionEarly(t *testing.T) {
	for _, c := range []struct {
		name  string
		age   time.Duration
		renew bool
	}{{"new session", 0, false}, {"half of one minute used", 40 * time.Second, true}} {
		fw := newFakeFW(t)
		fw.key = bytes.Repeat([]byte{4}, 16)
		d := openFake(t, fw)
		d.SetSessionTimeout(time.Minute)
		old := d.sess
		d.sess.(*session).started = time.Now().Add(-c.age)
		if _, err := d.FirmwareVersion(); err != nil || d.sess != old {
			t.Fatalf("%s: a version read renewed the session: %v", c.name, err)
		}
		if err := d.Send(Frame{Data: panel()}, UploadOptions{}); err != nil {
			t.Fatal(err)
		}
		if renewed := d.sess != old; renewed != c.renew {
			t.Errorf("%s: renewed %v, want %v", c.name, renewed, c.renew)
		}
	}
}

func TestDeviceReadMSDClearConfigPowerOff(t *testing.T) {
	d := openFake(t, newFakeFW(t))
	if msd, err := d.ReadMSD(); err != nil || !bytes.Equal(msd, bytes.Repeat([]byte{0x5A}, 16)) {
		t.Fatalf("ReadMSD: % x, %v; want the 16 data bytes", msd, err)
	}
	if err := d.ClearConfig(); err != nil {
		t.Fatalf("ClearConfig: %v", err)
	}
	if err := d.PowerOff(); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("PowerOff on a board with no latch: %v; want the not-supported reason", err)
	}
}

type lossyFW struct {
	*fakeFW
	lose uint16
}

// Write passes frame on. The first reply to the opcode lose gets lost.
func (l *lossyFW) Write(frame []byte, withResponse bool) error {
	err := l.fakeFW.Write(frame, withResponse)
	if protocol.Code(frame) == l.lose {
		l.lose = 0
		<-l.notes
	}
	return err
}

func TestNoSealedCommandAfterTheConfigDropsTheKey(t *testing.T) {
	plain, err := config.Serialize(&config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}})
	if err != nil {
		t.Fatal(err)
	}
	clearConfig := func(d *Device) error { return d.ClearConfig() }
	writePlain := func(d *Device) error { return d.WriteConfig(plain) }
	for _, c := range []struct {
		name  string
		drop  func(*Device) error
		lose  uint16
		saves int
	}{
		{"clear", clearConfig, 0, 0},
		{"clear, reply lost", clearConfig, protocol.CmdConfigClear, 0},
		{"write with no key", writePlain, 0, 1},
		{"write with no key, reply lost", writePlain, protocol.CmdConfigWrite, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := &lossyFW{fakeFW: newFakeFW(t), lose: c.lose}
				fw.key = bytes.Repeat([]byte{4}, 16)
				d, err := Open(fw, fw.key)
				if err != nil {
					t.Fatal(err)
				}
				if err := c.drop(d); (err != nil) != (c.lose != 0) {
					t.Fatal(err)
				}
				err = d.WriteConfig([]byte{1, 2, 3})
				var ae *protocol.AuthError
				refused := errors.As(err, &ae) && ae.Status == protocol.AuthNotConfig
				if !refused || fw.saves != c.saves {
					t.Errorf("the next config write: %v, %d saves; want the not-configured refusal and %d saves: the display now reads a sealed frame as plain bytes", err, fw.saves, c.saves)
				}
			})
		})
	}
}

func TestRenewOnUnclaimedDisplayFails(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	fw.sec2.state = 0
	d.sess.(*sec2Session).started = time.Now().Add(-2 * time.Hour)
	_, err = d.FirmwareVersion()
	wrongRenew := err == nil || !strings.Contains(err.Error(), "no longer claimed") || !d.Encrypted()
	if wrongRenew {
		t.Fatalf("renew on a display that is no longer claimed: %v, encrypted %v; want the error and the old session", err, d.Encrypted())
	}
}

func TestCommandRenewsASessionAtNinetyPercent(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	d := openFake(t, fw)
	d.SetSessionTimeout(time.Minute)
	old := d.sess
	d.sess.(*session).started = time.Now().Add(-57 * time.Second)
	if _, err := d.FirmwareVersion(); err != nil || d.sess == old {
		t.Fatalf("a version read at 57 s of a 1 min session: %v, renewed %v; want a renew", err, d.sess != old)
	}
}
