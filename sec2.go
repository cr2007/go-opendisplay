package opendisplay

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cr2007/go-opendisplay/internal/aesmode"
	"github.com/cr2007/go-opendisplay/protocol"
)

// SEC2: the session of firmware 3.x (Firmware_Unified docs/SECURITY_V2.md
// revision 5, sections 2, 3.3, 5.1 and 9; py-opendisplay sec2). A display
// migrated from 2.x keeps its 2.x key as the device key K_dev.

const (
	cmdSecStatus = 0x0054
	cmdSecAuth   = 0x0056

	sec2Version   = 0x02
	sec2SealedD2H = 0xE5
	sec2CtrMax    = 0xFFFFFFFE
	sec2Overhead  = 2 + 4 + 12 // opcode, counter, tag of a sealed command
	sec2D2HMin    = 1 + 4 + 12 // 0xE5, counter, tag
	sec2FragLast  = 0x80
	sec2FragMin   = 20
	sec2FragMax   = 244

	secClaimed = 2
	secLocked  = 3

	sec2AuthTimeout = 5 * time.Second
)

// errDiscard marks a received frame that the session drops: a stale
// counter or one bad tag. The read goes on.
var errDiscard = errors.New("sec2: frame discarded")

// ErrSessionLost is returned when a SEC2 session must be opened again: the
// device dropped it, or three of its frames failed the integrity check.
var ErrSessionLost = errors.New("opendisplay: SEC2 session lost")

// sec2KDFInput is 0x01 || Label || 0x00 || Context || 0x00 0x80 (section 2.1).
func sec2KDFInput(label string, ctx []byte) []byte {
	b := append([]byte{0x01}, label...)
	b = append(append(append(b, 0x00), ctx...), 0x00, 0x80)
	return b
}

func sec2KDF(k []byte, label string, ctx []byte) []byte { return cmac(k, sec2KDFInput(label, ctx)) }

// sec2PlainSet are the opcodes that are never sealed (section 6 rule 1).
func sec2PlainSet(op byte) bool {
	switch op {
	case 0x43, 0x44, 0x46, 0x50, 0x54, 0x55, 0x56:
		return true
	}
	return false
}

// sec2Session is the record layer: one AES-CCM key per direction, a strictly
// increasing 32-bit counter per direction.
type sec2Session struct {
	mu         sync.Mutex // guards send: a repeated counter repeats a CCM nonce
	kH2D, kD2H []byte
	h2d, d2h   *aesmode.CCM
	send, recv uint32
	failures   int
	started    time.Time
	life       time.Duration
}

func newSec2Session(kH2D, kD2H []byte, life time.Duration) (*sec2Session, error) {
	h, err := aesmode.NewCCM(kH2D, 13, 12)
	if err != nil {
		return nil, err
	}
	d, err := aesmode.NewCCM(kD2H, 13, 12)
	if err != nil {
		return nil, err
	}
	return &sec2Session{kH2D: kH2D, kD2H: kD2H, h2d: h, d2h: d, started: time.Now(), life: life}, nil
}

// sec2Nonce is direction || counter:4 LE || 8 zero bytes (section 9.4).
func sec2Nonce(dir byte, ctr uint32) []byte {
	return append(binary.LittleEndian.AppendUint32([]byte{dir}, ctr), make([]byte, 8)...)
}

// wrap turns [cmd:2][payload] into [cmd:2][ctr:4 LE][ct][tag:12]. Each call
// takes a new counter, so a resend is never a replay.
func (s *sec2Session) wrap(frame []byte) ([]byte, error) {
	if len(frame) < 2 {
		return nil, errors.New("sealed frame needs a 2-byte opcode")
	}
	if frame[0] == 0x00 && sec2PlainSet(frame[1]) {
		return frame, nil
	}
	s.mu.Lock()
	if s.send >= sec2CtrMax {
		s.mu.Unlock()
		return nil, ErrSessionLost
	}
	s.send++
	ctr := s.send
	s.mu.Unlock()
	out := binary.LittleEndian.AppendUint32(append([]byte(nil), frame[:2]...), ctr)
	return append(out, s.h2d.Seal(sec2Nonce('H', ctr), frame[2:], []byte{sec2Version, frame[0], frame[1]})...), nil
}

func (s *sec2Session) isSealed(raw []byte) bool {
	return len(raw) >= sec2D2HMin && raw[0] == sec2SealedD2H
}

// open returns the plaintext reply frame of a sealed device frame.
func (s *sec2Session) open(raw []byte) ([]byte, error) {
	ctr := binary.LittleEndian.Uint32(raw[1:5])
	if ctr <= s.recv || ctr > sec2CtrMax {
		return nil, errDiscard
	}
	pt, err := s.d2h.Open(sec2Nonce('D', ctr), raw[5:], []byte{sec2Version, sec2SealedD2H})
	if err != nil {
		if s.failures++; s.failures >= 3 {
			return nil, fmt.Errorf("%w: three sealed frames failed their integrity check", ErrSessionLost)
		}
		return nil, errDiscard
	}
	s.recv = ctr
	return pt, nil
}

// acceptPlain reports whether an unsealed frame is accepted in the session: the
// session-gone frame [00][cmd][FE], a SEC error, or a plaintext-set reply.
func (s *sec2Session) acceptPlain(raw []byte) bool {
	switch {
	case len(raw) < 2:
		return false
	case len(raw) == 3 && raw[0] == 0x00 && raw[2] == protocol.StatusAuthRequired:
		return true
	case len(raw) == 4 && raw[0] == 0xFF && raw[1] >= 0x54 && raw[1] <= 0x57:
		return true
	}
	return (raw[0] == 0x00 || raw[0] == 0xFF) && sec2PlainSet(raw[1])
}

