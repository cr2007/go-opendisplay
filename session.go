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

type session struct {
	mu      sync.Mutex
	key     []byte
	id      []byte
	counter uint64
	ccm     *aesmode.CCM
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
		panic(err)
	}
	return m
}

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

func (s *session) sealed(raw []byte) bool { return len(raw) >= protocol.EnvelopeOverhead }

func (s *session) open(raw []byte) ([]byte, error) {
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
	s.lastIn, s.gotIn = n, true
	if len(pt) == 0 || int(pt[0]) > len(pt)-1 {
		return nil, errors.New("decrypt response: bad inner length")
	}
	return append(append([]byte(nil), raw[:2]...), pt[1:1+pt[0]]...), nil
}

type sealer interface {
	wrap(frame []byte) ([]byte, error)
	isSealed(raw []byte) bool
	open(raw []byte) ([]byte, error)
	acceptPlain(raw []byte) bool
	overhead() int
	since() time.Time
	lifetime() time.Duration
}

func (s *session) wrap(frame []byte) ([]byte, error) {
	if protocol.Code(frame) == protocol.CmdAuthenticate {
		return frame, nil
	}
	if len(frame) < 2 || len(frame)-2 > 255 {
		return nil, fmt.Errorf("sealed frame needs a 2-byte opcode and at most 255 payload bytes, got %d bytes", len(frame))
	}
	return s.seal(frame), nil
}

func (s *session) isSealed(raw []byte) bool {
	c := protocol.Code(raw)
	return s.sealed(raw) && c != protocol.CmdFirmwareVersion && c != protocol.CmdAuthenticate
}

func (s *session) acceptPlain(raw []byte) bool { return protocol.ClassifyPipe(raw) != protocol.PipeACK }

func (s *session) overhead() int           { return protocol.EnvelopeOverhead }
func (s *session) since() time.Time        { return s.started }
func (s *session) lifetime() time.Duration { return 0 }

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
		retryAuth := errors.As(err, &ae) && ae.Status == protocol.AuthAlready && attempt == 0
		if retryAuth {
			continue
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
	for range 5 {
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
	s.counter = 1 << 63
	return s, nil
}
