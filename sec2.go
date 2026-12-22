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

const (
	cmdSecStatus = 0x0054
	cmdSecAuth   = 0x0056

	sec2Version   = 0x02
	sec2SealedD2H = 0xE5
	sec2CtrMax    = 0xFFFFFFFE
	sec2Overhead  = 2 + 4 + 12
	sec2D2HMin    = 1 + 4 + 12
	sec2FragLast  = 0x80
	sec2FragMin   = 20
	sec2FragMax   = 244

	secClaimed = 2
	secLocked  = 3

	sec2AuthTimeout = 5 * time.Second
)

var errDiscard = errors.New("sec2: frame discarded")

// ErrSessionLost is returned when an encrypted session must be opened again:
// the device dropped it, three SEC2 frames failed the integrity check, or the
// SEC2 send counter is used up.
var ErrSessionLost = errors.New("opendisplay: encrypted session lost")

// sec2KDFInput gives the KDF input for label and ctx: counter 1, label, 0,
// ctx and the output length of 128 bits.
func sec2KDFInput(label string, ctx []byte) []byte {
	b := append([]byte{0x01}, label...)
	b = append(append(append(b, 0x00), ctx...), 0x00, 0x80)
	return b
}

// sec2KDF derives a 16-byte key from k for label and ctx.
func sec2KDF(k []byte, label string, ctx []byte) []byte { return cmac(k, sec2KDFInput(label, ctx)) }

// sec2PlainSet reports whether the opcode 0x00 op goes without a seal in a SEC2 session.
func sec2PlainSet(op byte) bool {
	switch op {
	case 0x43, 0x44, 0x46, 0x50, 0x54, 0x55, 0x56:
		return true
	}
	return false
}

type sec2Session struct {
	mu         sync.Mutex
	kH2D, kD2H []byte
	h2d, d2h   *aesmode.CCM
	send, recv uint32
	sid, uid   []byte
	failures   int
	started    time.Time
	life       time.Duration
}

// newSec2Session gives a session with one AES-CCM key for each direction.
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

// sec2Nonce gives the 13-byte CCM nonce of direction dir and counter ctr.
func sec2Nonce(dir byte, ctr uint32) []byte {
	return append(binary.LittleEndian.AppendUint32([]byte{dir}, ctr), make([]byte, 8)...)
}

// wrap seals frame for the display; a plaintext opcode goes as it is. It fails
// with [ErrSessionLost] when the send counter is used up.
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

// isSealed reports whether raw is a sealed reply from the display.
func (s *sec2Session) isSealed(raw []byte) bool {
	return len(raw) >= sec2D2HMin && raw[0] == sec2SealedD2H
}

// open gives the plaintext of the sealed reply raw. A replay or a bad tag gives
// errDiscard; the third bad tag in a row gives [ErrSessionLost].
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
	s.recv, s.failures = ctr, 0
	return pt, nil
}

// acceptPlain reports whether the session takes the unsealed reply raw.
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

// sec2Authenticate opens a SEC2 session with the device key kDev. It gives nil
// and no error for an unclaimed display, and an error for a locked one.
func sec2Authenticate(rw frameRW, kDev []byte, fragMax int) (*sec2Session, error) {
	st, err := sec2Status(rw)
	if err != nil {
		return nil, err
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
	return sec2Handshake(rw, kDev, st[7:15], sec2Frag(fragMax), priv, nc)
}

// sec2Status reads SEC_STATUS (0x54) and gives the reply. It fails on a short
// or wrong reply.
func sec2Status(rw frameRW) ([]byte, error) {
	st, err := rw.roundTrip(protocol.Frame(cmdSecStatus), sec2AuthTimeout)
	if err != nil {
		return nil, err
	}
	badStatus := len(st) < 19 || st[0] != 0x00 || st[1] != byte(cmdSecStatus)
	if badStatus {
		return nil, fmt.Errorf("SEC_STATUS: unexpected reply % x", st)
	}
	return st, nil
}

// sec2Frag gives the SEC2 fragment size for a link frame of maxFrame bytes:
// 20 to 244.
func sec2Frag(maxFrame int) int { return min(max(maxFrame, sec2FragMin), sec2FragMax) }

// sec2Handshake runs HELLO and FINISH and gives the new session. It fails
// when the display key or the display proof is wrong.
func sec2Handshake(rw frameRW, kDev, uid []byte, fragMax int, priv *ecdh.PrivateKey, nc []byte) (*sec2Session, error) {
	qc := priv.PublicKey().Bytes()[1:]
	hello := append(append([]byte{sec2Version, byte(fragMax)}, qc...), nc...)
	reply, err := sec2Exchange(rw, byte(cmdSecAuth), 0x01, hello, 81, fragMax)
	if err != nil {
		return nil, err
	}
	dflags, qd, nd := reply[0], reply[1:65], reply[65:81]
	peer, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, qd...))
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
	fin, err := sec2Exchange(rw, byte(cmdSecAuth), 0x02, sec2KDF(prk, "OD2/auth-c", ta), 18, fragMax)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(fin[:16], sec2KDF(prk, "OD2/auth-d", ta)) != 1 {
		return nil, errors.New("device failed mutual authentication (SEC2 proof mismatch)")
	}
	return sec2NewSession(prk, ta, uid, fin[16:18])
}

