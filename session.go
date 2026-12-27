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
	"github.com/cr2007/go-opendisplay/internal/sec2wire"
	"github.com/cr2007/go-opendisplay/protocol"
)

type session struct {
	mu      sync.Mutex
	key     []byte
	id      []byte
	counter uint64
	client  bool
	ccm     *aesmode.CCM
	lastIn  uint64
	gotIn   bool
	started time.Time
}

var cmac = sec2wire.CMAC

// deriveSessionKey gives the 16-byte session key from the master key, both nonces and the device ID.
func deriveSessionKey(master, clientNonce, serverNonce, deviceID []byte) []byte {
	mid := cmac(master, []byte("OpenDisplay session"), []byte{0}, deviceID, clientNonce, serverNonce, []byte{0x00, 0x80})
	in := binary.BigEndian.AppendUint64(nil, 1)
	in = append(in, mid[:8]...)
	b, _ := aes.NewCipher(master)
	out := make([]byte, 16)
	b.Encrypt(out, in)
	return out
}

// newSession gives the session, with its key and ID, for the values of one handshake.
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

// seal gives frame as opcode, nonce and ciphertext. It uses the next counter. It takes s.mu.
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

// sealed reports whether raw is long enough to hold a sealed frame.
func (s *session) sealed(raw []byte) bool { return len(raw) >= protocol.EnvelopeOverhead }

// open gives the plain frame of raw. It fails for a wrong session ID, a replayed or
// client counter or a bad tag.
func (s *session) open(raw []byte) ([]byte, error) {
	if !bytes.Equal(raw[2:10], s.id) {
		return nil, fmt.Errorf("decrypt response 0x%04x: wrong session id", protocol.Code(raw))
	}
	n := binary.BigEndian.Uint64(raw[10:18])
	reflected := s.client && n >= 1<<63
	if reflected {
		return nil, fmt.Errorf("decrypt response 0x%04x: the counter %d is from a client command", protocol.Code(raw), n)
	}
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
	return append(append([]byte(nil), raw[:2]...), pt[1:1+int(pt[0])]...), nil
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

// wrap seals frame, except an authentication frame. It fails for more than 255 payload bytes.
func (s *session) wrap(frame []byte) ([]byte, error) {
	if protocol.Code(frame) == protocol.CmdAuthenticate {
		return frame, nil
	}
	if len(frame) < 2 || len(frame)-2 > 255 {
		return nil, fmt.Errorf("sealed frame needs a 2-byte opcode and at most 255 payload bytes, got %d bytes", len(frame))
	}
	return s.seal(frame), nil
}

// isSealed reports whether raw is a sealed reply.
func (s *session) isSealed(raw []byte) bool {
	c := protocol.Code(raw)
	return s.sealed(raw) && c != protocol.CmdFirmwareVersion && c != protocol.CmdAuthenticate
}

// acceptPlain reports whether the session takes the unsealed reply raw: a version
// or authentication reply, a 3-byte refusal, or the ACK of a config save.
func (s *session) acceptPlain(raw []byte) bool {
	switch protocol.Code(raw) {
	case protocol.CmdFirmwareVersion, protocol.CmdAuthenticate:
		return true
	case protocol.CmdConfigWrite, protocol.CmdConfigChunk:
		if len(raw) == 4 {
			return true
		}
	}
	return protocol.IsAuthRequired(raw) || protocol.IsIntegrityFailure(raw)
}

func (s *session) overhead() int           { return protocol.EnvelopeOverhead }
func (s *session) since() time.Time        { return s.started }
func (s *session) lifetime() time.Duration { return 0 }

// authenticate does the two-step handshake on rw and checks the proof of the display.
// master must be 16 bytes.
func authenticate(rw frameRW, master []byte) (*session, error) {
	// Step 1: get the challenge of the display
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
	// Step 2: send the client proof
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
	// Step 3: read the answer and check its proof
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
	s.counter, s.client = 1<<63, true
	return s, nil
}