func (s *sec2Session) overhead() int           { return sec2Overhead }
func (s *sec2Session) since() time.Time        { return s.started }
func (s *sec2Session) lifetime() time.Duration { return s.life }

// sec2Authenticate opens a session on a claimed display: SEC_STATUS for its
// uid, then the HELLO and FINISH handshake. It returns nil and no error when
// the display is not claimed: it is then open.
//
// shortcut: the uid comes from SEC_STATUS each time, not stored with the key
// (section 4.3). A device that reports another uid still needs K_dev to pass
// FINISH. Store it with the key when this client claims devices.
func sec2Authenticate(rw frameRW, kDev []byte, fragMax int) (*sec2Session, error) {
	st, err := rw.roundTrip(protocol.Frame(cmdSecStatus), sec2AuthTimeout)
	if err != nil {
		return nil, err
	}
	if len(st) < 19 || st[0] != 0x00 || st[1] != byte(cmdSecStatus) {
		return nil, fmt.Errorf("SEC_STATUS: unexpected reply % x", st)
	}
	switch st[3] {
	case secClaimed:
	case secLocked:
		return nil, errors.New("display is locked; factory-reset it (five quick power cycles)")
	default:
		return nil, nil
	}
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nc := make([]byte, 16)
	if _, err := rand.Read(nc); err != nil {
		return nil, err
	}
	return sec2Handshake(rw, kDev, st[7:15], min(max(fragMax, sec2FragMin), sec2FragMax), priv, nc)
}

// sec2Handshake runs HELLO and FINISH (section 9.2) with key pair priv and
// client nonce nc.
func sec2Handshake(rw frameRW, kDev, uid []byte, fragMax int, priv *ecdh.PrivateKey, nc []byte) (*sec2Session, error) {
	qc := priv.PublicKey().Bytes()[1:] // X || Y, without the SEC1 0x04
	hello := append(append([]byte{sec2Version, byte(fragMax)}, qc...), nc...)
	if err := sec2Send(rw, 0x01, hello, fragMax); err != nil {
		return nil, err
	}
	reply, err := sec2Receive(rw, 0x01, 81, fragMax)
	if err != nil {
		return nil, err
	}
	dflags, qd, nd := reply[0], reply[1:65], reply[65:81]
	peer, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, qd...)) // checks that the point is on the curve
	if err != nil {
		return nil, fmt.Errorf("SEC2 HELLO: bad device key: %w", err)
	}
	z, err := priv.ECDH(peer)
	if err != nil {
		return nil, err
	}
	ta := append([]byte("OD2/auth"), sec2Version, dflags)
	for _, p := range [][]byte{uid, qc, qd, nc, nd} {
		ta = append(ta, p...)
	}
	prk := cmac(sec2KDF(kDev, "OD2/k-ext", uid), z)
	if err := sec2Send(rw, 0x02, sec2KDF(prk, "OD2/auth-c", ta), fragMax); err != nil {
		return nil, err
	}
	fin, err := sec2Receive(rw, 0x02, 18, fragMax)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(fin[:16], sec2KDF(prk, "OD2/auth-d", ta)) != 1 {
		return nil, errors.New("device failed mutual authentication (SEC2 proof mismatch)")
	}
	life := time.Duration(binary.LittleEndian.Uint16(fin[16:18])) * time.Second
	return newSec2Session(sec2KDF(prk, "OD2/h2d", ta), sec2KDF(prk, "OD2/d2h", ta), life)
}

// sec2Send writes one handshake message as [00][cmd_lo][sub][frag] fragments
// of frag_max bytes, each with a write response (section 3.3).
func sec2Send(rw frameRW, sub byte, body []byte, fragMax int) error {
	chunk := fragMax - 4
	for i := 0; ; i++ {
		part := body[min(i*chunk, len(body)):min((i+1)*chunk, len(body))]
		frag := byte(i)
		last := (i+1)*chunk >= len(body)
		if last {
			frag |= sec2FragLast
		}
		if err := rw.write(append([]byte{0x00, byte(cmdSecAuth), sub, frag}, part...), true); err != nil {
			return err
		}
		if last {
			return nil
		}
	}
}

// sec2Receive joins one handshake reply of a fixed size. It skips frames of
// other commands and keeps to the split the client asked for.
func sec2Receive(rw frameRW, sub byte, size, fragMax int) ([]byte, error) {
	chunk := fragMax - 4
	var body []byte
	for next := 0; ; {
		f, err := rw.read(sec2AuthTimeout)
		if err != nil {
			return nil, err
		}
		if len(f) == 4 && f[0] == 0xFF && f[1] == byte(cmdSecAuth) {
			return nil, &Sec2Error{Sub: f[2], Code: f[3]}
		}
		if len(f) < 4 || f[0] != 0x00 || f[1] != byte(cmdSecAuth) {
			continue
		}
		data, last := f[4:], f[3]&sec2FragLast != 0
		rest := size - len(body)
		switch {
		case f[2] != sub, int(f[3]&0x7F) != next:
			return nil, fmt.Errorf("SEC2: fragment % x out of order", f[:4])
		case !last && (len(data) != chunk || len(data) >= rest), last && len(data) != rest:
			return nil, fmt.Errorf("SEC2: fragment of %d bytes breaks the split", len(data))
		}
		body = append(body, data...)
		if last {
			return body, nil
		}
		next++
	}
}

// Sec2Error is a [FF][cmd][sub][err] refusal of a SEC2 command.
type Sec2Error struct{ Sub, Code byte }

func (e *Sec2Error) Error() string {
	switch e.Code {
	case 0x07:
		return "SEC2 authentication failed: wrong key"
	}
	return fmt.Sprintf("SEC2 refused: sub 0x%02x, error 0x%02x", e.Sub, e.Code)
}
