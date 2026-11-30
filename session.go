package opendisplay

import (
	"bytes"
	"crypto/aes"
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

// session is a firmware 2.x session: AES-128-CCM frames under a key derived
// by the 0x0050 challenge-response.
type session struct {
	mu      sync.Mutex // guards counter: a repeated CCM nonce breaks the cipher
	key     []byte
	id      []byte
	counter uint64
	ccm     *aesmode.CCM
	// The firmware counter only grows (encryption.cpp:207-211), so open
	// refuses a reply counter at or below the last one: a replay.
	lastIn  uint64
	gotIn   bool
	started time.Time
}

func cmac(key []byte, parts ...[]byte) []byte {
	var msg []byte
	for _, p := range parts {
		msg = append(msg, p...)
	}
	m, err := aesmode.CMAC(key, msg)
	if err != nil {
		panic(err) // key length is checked before any call
	}
	return m
}

// deriveSessionKey matches firmware deriveSessionKey().
func deriveSessionKey(master, clientNonce, serverNonce, deviceID []byte) []byte {
	mid := cmac(master, []byte("OpenDisplay session"), []byte{0}, deviceID, clientNonce, serverNonce, []byte{0x00, 0x80})
	in := binary.BigEndian.AppendUint64(nil, 1)
	in = append(in, mid[:8]...)
	b, _ := aes.NewCipher(master)
	out := make([]byte, 16)
	b.Encrypt(out, in)
	return out
}

func newSession(master, clientNonce, serverNonce, deviceID []byte) (*session, error) {
	key := deriveSessionKey(master, clientNonce, serverNonce, deviceID)
	ccm, err := aesmode.NewCCM(key, 13, protocol.EnvelopeOverhead-2-16-1)
	if err != nil {
		return nil, err
	}
	return &session{
		key:     key,
		id:      cmac(key, clientNonce, serverNonce)[:8],
		ccm:     ccm,
		started: time.Now(),
	}, nil
}

// seal wraps a plaintext frame: [cmd:2][nonce:16][ct][tag:12], where the
// plaintext is [len:1][payload] and the AAD is the opcode.
func (s *session) seal(frame []byte) []byte {
	cmd, payload := frame[:2], frame[2:]
	s.mu.Lock()
	nonce := binary.BigEndian.AppendUint64(append([]byte(nil), s.id...), s.counter)
	s.counter++
	s.mu.Unlock()
	pt := append([]byte{byte(len(payload))}, payload...)
	out := append(append([]byte(nil), cmd...), nonce...)
	return append(out, s.ccm.Seal(nonce[3:], pt, cmd)...)
}

// sealed reports whether a received frame is encrypted. 2.x firmware sends
// short replies (direct-write ACKs, error frames) in plaintext.
func (s *session) sealed(raw []byte) bool { return len(raw) >= protocol.EnvelopeOverhead }

// open decrypts a sealed frame to [cmd:2][payload]. The nonce raw[2:18] is
// session_id:8 || counter:8 big-endian (encryption.cpp:195-205).
func (s *session) open(raw []byte) ([]byte, error) {
	// CCM uses nonce bytes 3..15 only, so check the whole session id here.
	if !bytes.Equal(raw[2:10], s.id) {
		return nil, fmt.Errorf("decrypt response 0x%04x: wrong session id", protocol.Code(raw))
	}
	n := binary.BigEndian.Uint64(raw[10:18])
	if s.gotIn && n <= s.lastIn {
		return nil, fmt.Errorf("decrypt response 0x%04x: replayed or stale counter %d (last %d)", protocol.Code(raw), n, s.lastIn)
	}
	pt, err := s.ccm.Open(raw[5:18], raw[18:], raw[:2])
	if err != nil {
		return nil, fmt.Errorf("decrypt response 0x%04x: %w", protocol.Code(raw), err)
	}
	s.lastIn, s.gotIn = n, true // only after the tag checks, so a forgery cannot move it
	if len(pt) == 0 || int(pt[0]) > len(pt)-1 {
		return nil, errors.New("decrypt response: bad inner length")
	}
	return append(append([]byte(nil), raw[:2]...), pt[1:1+pt[0]]...), nil
}

// authenticate runs the two-step 0x0050 handshake on a plaintext link and
// checks the device proof, so a peer without the key cannot fake success.
func authenticate(rw frameRW, master []byte) (*session, error) {
	if len(master) != 16 {
		return nil, fmt.Errorf("encryption key must be 16 bytes, got %d", len(master))
	}
	var serverNonce, deviceID []byte
	for attempt := 0; ; attempt++ {
		resp, err := rw.roundTrip(protocol.AuthStep1(), authTimeout)
		if err != nil {
			return nil, err
		}
		serverNonce, deviceID, err = protocol.ParseAuthChallenge(resp)
		var ae *protocol.AuthError
		if errors.As(err, &ae) && ae.Status == protocol.AuthAlready && attempt == 0 {
			continue // the device drops the old session and sends a fresh challenge
		}
		if err != nil {
			return nil, err
		}
		break
	}
	clientNonce := make([]byte, 16)
	if _, err := rand.Read(clientNonce); err != nil {
		return nil, err
	}
	step2, err := protocol.AuthStep2(clientNonce, cmac(master, serverNonce, clientNonce, deviceID))
	if err != nil {
		return nil, err
	}
	if err := rw.write(step2, true); err != nil {
		return nil, err
	}
	var resp []byte
	for range 5 { // skip repeated step-1 challenges
		if resp, err = rw.read(authTimeout); err != nil {
			return nil, err
		}
		if !protocol.IsAuthChallenge(resp) {
			break
		}
	}
	proof, err := protocol.ParseAuthSuccess(resp)
	if err != nil {
		return nil, err
	}
	s, err := newSession(master, clientNonce, serverNonce, deviceID)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(proof, cmac(s.key, serverNonce, clientNonce, deviceID)) != 1 {
		return nil, errors.New("device failed mutual authentication (server proof mismatch)")
	}
	// One key serves both directions, and the firmware reply counter starts
	// at 0, so a command counter from 0 reuses a reply's CCM nonce (firmware
	// finding H4). The top bit acts as a direction bit: the firmware takes
	// any counter above the last one (nonce_window.h), and its own replies
	// never reach 2^63. See spec/tla/Session.tla.
	s.counter = 1 << 63
	return s, nil
}
