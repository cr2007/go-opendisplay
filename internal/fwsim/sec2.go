package fwsim

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"errors"

	"github.com/cr2007/go-opendisplay/internal/aesmode"
	"github.com/cr2007/go-opendisplay/internal/sec2wire"
	"github.com/cr2007/go-opendisplay/protocol"
)

// SEC2Session is the open SEC2 session of a fake display.
type SEC2Session struct {
	H2D, D2H *aesmode.CCM
	SID      []byte
}

// SEC2 is the SEC2 layer of a fake firmware 3.x display: SEC_STATUS, HELLO,
// FINISH, the sealed frames and SEC_KEY (rotate and unclaim). It has no claim.
type SEC2 struct {
	Key, UID []byte // the device key and the 8-byte device ID
	State    byte   // the SEC_STATUS state: sec2wire.StateClaimed or 0
	Session  *SEC2Session
	FragMax  int    // frag_max of the last HELLO
	Body     []byte // the SEC_AUTH fragments that wait for the last one
	Refused  int    // commands that came with no session

	next, transcript, prk []byte
	sent, received        uint32
}

// Write runs one client frame. It gives the plaintext frame for the command
// layer, or nil when it answered the frame on notes or holds a fragment.
func (s *SEC2) Write(notes chan<- []byte, frame []byte) ([]byte, error) {
	switch op := protocol.Code(frame); op {
	case protocol.CmdAuthenticate:
		st := byte(protocol.AuthNotConfig)
		if s.State == sec2wire.StateClaimed {
			st = protocol.AuthV2Required
		}
		notes <- []byte{0x00, 0x50, st}
	case sec2wire.CmdStatus:
		st := append([]byte{0x00, 0x54, 2, s.State, 0, 0, 0}, s.UID...)
		notes <- append(st, 0x10, 0x0E, 0x01, 0)
	case sec2wire.CmdAuth:
		return nil, s.auth(notes, frame)
	default:
		return s.open(notes, frame), nil
	}
	return nil, nil
}

// auth joins the SEC_AUTH fragments and runs HELLO or FINISH on the last one.
func (s *SEC2) auth(notes chan<- []byte, frame []byte) error {
	if len(frame) < 4 {
		return errors.New("fwsim: short SEC_AUTH frame")
	}
	s.Body = append(s.Body, frame[4:]...)
	if frame[3]&sec2wire.FragLast == 0 {
		return nil
	}
	body := s.Body
	s.Body = nil
	if frame[2] == 0x01 {
		return s.hello(notes, body)
	}
	return s.finish(notes, body)
}

// open gives the plaintext of a sealed frame. It answers SEC_KEY, a frame with
// no session and a bad seal itself, and then gives nil.
func (s *SEC2) open(notes chan<- []byte, frame []byte) []byte {
	// Step 1: pass the plaintext opcodes and refuse a command with no session.
	if frame[0] == 0x00 && sec2wire.PlainSet(frame[1]) {
		return frame
	}
	if s.Session == nil {
		s.Refused++
		notes <- []byte{0x00, frame[1], protocol.StatusAuthRequired}
		return nil
	}
	// Step 2: open the seal and check the counter.
	var ctr uint32
	var pt []byte
	err := errors.New("fwsim: short sealed frame")
	if len(frame) >= 6 {
		ctr = binary.LittleEndian.Uint32(frame[2:6])
		pt, err = s.Session.H2D.Open(sec2wire.Nonce('H', ctr), frame[6:], []byte{sec2wire.Version, frame[0], frame[1]})
	}
	if err != nil || ctr <= s.received {
		notes <- s.Seal([]byte{0xFF, frame[1], 0xF3})
		return nil
	}
	s.received = ctr
	// Step 3: answer SEC_KEY here, and give other commands to the caller.
	if frame[1] == 0x57 && len(pt) > 0 {
		s.secKey(notes, pt)
		return nil
	}
	return append(append([]byte(nil), frame[:2]...), pt...)
}

