package opendisplay

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/imaging"
)

type rotationVectors struct {
	UID    string `json:"uid"`
	SID    string `json:"sid"`
	KNew   string `json:"K_new"`
	Sealed struct {
		KH2D          string `json:"k_h2d"`
		KD2H          string `json:"k_d2h"`
		Rotate        string `json:"ROTATE_request_ctr1"`
		RotateReply   string `json:"ROTATE_reply_ctr1"`
		Confirm       string `json:"ROTATE_CONFIRM_request_ctr2"`
		ConfirmReply  string `json:"ROTATE_CONFIRM_reply_ctr2"`
		UnclaimSealed string `json:"UNCLAIM_request_ctr3"`
	} `json:"sealed"`
}

func loadRotationVectors(t *testing.T) *rotationVectors {
	v := readJSON[struct {
		R rotationVectors `json:"V6_rotation"`
	}](t, "testdata/sec2_vectors.json")
	return &v.R
}

type vecLink struct {
	t       *testing.T
	writes  []string
	replies [][]byte
	n       int
	notes   chan []byte
}

func (l *vecLink) Write(frame []byte, _ bool) error {
	l.t.Helper()
	if l.n >= len(l.writes) {
		return errors.New("vecLink: no more frames expected")
	}
	if got := hex.EncodeToString(frame); got != l.writes[l.n] {
		l.t.Fatalf("write %d: %s, want %s", l.n, got, l.writes[l.n])
	}
	if r := l.replies[l.n]; r != nil {
		l.notes <- r
	}
	l.n++
	return nil
}

func (l *vecLink) Notifications() <-chan []byte { return l.notes }
func (l *vecLink) MaxFrame() int                { return 244 }
func (l *vecLink) Close() error                 { return nil }

func TestUnclaimAnUnclaimedDisplay(t *testing.T) {
	d := &Device{key: make([]byte, 16), sec2: true}
	if err := d.Unclaim(); !errors.Is(err, ErrUnclaimed) {
		t.Fatalf("got %v, want ErrUnclaimed", err)
	}
	if err := d.RotateKey(nil); !errors.Is(err, ErrUnclaimed) {
		t.Fatalf("rotate: got %v, want ErrUnclaimed", err)
	}
}

func rotationDevice(t *testing.T, v *rotationVectors, l *vecLink) *Device {
	t.Helper()
	s, err := newSec2Session(unhex(t, v.Sealed.KH2D), unhex(t, v.Sealed.KD2H), 0)
	if err != nil {
		t.Fatal(err)
	}
	s.sid, s.uid = unhex(t, v.SID), unhex(t, v.UID)
	l.notes = make(chan []byte, 8)
	return &Device{t: l, sess: s, sec2: true, key: bytes.Repeat([]byte{1}, 16)}
}

func TestSec2RotateVectors(t *testing.T) {
	v := loadRotationVectors(t)
	l := &vecLink{t: t, writes: []string{v.Sealed.Rotate, v.Sealed.Confirm}, replies: [][]byte{unhex(t, v.Sealed.RotateReply), unhex(t, v.Sealed.ConfirmReply)}}
	d := rotationDevice(t, v, l)
	var saved []byte
	err := d.RotateKey(func(k []byte) error {
		if l.n != 1 {
			t.Fatalf("key staged after %d frames, want 1 (after ROTATE, before ROTATE_CONFIRM)", l.n)
		}
		saved = k
		return nil
	})
	if hex.EncodeToString(saved) != v.KNew {
		t.Fatalf("saved %x, want %s", saved, v.KNew)
	}
	if err == nil || !d.Encrypted() {
		t.Fatalf("got %v, encrypted %v; want the new session to fail and the old one to stay", err, d.Encrypted())
	}
}

