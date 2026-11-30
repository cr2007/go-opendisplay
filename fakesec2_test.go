package opendisplay

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

// fakeSec2 is the device side of a firmware 3.x SEC2 display, for fakeFW.
type fakeSec2 struct {
	kDev, uid []byte
	kNew      []byte // the key that ROTATE sent, until ROTATE_CONFIRM
	state     byte   // secClaimed, or 0: unclaimed

	fragMax         int
	body            []byte
	priv            *ecdh.PrivateKey
	ta, prk         []byte
	sess            *sec2Session // the keys; the device opens h2d and seals d2h
	devSend, devRec uint32
	refused         int // gated commands refused for want of a session
}

// split is the device's fragments of one handshake reply.
func (s *fakeSec2) split(sub byte, body []byte) [][]byte {
	return sec2Fragments(byte(cmdSecAuth), sub, body, s.fragMax)
}

// write handles a frame for a SEC2 fake. It returns the plaintext frame of a
// gated command to run, or nil when it handled the frame itself.
func (s *fakeSec2) write(t *testing.T, notes chan []byte, frame []byte) []byte {
	switch op := protocol.Code(frame); op {
	case protocol.CmdAuthenticate:
		st := byte(protocol.AuthNotConfig)
		if s.state == secClaimed {
			st = protocol.AuthV2Required
		}
		notes <- []byte{0x00, 0x50, st}
	case cmdSecStatus:
		st := append([]byte{0x00, 0x54, 2, s.state, 0, 0, 0}, s.uid...)
		notes <- append(st, 0x10, 0x0E, 0x01, 0)
	case cmdSecAuth:
		s.body = append(s.body, frame[4:]...)
		if frame[3]&sec2FragLast == 0 {
			return nil
		}
		body := s.body
		s.body = nil
		if frame[2] == 0x01 {
			s.hello(t, notes, body)
		} else {
			s.finish(t, notes, body)
		}
	default:
		if frame[0] == 0x00 && sec2PlainSet(frame[1]) {
			return frame
		}
		if s.sess == nil {
			s.refused++
			notes <- []byte{0x00, frame[1], protocol.StatusAuthRequired}
			return nil
		}
		ctr := binary.LittleEndian.Uint32(frame[2:6])
		pt, err := s.sess.h2d.Open(sec2Nonce('H', ctr), frame[6:], []byte{sec2Version, frame[0], frame[1]})
		if err != nil || ctr <= s.devRec {
			notes <- s.seal([]byte{0xFF, frame[1], 0xF3})
			return nil
		}
		s.devRec = ctr
		if frame[1] == 0x57 {
			s.secKey(notes, pt)
			return nil
		}
		return append(append([]byte(nil), frame[:2]...), pt...)
	}
	return nil
}

func (s *fakeSec2) hello(t *testing.T, notes chan []byte, body []byte) {
	s.fragMax = int(body[1])
	qc, nc := body[2:66], body[66:82]
	var err error
	if s.priv, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
		t.Fatal(err)
	}
	peer, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, qc...))
	if err != nil {
		t.Fatal(err)
	}
	z, _ := s.priv.ECDH(peer)
	qd, nd := s.priv.PublicKey().Bytes()[1:], bytes.Repeat([]byte{0xD7}, 16)
	s.ta = append([]byte("OD2/auth"), sec2Version, 0x01)
	for _, p := range [][]byte{s.uid, qc, qd, nc, nd} {
		s.ta = append(s.ta, p...)
	}
	s.prk = cmac(sec2KDF(s.kDev, "OD2/k-ext", s.uid), z)
	for _, f := range s.split(0x01, append(append([]byte{0x01}, qd...), nd...)) {
		notes <- f
	}
}

func (s *fakeSec2) finish(t *testing.T, notes chan []byte, tag []byte) {
	if !bytes.Equal(tag, sec2KDF(s.prk, "OD2/auth-c", s.ta)) {
		notes <- []byte{0xFF, 0x56, 0x02, 0x07} // AUTH_FAILED
		return
	}
	var err error
	if s.sess, err = sec2NewSession(s.prk, s.ta, s.uid, []byte{0, 0}); err != nil {
		t.Fatal(err)
	}
	s.devSend, s.devRec = 0, 0
	for _, f := range s.split(0x02, append(sec2KDF(s.prk, "OD2/auth-d", s.ta), 0x10, 0x0E)) {
		notes <- f
	}
}