// hello answers HELLO with a new display key and a fixed display nonce.
func (s *SEC2) hello(notes chan<- []byte, body []byte) error {
	if len(body) < 82 {
		return errors.New("fwsim: short HELLO")
	}
	s.FragMax = int(body[1])
	qc, nc := body[2:66], body[66:82]
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	peer, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, qc...))
	if err != nil {
		return err
	}
	z, err := priv.ECDH(peer)
	if err != nil {
		return err
	}
	qd, nd := priv.PublicKey().Bytes()[1:], bytes.Repeat([]byte{0xD7}, 16)
	s.transcript = append([]byte("OD2/auth"), sec2wire.Version, 0x01)
	for _, p := range [][]byte{s.UID, qc, qd, nc, nd} {
		s.transcript = append(s.transcript, p...)
	}
	s.prk = sec2wire.CMAC(sec2wire.KDF(s.Key, "OD2/k-ext", s.UID), z)
	s.send(notes, 0x01, append(append([]byte{0x01}, qd...), nd...))
	return nil
}

// finish checks the client proof, opens the session and sends the display proof.
func (s *SEC2) finish(notes chan<- []byte, tag []byte) error {
	if !bytes.Equal(tag, sec2wire.KDF(s.prk, "OD2/auth-c", s.transcript)) {
		notes <- []byte{0xFF, 0x56, 0x02, 0x07}
		return nil
	}
	kH2D, kD2H, sid := sec2wire.SessionKeys(s.prk, s.transcript)
	h, err := aesmode.NewCCM(kH2D, 13, 12)
	if err != nil {
		return err
	}
	d, err := aesmode.NewCCM(kD2H, 13, 12)
	if err != nil {
		return err
	}
	s.Session = &SEC2Session{H2D: h, D2H: d, SID: sid}
	s.sent, s.received = 0, 0
	s.send(notes, 0x02, append(sec2wire.KDF(s.prk, "OD2/auth-d", s.transcript), 0x10, 0x0E))
	return nil
}

// send sends body as the SEC_AUTH fragments of sub.
func (s *SEC2) send(notes chan<- []byte, sub byte, body []byte) {
	for _, f := range sec2wire.Fragments(sec2wire.CmdAuth, sub, body, s.FragMax) {
		notes <- f
	}
}

// secKey answers a sealed SEC_KEY (0x57) command: rotate, rotate confirm or
// unclaim.
func (s *SEC2) secKey(notes chan<- []byte, pt []byte) {
	sub, body := pt[0], pt[1:]
	rotateConfirmed := sub == 0x02 && s.next != nil && bytes.Equal(body, s.rotateTag())
	switch {
	case sub == 0x01:
		s.next = bytes.Repeat([]byte{0xE1}, 16)
		notes <- s.Seal(append([]byte{0x00, 0x57, sub}, s.next...))
	case rotateConfirmed:
		notes <- s.Seal([]byte{0x00, 0x57, sub})
		s.Key, s.next, s.Session = s.next, nil, nil
	case sub == 0x03 && bytes.Equal(body, []byte{0xA5, 0x5A}):
		notes <- s.Seal([]byte{0x00, 0x57, sub})
		s.State, s.Session = 0, nil
	default:
		notes <- s.Seal([]byte{0xFF, 0x57, sub, 0x07})
	}
}

// rotateTag gives the ROTATE_CONFIRM tag of the new key in this session.
func (s *SEC2) rotateTag() []byte {
	kConf := sec2wire.KDF(s.next, "OD2/k-conf", s.UID)
	return sec2wire.KDF(kConf, "OD2/rotate-c", append(append([]byte(nil), s.UID...), s.Session.SID...))
}

// Seal gives the reply frame as the display sends it: sealed in a session,
// except a plaintext opcode.
func (s *SEC2) Seal(frame []byte) []byte {
	plaintext := s.Session == nil || frame[0] == 0x00 && sec2wire.PlainSet(frame[1])
	if plaintext {
		return frame
	}
	s.sent++
	out := binary.LittleEndian.AppendUint32([]byte{sec2wire.SealedD2H}, s.sent)
	return append(out, s.Session.D2H.Seal(sec2wire.Nonce('D', s.sent), frame, []byte{sec2wire.Version, sec2wire.SealedD2H})...)
}
