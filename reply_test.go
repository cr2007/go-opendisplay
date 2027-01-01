package opendisplay

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

type wrongReply struct {
	*fakeFW
	status byte
	data   []byte
}

// Write answers each command after the open with status, the opcode of the
// command, and data.
func (l *wrongReply) Write(frame []byte, noResponse bool) error {
	if l.data == nil {
		return l.fakeFW.Write(frame, noResponse)
	}
	l.reply(append([]byte{l.status, frame[1]}, l.data...))
	return nil
}

// TestErrorsHideReplyData checks that no error text shows the data of a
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
		l := &wrongReply{fakeFW: sec2Fake(t, key, secClaimed)}
		d, err := Open(l, key)
		if err != nil {
			t.Fatal(err)
		}
		l.status, l.data = 0x01, secret
		if err := call(d); err == nil || strings.Contains(err.Error(), fmt.Sprintf("% x", secret[:2])) {
			t.Errorf("%s: error %v; want an error with no reply data", name, err)
		}
	}
}
