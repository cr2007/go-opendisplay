package fwsim

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"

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
// FINISH, the sealed frames, SEC_KEY (rotate and unclaim) and SEC_CLAIM. A
// display that is not claimed takes a claim, and each claim gives a new key.
type SEC2 struct {
	Key, UID []byte // the device key and the 8-byte device ID
	State    byte   // the SEC_STATUS state: sec2wire.StateClaimed or 0
	Session  *SEC2Session
	FragMax  int    // frag_max of the last HELLO or claim BEGIN
	Body     []byte // the SEC_AUTH or SEC_CLAIM fragments that wait for the last one
	Refused  int    // commands that came with no session
	Code     string // the 6-digit code that a claim shows after its NONCE
	Refuse   byte   // the SEC2 code that refuses a claim CONFIRM, or 0
	InClaim  bool   // the unclaimed display is in claim mode and refuses most commands

	next, transcript, prk []byte
	qc, qd, pending       []byte
	claims                byte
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
	case sec2wire.CmdAuth, sec2wire.CmdClaim:
		return nil, s.auth(notes, frame)
	default:
		return s.open(notes, frame), nil
	}
	return nil, nil
}

// auth joins the SEC_AUTH or SEC_CLAIM fragments and runs the message on the
// last one.
func (s *SEC2) auth(notes chan<- []byte, frame []byte) error {
	if len(frame) < 4 {
		return errors.New("fwsim: short SEC2 frame")
	}
	s.Body = append(s.Body, frame[4:]...)
	if frame[3]&sec2wire.FragLast == 0 {
		return nil
	}
	body := s.Body
	s.Body = nil
	switch {
	case frame[1] == sec2wire.CmdClaim:
		return s.claim(notes, frame[2], body)
	case frame[2] == 0x01:
		return s.hello(notes, body)
	}
	return s.finish(notes, body)
}

// open gives the plaintext of a sealed frame. It answers SEC_KEY, a frame with
// no session and a bad seal itself, and then gives nil. An unclaimed display takes each frame
// as plaintext; in claim mode, only a reboot and a config read.
func (s *SEC2) open(notes chan<- []byte, frame []byte) []byte {
	// Step 1: pass the plaintext opcodes and what an unclaimed display takes; refuse a command with no session.
	if frame[0] == 0x00 && sec2wire.PlainSet(frame[1]) {
		return frame
	}
	claimModeRefuses := s.InClaim && frame[1] != byte(protocol.CmdReboot) && frame[1] != byte(protocol.CmdConfigRead)
	if s.State == 0 {
		if claimModeRefuses {
			notes <- []byte{0xFF, frame[1], 0xFD}
			return nil
		}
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
	qd, z, err := share(qc)
	if err != nil {
		return err
	}
	nd := bytes.Repeat([]byte{0xD7}, 16)
	s.transcript = append([]byte("OD2/auth"), sec2wire.Version, 0x01)
	for _, p := range [][]byte{s.UID, qc, qd, nc, nd} {
		s.transcript = append(s.transcript, p...)
	}
	s.prk = sec2wire.CMAC(sec2wire.KDF(s.Key, "OD2/k-ext", s.UID), z)
	s.send(notes, sec2wire.CmdAuth, 0x01, append(append([]byte{0x01}, qd...), nd...))
	return nil
}

// share makes a new display key pair. It gives the public key and the ECDH
// secret with the client public key qc.
func share(qc []byte) (qd, z []byte, err error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	peer, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, qc...))
	if err != nil {
		return nil, nil, err
	}
	z, err = priv.ECDH(peer)
	return priv.PublicKey().Bytes()[1:], z, err
}

// finish checks the client proof, opens the session and sends the display proof.
func (s *SEC2) finish(notes chan<- []byte, tag []byte) error {
	if !bytes.Equal(tag, sec2wire.KDF(s.prk, "OD2/auth-c", s.transcript)) {
		notes <- []byte{0xFF, 0x56, 0x02, 0x07}
		return nil
	}
	if err := s.start(); err != nil {
		return err
	}
	s.send(notes, sec2wire.CmdAuth, 0x02, append(sec2wire.KDF(s.prk, "OD2/auth-d", s.transcript), 0x10, 0x0E))
	return nil
}