func TestSec2UnclaimVector(t *testing.T) {
	v := loadRotationVectors(t)
	dev, _ := newSec2Session(unhex(t, v.Sealed.KH2D), unhex(t, v.Sealed.KD2H), 0)
	reply := binary.LittleEndian.AppendUint32([]byte{sec2SealedD2H}, 3)
	reply = append(reply, dev.d2h.Seal(sec2Nonce('D', 3), []byte{0x00, 0x57, 0x03}, []byte{sec2Version, sec2SealedD2H})...)
	l := &vecLink{t: t, writes: []string{v.Sealed.UnclaimSealed}, replies: [][]byte{reply}}
	d := rotationDevice(t, v, l)
	d.sess.(*sec2Session).send, d.sess.(*sec2Session).recv = 2, 2
	err := d.Unclaim()
	notUnclaimed := err != nil || d.Encrypted() || l.n != 1
	if notUnclaimed {
		t.Fatalf("unclaim: %v, encrypted %v", err, d.Encrypted())
	}
}

func TestSec2RotateFake(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	var saved []byte
	if err := d.RotateKey(func(k []byte) error { saved = k; return nil }); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	keyNotInUse := !bytes.Equal(saved, fw.sec2.kDev) || bytes.Equal(saved, key) || !d.Encrypted()
	if keyNotInUse {
		t.Fatal("the new key is not in use")
	}
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestSec2RotateSaveFails(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RotateKey(func([]byte) error { return os.ErrPermission }); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("got %v", err)
	}
	if !bytes.Equal(fw.sec2.kDev, key) || !d.Encrypted() {
		t.Fatal("the display took the new key, or the session ended")
	}
	if _, err := d.FirmwareVersion(); err != nil {
		t.Fatalf("the old session no longer works: %v", err)
	}
	old := d.sess
	d.timeout = time.Nanosecond
	if _, err := d.FirmwareVersion(); err != nil || d.sess == old {
		t.Fatalf("after the failed rotation the device did not renew its session: %v", err)
	}
}

func TestSec2RotateConfirmRefused(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	uid := fw.sec2.uid
	err = d.RotateKey(func([]byte) error { fw.sec2.uid = make([]byte, 8); return nil })
	fw.sec2.uid = uid
	if se, ok := errors.AsType[*Sec2Error](err); !ok || se.Sub != keyRotateConfirm {
		t.Fatalf("got %v, want the refusal of ROTATE_CONFIRM", err)
	}
	if _, err := d.FirmwareVersion(); err != nil || !bytes.Equal(d.key, key) {
		t.Fatalf("the display keeps the old key, but the device does not: %v", err)
	}
}

func TestSec2RotateShortKey(t *testing.T) {
	v := loadRotationVectors(t)
	dev, _ := newSec2Session(unhex(t, v.Sealed.KH2D), unhex(t, v.Sealed.KD2H), 0)
	reply := binary.LittleEndian.AppendUint32([]byte{sec2SealedD2H}, 1)
	reply = append(reply, dev.d2h.Seal(sec2Nonce('D', 1), []byte{0x00, 0x57, keyRotate, 1, 2, 3}, []byte{sec2Version, sec2SealedD2H})...)
	d := rotationDevice(t, v, &vecLink{t: t, writes: []string{v.Sealed.Rotate}, replies: [][]byte{reply}})
	if err := d.RotateKey(func(k []byte) error { t.Errorf("saved %x", k); return nil }); err == nil {
		t.Fatal("a key of 3 bytes was taken")
	}
}

func TestSec2UnclaimFake(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	err = d.Unclaim()
	notUnclaimed := err != nil || fw.sec2.state != 0 || d.Encrypted()
	if notUnclaimed {
		t.Fatalf("unclaim: %v, state %d", err, fw.sec2.state)
	}
}

// TestKeyCommandNeedsItsOwnReply checks that a key command does not end well at a
// short reply, at the reply of another key command, or at a wrong status.
func TestKeyCommandNeedsItsOwnReply(t *testing.T) {
	key, body := bytes.Repeat([]byte{7}, 16), make([]byte, 16)
	for sub, run := range map[byte]func(*Device) error{
		keyUnclaim: (*Device).Unclaim,
		keyRotate: func(d *Device) error {
			return d.RotateKey(func([]byte) error { t.Error("a wrong reply gave a key to save"); return nil })
		},
	} {
		for _, l := range []*wrongReply{
			{data: []byte{}},
			{data: append([]byte{keyRotateConfirm}, body...)},
			{status: 0x01, data: append([]byte{sub}, body...)},
		} {
			l.fakeFW = sec2Fake(t, key, secClaimed)
			reply := l.data
			l.data = nil
			d, err := Open(l, key)
			if err != nil {
				t.Fatal(err)
			}
			l.data = reply
			if err := run(d); err == nil || !d.Encrypted() {
				t.Errorf("command %d, status %d, reply % x: error %v, session %v; want an error and the session", sub, l.status, reply, err, d.Encrypted())
			}
		}
	}
}

func TestNoSealedCommandAfterALostUnclaimReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key := bytes.Repeat([]byte{7}, 16)
		fw := &lossyFW{fakeFW: sec2Fake(t, key, secClaimed), lose: cmdSecKey}
		d, err := Open(fw, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Unclaim(); !errors.Is(err, ErrTimeout) {
			t.Fatalf("unclaim with a lost reply: %v, want ErrTimeout", err)
		}
		if err := d.WriteConfig([]byte{1, 2, 3}); err == nil || fw.saves != 0 {
			t.Fatalf("the next config write: %v, %d saves; want an error and no save: the unclaimed display reads a sealed frame as plain bytes", err, fw.saves)
		}
	})
}

func TestSec2KeyNeedsSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{7}, 16)
	d, err := Open(fw, fw.key)
	if err != nil {
		t.Fatal(err)
	}
	secKeySent := d.Unclaim() == nil || d.RotateKey(func([]byte) error { return nil }) == nil || fw.writes != 2
	if secKeySent {
		t.Fatalf("SEC_KEY went to a 2.x display (%d writes)", fw.writes)
	}
}

func TestSec2RotateNoRenewBeforeConfirm(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	var saved []byte
	save := func(k []byte) error { saved, d.timeout = k, time.Nanosecond; return nil }
	if err := d.RotateKey(save); err != nil {
		t.Fatalf("rotate with the session at its end: %v", err)
	}
	if !bytes.Equal(saved, fw.sec2.kDev) {
		t.Fatal("the display did not take the new key")
	}
}

type noAuthLink struct {
	*fakeFW
	fail   bool
	frames [][]byte
}

func (l *noAuthLink) Write(frame []byte, withResponse bool) error {
	l.frames = append(l.frames, bytes.Clone(frame))
	if l.fail && frame[1] == byte(cmdSecAuth) {
		return errors.New("noAuthLink: SEC_AUTH write failed")
	}
	return l.fakeFW.Write(frame, withResponse)
}

func TestSec2RotateAuthFailsNoPlaintext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		key := bytes.Repeat([]byte{7}, 16)
		fw := sec2Fake(t, key, secClaimed)
		l := &noAuthLink{fakeFW: fw}
		d, err := Open(l, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.RotateKey(func([]byte) error { l.fail = true; return nil }); err == nil {
			t.Fatal("rotate: no error although SEC_AUTH failed")
		}
		if !d.Encrypted() || d.Unclaimed() {
			t.Errorf("encrypted %v, unclaimed %v; want true, false", d.Encrypted(), d.Unclaimed())
		}
		l.frames = nil
		if _, err := d.FirmwareVersion(); err == nil {
			t.Error("a command went out with no new session")
		}
		if err := d.RotateKey(func([]byte) error { return nil }); err == nil {
			t.Error("a rotation went on with no new session")
		}
		secret := []byte("wifi-password-123")
		err = d.expectACKReasons(append([]byte{0x00, 0x41}, secret...), 0x0041, time.Second, nil)
		if err == nil {
			t.Error("config write: no error with no new session")
		}
		for _, f := range l.frames {
			if bytes.Contains(f, secret) || !sec2PlainSet(f[1]) {
				t.Fatalf("frame % x went out with no new session", f)
			}
		}
		l.fail = false
		if _, err := d.FirmwareVersion(); err != nil || !d.Encrypted() {
			t.Fatalf("after the link heals: %v; want a session with the new key", err)
		}
	})
}
