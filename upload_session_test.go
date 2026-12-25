package opendisplay

import (
	"bytes"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
)

type expiringLink struct {
	*fakeFW
	life, perByte     time.Duration
	seen              *fwsim.SEC2Session
	start             time.Time
	hellos, midRenews int
	inTransfer        bool
}

// Write delays the frame, ends an old session and runs the frame on the fake.
func (l *expiringLink) Write(f []byte, r bool) error {
	time.Sleep(time.Duration(len(f)) * l.perByte)
	if time.Since(l.start) > l.life {
		l.sec2.sess = nil
	}
	switch protocol.Code(f) {
	case protocol.CmdDirectWriteStart, protocol.CmdPipeWriteStart:
		l.inTransfer = true
	case protocol.CmdDirectWriteEnd, protocol.CmdPipeWriteEnd:
		l.inTransfer = false
	case cmdSecAuth:
		firstHello := f[2] == 0x01 && f[3]&0x7F == 0
		if !firstHello {
			break
		}
		l.hellos++
		if l.inTransfer {
			l.midRenews++
		}
	}
	err := l.fakeFW.Write(f, r)
	if l.sec2.sess != l.seen {
		l.seen, l.start = l.sec2.sess, time.Now()
	}
	return err
}

// openExpiring opens a session on a new expiringLink.
func openExpiring(t *testing.T, pipe bool, life, perByte time.Duration) (*Device, *expiringLink) {
	key := bytes.Repeat([]byte{7}, 16)
	l := &expiringLink{fakeFW: sec2Fake(t, key, secClaimed), life: life}
	l.pipe = pipe
	d, err := Open(l, key)
	if err != nil {
		t.Fatal(err)
	}
	l.perByte = perByte
	return d, l
}

var uploadPaths = []struct {
	name string
	pipe bool
}{{"direct write", false}, {"pipe", true}}

func TestUploadRenewsWhenTheSendOutlastsTheSession(t *testing.T) {
	for _, c := range uploadPaths {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, l := openExpiring(t, c.pipe, time.Minute, 625*time.Microsecond)
				d.SetSessionTimeout(time.Minute)
				time.Sleep(29 * time.Second)
				if err := d.Send(Frame{Data: panel()}, UploadOptions{Pipe: c.pipe}); err != nil {
					t.Fatal(err)
				}
				if l.hellos != 2 || l.midRenews != 0 {
					t.Fatalf("%d HELLOs, %d inside the transfer; want 2 and 0", l.hellos, l.midRenews)
				}
			})
		})
	}
}

func TestUploadWithTheDefaultLifeSendsNoExtraHello(t *testing.T) {
	for _, c := range uploadPaths {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, l := openExpiring(t, c.pipe, time.Hour, time.Millisecond)
				for range 2 {
					if err := d.Send(Frame{Data: panel()}, UploadOptions{Pipe: c.pipe}); err != nil {
						t.Fatal(err)
					}
				}
				if l.hellos != 1 {
					t.Fatalf("%d HELLOs, want only the one of Open", l.hellos)
				}
			})
		})
	}
}

func TestUploadUsesTheRateOfTheLastSend(t *testing.T) {
	for _, c := range uploadPaths {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				d, l := openExpiring(t, c.pipe, 10*time.Minute, 6250*time.Microsecond)
				d.SetSessionTimeout(10 * time.Minute)
				for i := range 2 {
					if err := d.Send(Frame{Data: panel()}, UploadOptions{Pipe: c.pipe}); err != nil {
						t.Fatalf("send %d: %v", i+1, err)
					}
					l.inTransfer = false
				}
				if l.hellos != 2 || l.midRenews != 0 {
					t.Fatalf("%d HELLOs, %d inside the transfer; want 2 and 0", l.hellos, l.midRenews)
				}
			})
		})
	}
}

func TestNoteRateCountsFromTheMinimum(t *testing.T) {
	var d Device
	d.noteRate(rateMinBytes-1, time.Now().Add(-time.Second))
	if d.byteTime != 0 {
		t.Errorf("a transfer of %d bytes set the rate to %v, want no rate", rateMinBytes-1, d.byteTime)
	}
	d.noteRate(rateMinBytes, time.Now().Add(-time.Second))
	if d.byteTime == 0 {
		t.Errorf("a transfer of %d bytes did not set the rate", rateMinBytes)
	}
}
