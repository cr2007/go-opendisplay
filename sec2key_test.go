package opendisplay

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
)

// rotationVectors is V6_rotation of testdata/sec2_vectors.json.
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
	t.Helper()
	b, err := os.ReadFile("testdata/sec2_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		R rotationVectors `json:"V6_rotation"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return &v.R
}

// vecLink is a Transport that checks each write against the next expected
// frame and then delivers the reply queued for it.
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
func (l *vecLink) MaxFrame() int                { return 20 }
func (l *vecLink) Close() error                 { return nil }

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

// ROTATE and ROTATE_CONFIRM go out byte for byte. The new key is staged after
// ROTATE and before ROTATE_CONFIRM, as in py-opendisplay.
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
	if err == nil || d.Encrypted() { // the scripted link has no SEC2 handshake
		t.Fatalf("got %v, encrypted %v; want the new session to fail here", err, d.Encrypted())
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
	if err := d.Unclaim(); err != nil || d.Encrypted() || l.n != 1 {
		t.Fatalf("unclaim: %v, encrypted %v", err, d.Encrypted())
	}
}

// After a rotation the client opens a session with the new key and uploads.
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
	if !bytes.Equal(saved, fw.sec2.kDev) || bytes.Equal(saved, key) || !d.Encrypted() {
		t.Fatal("the new key is not in use")
	}
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

// A key that cannot be saved stops the rotation before a new session.
// The new key is staged before ROTATE_CONFIRM. A failed save sends no
// ROTATE_CONFIRM: the display keeps the old key and the session stays.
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
}

func TestSec2UnclaimFake(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Unclaim(); err != nil || fw.sec2.state != 0 || d.Encrypted() {
		t.Fatalf("unclaim: %v, state %d", err, fw.sec2.state)
	}
}

// SEC_KEY needs a SEC2 session: a 2.x display gets nothing.
func TestSec2KeyNeedsSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{7}, 16)
	d, err := Open(fw, fw.key)
	if err != nil {
		t.Fatal(err)
	}
	if d.Unclaim() == nil || d.RotateKey(func([]byte) error { return nil }) == nil || fw.writes != 2 {
		t.Fatalf("SEC_KEY went to a 2.x display (%d writes)", fw.writes)
	}
}