// secKey runs a SEC_KEY command [sub][body] (section 11). The device drops
// the session after ROTATE_CONFIRM and UNCLAIM.
func (s *fakeSec2) secKey(notes chan []byte, pt []byte) {
	sub, body := pt[0], pt[1:]
	switch {
	case sub == 0x01:
		s.kNew = bytes.Repeat([]byte{0xE1}, 16)
		notes <- s.seal(append([]byte{0x00, 0x57, sub}, s.kNew...))
	case sub == 0x02 && s.kNew != nil && bytes.Equal(body, sec2KDF(sec2KDF(s.kNew, "OD2/k-conf", s.uid), "OD2/rotate-c", append(append([]byte(nil), s.uid...), s.sess.sid...))):
		notes <- s.seal([]byte{0x00, 0x57, sub})
		s.kDev, s.kNew, s.sess = s.kNew, nil, nil
	case sub == 0x03 && bytes.Equal(body, []byte{0xA5, 0x5A}):
		notes <- s.seal([]byte{0x00, 0x57, sub})
		s.state, s.sess = 0, nil
	default:
		notes <- s.seal([]byte{0xFF, 0x57, sub, 0x07})
	}
}

// seal is the device's sealed reply [E5][ctr:4 LE][ct][tag].
func (s *fakeSec2) seal(frame []byte) []byte {
	if s.sess == nil || frame[0] == 0x00 && sec2PlainSet(frame[1]) {
		return frame
	}
	s.devSend++
	out := binary.LittleEndian.AppendUint32([]byte{sec2SealedD2H}, s.devSend)
	return append(out, s.sess.d2h.Seal(sec2Nonce('D', s.devSend), frame, []byte{sec2Version, sec2SealedD2H})...)
}

func sec2Fake(t *testing.T, key []byte, state byte) *fakeFW {
	fw := newFakeFW(t)
	fw.sec2 = &fakeSec2{kDev: key, uid: []byte{0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}, state: state}
	return fw
}

// A claimed 3.x display refuses the 2.x handshake (00 50 05); the client
// opens a SEC2 session with the same key and uploads through it.
func TestSec2PipeUpload(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	fw.pipe = true
	d, err := Open(fw, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !d.Encrypted() {
		t.Fatal("no session")
	}
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.sec2.refused != 0 {
		t.Fatalf("%d commands went out without the session", fw.sec2.refused)
	}
}

func TestSec2DirectWrite(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestSec2WrongKey(t *testing.T) {
	fw := sec2Fake(t, bytes.Repeat([]byte{1}, 16), secClaimed)
	_, err := Open(fw, bytes.Repeat([]byte{2}, 16))
	var se *Sec2Error
	if !errors.As(err, &se) || se.Code != 0x07 {
		t.Fatalf("got %v, want the SEC2 wrong-key refusal", err)
	}
}

// An unclaimed 3.x display answers the 2.x handshake with 00 50 03, as a 2.x
// display without encryption does. The firmware version tells them apart:
// the 3.x display opens without a session, and Unclaimed reports it.
func TestSec2UnclaimedWithKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	d, err := Open(sec2Fake(t, key, 0), key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if d.Encrypted() || !d.Unclaimed() {
		t.Fatalf("encrypted %v, unclaimed %v; want an open, unclaimed display", d.Encrypted(), d.Unclaimed())
	}
	if d, err := Open(sec2Fake(t, key, 0), nil); err != nil || d.Unclaimed() {
		t.Fatalf("without a key: %v", err)
	}
}

// A 2.x display without encryption still refuses a key, as before.
func TestNotConfigTwoX(t *testing.T) {
	fw := newFakeFW(t)
	fw.notConfig = true
	_, err := Open(fw, bytes.Repeat([]byte{7}, 16))
	var ae *protocol.AuthError
	if !errors.As(err, &ae) || ae.Status != protocol.AuthNotConfig {
		t.Fatalf("got %v, want the not-configured refusal", err)
	}
}