// start opens the session of prk and the transcript.
func (s *SEC2) start() error {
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
	return nil
}

// claim answers SEC_CLAIM sub: BEGIN, NONCE, CONFIRM or ABORT. A claimed
// display refuses all but ABORT.
func (s *SEC2) claim(notes chan<- []byte, sub byte, body []byte) error {
	nd, refuse := bytes.Repeat([]byte{0xD8}, 16), byte(0x01)
	nonceAfterBegin := sub == 0x02 && s.qd != nil && len(body) == 16
	switch {
	case sub == 0x04:
		s.pending = nil
		notes <- []byte{0x00, sec2wire.CmdClaim, sub, sec2wire.FragLast}
		return nil
	case s.State == sec2wire.StateClaimed:
		refuse = 0x05
	case sub == 0x01 && len(body) == 66:
		qd, z, err := share(body[2:66])
		if err != nil {
			return err
		}
		s.FragMax, s.qc, s.qd, s.Code = int(body[1]), body[2:66], qd, ""
		s.prk = sec2wire.CMAC(make([]byte, 16), z)
		s.send(notes, sec2wire.CmdClaim, sub, append(append([]byte{0}, qd...), sec2wire.CMAC(nd, []byte("OD2/commit"), s.UID, qd, s.qc)...))
		return nil
	case nonceAfterBegin:
		return s.wrap(notes, body, nd)
	case sub == 0x03 && s.pending != nil:
		return s.confirm(notes, body)
	}
	notes <- []byte{0xFF, 0x55, sub, refuse}
	return nil
}

// wrap answers NONCE nc: it makes the new key, sends it wrapped and sets the
// code that the display shows.
func (s *SEC2) wrap(notes chan<- []byte, nc, nd []byte) error {
	s.transcript = append([]byte("OD2/claim"), sec2wire.Version, 0)
	for _, p := range [][]byte{s.UID, s.qc, s.qd, nc, nd} {
		s.transcript = append(s.transcript, p...)
	}
	ccm, err := aesmode.NewCCM(sec2wire.KDF(s.prk, "OD2/wrap", s.transcript), 13, 12)
	if err != nil {
		return err
	}
	s.claims++
	s.pending = bytes.Repeat([]byte{0xC0 + s.claims}, 16)
	raw := sec2wire.CMAC(nc, []byte("OD2/code"), s.UID, s.qc, s.qd, nd)
	s.Code = fmt.Sprintf("%06d", binary.BigEndian.Uint32(raw[12:16])%1_000_000)
	w := ccm.Seal(make([]byte, 13), s.pending, append([]byte("OD2/wrap"), s.UID...))
	s.send(notes, sec2wire.CmdClaim, 0x02, append(bytes.Clone(nd), w...))
	return nil
}

// confirm answers CONFIRM. With the right tag and no Refuse, the new key
// becomes the device key and a session opens.
func (s *SEC2) confirm(notes chan<- []byte, tag []byte) error {
	kConf := sec2wire.KDF(s.pending, "OD2/k-conf", s.UID)
	refuse := s.Refuse
	if !bytes.Equal(tag, sec2wire.KDF(kConf, "OD2/claim-c", s.transcript)) {
		refuse = 0x07
	}
	if refuse != 0 {
		notes <- []byte{0xFF, 0x55, 0x03, refuse}
		return nil
	}
	if err := s.start(); err != nil {
		return err
	}
	s.Key, s.State, s.pending = s.pending, sec2wire.StateClaimed, nil
	s.send(notes, sec2wire.CmdClaim, 0x03, append(sec2wire.KDF(kConf, "OD2/claim-d", s.transcript), 0x10, 0x0E))
	return nil
}

// send sends body as the fragments of cmd and sub.
func (s *SEC2) send(notes chan<- []byte, cmd, sub byte, body []byte) {
	for _, f := range sec2wire.Fragments(cmd, sub, body, s.FragMax) {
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