// sec2NewSession derives the session keys from prk and transcript. timeout
// holds the session life in seconds, little-endian.
func sec2NewSession(prk, transcript, uid, timeout []byte) (*sec2Session, error) {
	life := time.Duration(binary.LittleEndian.Uint16(timeout)) * time.Second
	s, err := newSec2Session(sec2KDF(prk, "OD2/h2d", transcript), sec2KDF(prk, "OD2/d2h", transcript), life)
	if err != nil {
		return nil, err
	}
	s.sid, s.uid = sec2KDF(prk, "OD2/sid", transcript), uid
	return s, nil
}

// sec2Fragments splits body into SEC2 frames of at most fragMax bytes.
func sec2Fragments(cmd, sub byte, body []byte, fragMax int) [][]byte {
	chunk := fragMax - 4
	var out [][]byte
	for i := 0; i == 0 || i*chunk < len(body); i++ {
		frag := byte(i)
		if (i+1)*chunk >= len(body) {
			frag |= sec2FragLast
		}
		out = append(out, append([]byte{0x00, cmd, sub, frag}, body[i*chunk:min((i+1)*chunk, len(body))]...))
	}
	return out
}

// sec2Exchange sends msg as SEC2 fragments and gives the reply body of size
// bytes. A refusal gives a [*Sec2Error]; a bad fragment fails.
func sec2Exchange(rw frameRW, cmd, sub byte, msg []byte, size, fragMax int) ([]byte, error) {
	// Step 1: send the fragments
	for _, f := range sec2Fragments(cmd, sub, msg, fragMax) {
		if err := rw.write(f, true); err != nil {
			return nil, err
		}
	}
	// Step 2: read the reply fragments
	chunk := fragMax - 4
	var body []byte
	deadline := time.Now().Add(sec2AuthTimeout)
	for next := 0; ; {
		f, err := rw.read(time.Until(deadline))
		if err != nil {
			return nil, err
		}
		refused := len(f) == 4 && f[0] == 0xFF && f[1] == cmd
		if refused {
			return nil, &Sec2Error{Sub: f[2], Code: f[3]}
		}
		otherFrame := len(f) < 4 || f[0] != 0x00 || f[1] != cmd
		if otherFrame {
			continue
		}
		// Step 3: check the order and join
		data, last := f[4:], f[3]&sec2FragLast != 0
		rest := size - len(body)
		wrongMiddleSize := !last && (len(data) != chunk || len(data) >= rest)
		wrongLastSize := last && len(data) != rest
		switch {
		case f[2] != sub, int(f[3]&0x7F) != next:
			return nil, fmt.Errorf("SEC2: fragment % x out of order", f[:4])
		case wrongMiddleSize, wrongLastSize:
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
	case 0x02:
		return "SEC2 refused: the step came out of order or too late; start again"
	case 0x03:
		return "SEC2 refused: rate limited, wait before you try again"
	case 0x04:
		return "SEC2 refused: the display is not in claim mode"
	case 0x05:
		return "SEC2 refused: the display is already claimed"
	case 0x06:
		return "SEC2 refused: the display is not claimed"
	case 0x07:
		return "SEC2 authentication failed: wrong key"
	case 0x0B:
		return "SEC2 refused: the display could not store the key"
	case 0x0C:
		return "SEC2 refused: the display is busy; try again later"
	case 0x0D:
		return "SEC2 refused: no claim attempts are left; the display ends claim mode"
	case 0x0E:
		return "SEC2 refused: the display cannot read its key record; factory-reset it"
	case 0x0F:
		return "SEC2 refused: this command does not go over Bluetooth"
	case sec2AcceptPending:
		return "SEC2: the display waits for the accept hold of its button"
	}
	return fmt.Sprintf("SEC2 refused: sub 0x%02x, error 0x%02x", e.Sub, e.Code)
}
