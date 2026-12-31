package opendisplay

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
)

type nackLink struct {
	op    uint16
	tail  []byte
	notes chan []byte
}

func (l *nackLink) Notifications() <-chan []byte { return l.notes }
func (l *nackLink) MaxFrame() int                { return protocol.DefaultMaxFrame }
func (l *nackLink) Close() error                 { return nil }

func (l *nackLink) Write(frame []byte, _ bool) error {
	op := protocol.Code(frame)
	if l.op == op {
		l.notes <- append([]byte{protocol.StatusNACK, byte(op)}, l.tail...)
	} else {
		l.notes <- []byte{0, byte(op)}
	}
	return nil
}

// nackDevice gives a device whose display answers op with the NACK tail, and any other
// command with its ACK.
func nackDevice(op uint16, tail ...byte) *Device {
	return &Device{t: &nackLink{op: op, tail: tail, notes: make(chan []byte, 64)}}
}

func TestRefusalIsTyped(t *testing.T) {
	for _, reasons := range []map[byte]string{nil, ledReasons, ledStopReasons, buzzerReasons} {
		for c := range byte(9) {
			if err := nackErr(protocol.CmdBuzzer, c, reasons); !errors.Is(err, ErrRefused) {
				t.Errorf("code %d: %v does not match ErrRefused", c, err)
			}
		}
	}
	raw := Frame{Data: make([]byte, 100)}
	pipe := UploadOptions{Pipe: true}
	tone := payload.BuzzerSingleTone(880, 100, 1)
	for _, c := range []struct {
		name, text string
		dev        *Device
		call       func(d *Device) error
	}{
		{"buzzer", "buzzer command refused: this display has no buzzer", nackDevice(protocol.CmdBuzzer, 7, 0), func(d *Device) error { return d.Buzzer(0, tone) }},
		{"config write", "config write refused by device (0x04)", nackDevice(protocol.CmdConfigWrite, 4, 0), func(d *Device) error {
			return d.expectConfigACK(protocol.Frame(protocol.CmdConfigWrite), protocol.CmdConfigWrite)
		}},
		{"config read", "config read refused (NACK 0x04)", nackDevice(protocol.CmdConfigRead, 4, 0), func(d *Device) error { _, err := d.readConfigOnce(); return err }},
		{"no config", ErrNoConfig.Error(), nackDevice(protocol.CmdConfigRead, 0, 0), func(d *Device) error { _, err := d.readConfigOnce(); return err }},
		{"direct START", "direct write START refused: ff 70 01", nackDevice(protocol.CmdDirectWriteStart, 1, 0), func(d *Device) error { return d.Send(raw, UploadOptions{}) }},
		{"direct DATA", "direct write DATA: unexpected reply ff 71 01", nackDevice(protocol.CmdDirectWriteData, 1, 0), func(d *Device) error { return d.Send(raw, UploadOptions{}) }},
		{"direct END", "direct write END: unexpected reply ff 72 01", nackDevice(protocol.CmdDirectWriteEnd, 1, 0), func(d *Device) error { return d.Send(raw, UploadOptions{}) }},
		{"pipe size", "pipe START refused: 100 bytes are not the frame size of the display", nackDevice(protocol.CmdPipeWriteStart, protocol.PipeStartNACKSize, 0), func(d *Device) error { return d.Send(raw, pipe) }},
		{"panel busy", ErrPanelBusy.Error(), nackDevice(protocol.CmdDirectWriteStart, protocol.StartNACKPanelBusy, 0), func(d *Device) error { return d.Send(raw, UploadOptions{}) }},
		{"migration", ErrNeedsMigration.Error(), nackDevice(protocol.CmdPipeWriteStart, protocol.StartNACKNeedsMigration, 0), func(d *Device) error { return d.Send(raw, pipe) }},
		{"read msd", "read msd: unexpected reply ff 44", nackDevice(protocol.CmdReadMSD), func(d *Device) error { _, err := d.ReadMSD(); return err }},
		{"read ident", "read ident refused: ff 46", nackDevice(protocol.CmdReadIdent), func(d *Device) error { _, err := d.ReadIdent(); return err }},
		{"firmware version", "read firmware version refused: ff 43", nackDevice(protocol.CmdFirmwareVersion), func(d *Device) error { _, err := d.FirmwareVersion(); return err }},
		{"claim mode", "command 0x0077: " + ErrClaimMode.Error(), nackDevice(protocol.CmdBuzzer, protocol.GateClaimMode), func(d *Device) error { return d.Buzzer(0, tone) }},
	} {
		err := c.call(c.dev)
		if !errors.Is(err, ErrRefused) || err.Error() != c.text {
			t.Errorf("%s: %v (refused %v), want %q", c.name, err, errors.Is(err, ErrRefused), c.text)
		}
	}
}

func TestPipeRefusalIsTyped(t *testing.T) {
	for _, c := range []struct {
		reply []byte
		text  string
	}{
		{[]byte{protocol.StatusNACK, 0x81, 3, 0, 0, 0, 0, 0}, "pipe: data NACK 0x03 (fatal)"},
	} {
		if _, err := (&pipeSender{}).receive(c.reply); !errors.Is(err, ErrRefused) || err.Error() != c.text {
			t.Errorf("% x: %v, want a refusal %q", c.reply, err, c.text)
		}
	}
	for _, reply := range [][]byte{{protocol.StatusNACK, 0x82}, {protocol.StatusNACK, 0x81, 3, 0, 0, 0, 0, 0}} {
		l := &nackLink{op: 0xFFFF, notes: make(chan []byte, 4)}
		l.notes <- reply
		if err := (&Device{t: l}).pipeEnd(Frame{}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "NACK") {
			t.Errorf("END with % x: %v, want a refusal", reply, err)
		}
	}
}

func TestOtherErrorsAreNoRefusal(t *testing.T) {
	silent := &Device{t: &nackLink{notes: make(chan []byte)}}
	_, timeout := silent.read(1)
	gone := make(chan []byte)
	close(gone)
	_, lost := (&Device{t: &nackLink{notes: gone}}).read(1)
	odd := nackDevice(0xFFFF)
	for _, err := range []error{
		timeout, lost, fmt.Errorf("x: %w", ErrSessionLost), ErrAuthRequired, ErrIntegrity, ErrRefreshTimeout, ErrUnclaimed, &Sec2Error{},
		odd.expectACKReasons(protocol.Frame(protocol.CmdBuzzer), protocol.CmdLEDActivate, 1, nil),
	} {
		if err == nil || errors.Is(err, ErrRefused) {
			t.Errorf("%v matches ErrRefused, or is nil", err)
		}
	}
	if errors.Is(ErrRefused, ErrPanelBusy) || !errors.Is(ErrPanelBusy, ErrPanelBusy) {
		t.Error("ErrPanelBusy and ErrRefused do not stay apart")
	}
}
