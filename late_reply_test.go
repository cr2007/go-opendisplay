package opendisplay

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

type lateLink struct {
	*fakeFW
	late []byte
}

// Write sends the late reply of an earlier command, then answers frame. It
// refuses deep sleep: mains powered.
func (l *lateLink) Write(frame []byte, withResponse bool) error {
	if l.late != nil {
		l.reply(l.late)
	}
	if protocol.Code(frame) == protocol.CmdDeepSleep {
		l.reply([]byte{0xFF, 0x53, 0x02, 0x00})
		return nil
	}
	return l.fakeFW.Write(frame, withResponse)
}

// TestLateReplyDoesNotAnswerTheNextCommand checks that a reply counts only for
// the command with its opcode, on each path that sends a command.
func TestLateReplyDoesNotAnswerTheNextCommand(t *testing.T) {
	buzz := payload.BuzzerSingleTone(880, 100, 1)
	msd := append([]byte{0x00, 0x44}, bytes.Repeat([]byte{0x5A}, 16)...)
	calls := []struct {
		name string
		run  func(*testing.T, *Device) error
		want string
	}{
		{"deep sleep", func(_ *testing.T, d *Device) error { return d.DeepSleep(0) }, "mains powered"},
		{"power off", func(_ *testing.T, d *Device) error { return d.PowerOff() }, "no power latch"},
		{"raw", func(t *testing.T, d *Device) error {
			got, err := d.Raw(protocol.Frame(protocol.CmdReadMSD), time.Second)
			if err == nil && !bytes.Equal(got, msd) {
				t.Errorf("raw 0044 gives % x, want the 0044 reply", got)
			}
			return err
		}, ""},
		{"version", func(_ *testing.T, d *Device) error { _, err := d.FirmwareVersion(); return err }, ""},
		{"read msd", func(_ *testing.T, d *Device) error { _, err := d.ReadMSD(); return err }, ""},
		{"read config", func(_ *testing.T, d *Device) error { _, err := d.ReadConfig(); return err }, ""},
		{"write config", func(_ *testing.T, d *Device) error { return d.WriteConfig(make([]byte, 300)) }, ""},
		{"clear config", func(_ *testing.T, d *Device) error { return d.ClearConfig() }, ""},
		{"buzzer", func(_ *testing.T, d *Device) error { return d.Buzzer(0, buzz) }, ""},
		{"stop buzzer", func(_ *testing.T, d *Device) error { return d.StopBuzzer(0) }, ""},
		{"LED stop", func(_ *testing.T, d *Device) error { return d.LEDStop(0) }, ""},
	}
	late := map[string][]byte{
		"another ACK": {0x00, 0x46, 0x00, 0x00}, "a refusal": {0xFF, 0x76, 0x01, 0x00},
		"a gate refusal": {0xFF, 0x76, protocol.GateClaimMode}, "a decrypt failure": {0x00, 0x76, 0xFF}, "one byte": {0x00},
	}
	for name, reply := range late {
		for _, key := range [][]byte{nil, bytes.Repeat([]byte{7}, 16)} {
			if len(reply) < 2 && key != nil {
				continue
			}
			for _, c := range calls {
				t.Run(fmt.Sprintf("%s after %s, key %t", c.name, name, key != nil), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { checkLateReply(t, reply, key, c.run, c.want) })
				})
			}
		}
	}
}

// checkLateReply runs a command on a display that first sends the reply late.
// want is a part of the error, or "" for no error.
func checkLateReply(t *testing.T, late, key []byte, run func(*testing.T, *Device) error, want string) {
	fw := newFakeFW(t)
	fw.key, fw.cfg = key, make([]byte, 300)
	l := &lateLink{fakeFW: fw}
	d, err := Open(l, key)
	if err != nil {
		t.Fatal(err)
	}
	l.late = late
	err = run(t, d)
	wrongEnd := (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want)
	if wrongEnd {
		t.Errorf("error %v, want %q", err, want)
	}
}

// TestOnlyALateReplyIsATimeout checks that a command with no reply of its own
// does not wait longer than its limit.
func TestOnlyALateReplyIsATimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFakeFW(t)
		d := openFake(t, fw)
		l := &lateLink{fakeFW: fw}
		d.t = silentLink{l}
		go func() {
			for range 8 {
				time.Sleep(time.Second)
				fw.notes <- []byte{0x00, 0x42, 0x00, 0x00}
			}
		}()
		start := time.Now()
		_, err := d.Raw(protocol.Frame(protocol.CmdReadMSD), 5*time.Second)
		if took := time.Since(start); !errors.Is(err, ErrTimeout) || took != 5*time.Second {
			t.Errorf("error %v after %v, want ErrTimeout after 5 s", err, took)
		}
		time.Sleep(10 * time.Second)
	})
}

type silentLink struct{ *lateLink }

func (silentLink) Write([]byte, bool) error { return nil }
