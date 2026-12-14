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

type fakeSec2 struct {
	kDev, uid []byte
	kNew      []byte
	state     byte

	fragMax         int
	body            []byte
	priv            *ecdh.PrivateKey
	ta, prk         []byte
	sess            *sec2Session
	devSend, devRec uint32
	refused         int
}

// split gives the SEC_AUTH (0x56) fragments of body for sub.
func (s *fakeSec2) split(sub byte, body []byte) [][]byte {
	return sec2Fragments(byte(cmdSecAuth), sub, body, s.fragMax)
}

// write runs one frame on the fake SEC2 layer. It gives the plaintext frame for
// the command layer, or nil when it answered the frame itself.
func (s *fakeSec2) write(t *testing.T, notes chan []byte, frame []byte) []byte {
	switch op := protocol.Code(frame); op {
	// Step 1: Answer the 2.x auth and SEC_STATUS in plaintext.
	case protocol.CmdAuthenticate:
		st := byte(protocol.AuthNotConfig)
		if s.state == secClaimed {
			st = protocol.AuthV2Required
		}
		notes <- []byte{0x00, 0x50, st}
	case cmdSecStatus:
		st := append([]byte{0x00, 0x54, 2, s.state, 0, 0, 0}, s.uid...)
		notes <- append(st, 0x10, 0x0E, 0x01, 0)
	// Step 2: Join the SEC_AUTH fragments and answer HELLO or FINISH.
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
	// Step 3: Pass a plaintext frame; open a sealed frame, or refuse it with no session.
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

// hello answers HELLO with a new display key and nonce.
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

// finish checks the client proof of FINISH and opens the session, or queues
// the wrong-key refusal.
func (s *fakeSec2) finish(t *testing.T, notes chan []byte, tag []byte) {
	if !bytes.Equal(tag, sec2KDF(s.prk, "OD2/auth-c", s.ta)) {
		notes <- []byte{0xFF, 0x56, 0x02, 0x07}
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

// secKey answers a sealed SEC_KEY (0x57) command: rotate, rotate confirm or
// unclaim.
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

// seal seals frame for the client in a session; a plaintext opcode goes as it is.
func (s *fakeSec2) seal(frame []byte) []byte {
	if s.sess == nil || frame[0] == 0x00 && sec2PlainSet(frame[1]) {
		return frame
	}
	s.devSend++
	out := binary.LittleEndian.AppendUint32([]byte{sec2SealedD2H}, s.devSend)
	return append(out, s.sess.d2h.Seal(sec2Nonce('D', s.devSend), frame, []byte{sec2Version, sec2SealedD2H})...)
}

// sec2Fake gives a fake 3.x display with the device key key in SEC2 state state.
func sec2Fake(t *testing.T, key []byte, state byte) *fakeFW {
	fw := newFakeFW(t)
	fw.sec2 = &fakeSec2{kDev: key, uid: []byte{0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}, state: state}
	return fw
}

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

func TestSec2UnclaimedWithKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	d, err := Open(sec2Fake(t, key, 0), key)
	if !errors.Is(err, ErrUnclaimed) || d == nil {
		t.Fatalf("open: %v; want ErrUnclaimed and the device", err)
	}
	if d.Encrypted() || !d.Unclaimed() {
		t.Fatalf("encrypted %v, unclaimed %v; want an open, unclaimed display", d.Encrypted(), d.Unclaimed())
	}
	if d, err := Open(sec2Fake(t, key, 0), nil); err != nil || d.Unclaimed() {
		t.Fatalf("without a key: %v", err)
	}
}

func TestNotConfigTwoX(t *testing.T) {
	fw := newFakeFW(t)
	fw.notConfig = true
	_, err := Open(fw, bytes.Repeat([]byte{7}, 16))
	var ae *protocol.AuthError
	if !errors.As(err, &ae) || ae.Status != protocol.AuthNotConfig {
		t.Fatalf("got %v, want the not-configured refusal", err)
	}
}

func TestDroppedSessionRecovers(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, fw := range []*fakeFW{newFakeFW(t), sec2Fake(t, key, secClaimed)} {
		fw.key = key
		d, err := Open(fw, key)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if fw.sec2 != nil {
			fw.sec2.sess = nil
		} else {
			fw.sess = nil
		}
		data := panel()
		if err := d.Send(Frame{Data: data}, UploadOptions{}); !errors.Is(err, ErrSessionLost) {
			t.Fatalf("SEC2 %v: got %v, want ErrSessionLost", fw.sec2 != nil, err)
		}
		if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
			t.Fatalf("SEC2 %v: the next command got %v, want a new session", fw.sec2 != nil, err)
		}
		checkImage(t, fw, data)
	}
}

func TestUnclaimedFirmwareWithoutSHA(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, 0)
	fw.noSHA = true
	d, err := Open(fw, key)
	if !errors.Is(err, ErrUnclaimed) || d == nil {
		t.Fatalf("open: %v; want ErrUnclaimed and the device", err)
	}
	if v, err := d.FirmwareVersion(); err != nil || v.Major != 3 || v.SHA != "" {
		t.Fatalf("version %+v, %v; want 3.x with no SHA", v, err)
	}
}

type sizedLink struct {
	*fakeFW
	payload int
}

func (l sizedLink) NotifyPayload() int { return l.payload }

func TestSec2FragMaxFollowsTheLink(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, c := range []struct{ payload, want int }{{20, 20}, {185, 185}, {517, 244}, {5, 20}} {
		fw := sec2Fake(t, key, secClaimed)
		d, err := Open(sizedLink{fw, c.payload}, key)
		if err != nil || !d.Encrypted() {
			t.Fatalf("payload %d: open %v", c.payload, err)
		}
		if fw.sec2.fragMax != c.want {
			t.Errorf("payload %d: HELLO frag_max %d, want %d", c.payload, fw.sec2.fragMax, c.want)
		}
	}
	fw := sec2Fake(t, key, secClaimed)
	if _, err := Open(fw, key); err != nil || fw.sec2.fragMax != 244 {
		t.Errorf("link without a size: frag_max %d, %v; want 244", fw.sec2.fragMax, err)
	}
}
