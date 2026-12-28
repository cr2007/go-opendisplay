package opendisplay

import (
	"bytes"
	"testing"
	"testing/synctest"

	"github.com/cr2007/go-opendisplay/protocol"
)

type lostConfirm struct {
	*fakeFW
	before bool
	twice  bool
	keys   int
}

func (l *lostConfirm) Write(frame []byte, resp bool) error {
	isConfirm := protocol.Code(frame) == cmdSecKey
	if isConfirm {
		l.keys++
	}
	secondLoss := l.twice && l.keys == 2 && !isConfirm
	if secondLoss {
		l.twice = false
		return nil
	}
	if !isConfirm || l.keys != 2 {
		return l.fakeFW.Write(frame, resp)
	}
	if l.before {
		return nil
	}
	n := len(l.notes)
	err := l.fakeFW.Write(frame, resp)
	for len(l.notes) > n {
		<-l.notes
	}
	return err
}

func TestLostRotateConfirmLeavesAWorkingDevice(t *testing.T) {
	for name, c := range map[string]struct{ before, twice bool }{
		"the command got lost":                      {true, false},
		"the reply got lost":                        {false, false},
		"the command and the next message got lost": {true, true},
		"the reply and the next message got lost":   {false, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				old := bytes.Repeat([]byte{7}, 16)
				fw := &lostConfirm{fakeFW: sec2Fake(t, old, secClaimed), before: c.before, twice: c.twice}
				fw.cfg = make([]byte, 50)
				d, err := Open(fw, old)
				if err != nil {
					t.Fatal(err)
				}
				var staged []byte
				err = d.RotateKey(func(k []byte) error { staged = k; return nil })
				rotated := bytes.Equal(fw.sec2.kDev, staged)
				wrongResult := rotated == c.before || (!rotated && err == nil) || (rotated && err != nil && !c.twice)
				if wrongResult {
					t.Errorf("the display took the new key: %v, RotateKey gave %v; want no error only for a rotated key", rotated, err)
				}
				for range 3 {
					if _, err := d.ReadConfig(); err != nil {
						t.Errorf("a command after the rotation: %v", err)
					}
				}
			})
		})
	}
}
