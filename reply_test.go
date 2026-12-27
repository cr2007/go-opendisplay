package opendisplay

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/protocol"
)

type lateReply struct {
	*fakeFW
	late []byte
}

func (l *lateReply) Write(frame []byte, noResponse bool) error {
	if l.late == nil {
		return l.fakeFW.Write(frame, noResponse)
	}
	l.reply(l.late)
	return nil
}

// TestErrorsHideReplyData checks that no error text shows the data of a late
// reply: it can hold a config part or a new key.
func TestErrorsHideReplyData(t *testing.T) {
	secret := bytes.Repeat([]byte{0xC7}, 16)
	image := Frame{Data: panel()}
	calls := map[string]func(d *Device) error{
		"write config": func(d *Device) error { return d.WriteConfig(make([]byte, 300)) },
		"clear config": func(d *Device) error { return d.ClearConfig() },
		"read msd":     func(d *Device) error { _, err := d.ReadMSD(); return err },
		"rotate key":   func(d *Device) error { return d.RotateKey(func([]byte) error { return nil }) },
		"upload":       func(d *Device) error { return d.Send(image, UploadOptions{}) },
	}
	key := bytes.Repeat([]byte{7}, 16)
	for name, call := range calls {
		for _, header := range [][]byte{{0x00, 0x40, 1, 0}, {0x00, byte(cmdSecKey), 9}} {
			l := &lateReply{fakeFW: sec2Fake(t, key, secClaimed)}
			d, err := Open(l, key)
			if err != nil {
				t.Fatal(err)
			}
			l.late = append(bytes.Clone(header), secret...)
			if err := call(d); err == nil || strings.Contains(err.Error(), fmt.Sprintf("% x", secret[:2])) {
				t.Errorf("%s after a late 0x%04x: error %v; want an error with no reply data", name, protocol.Code(l.late), err)
			}
		}
	}
}
