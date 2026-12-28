// Package protocol holds the OpenDisplay BLE wire format: opcodes, frame
// builders and response parsers. It does no I/O.
//
// The source of truth is opendisplay_protocol.h: spec 2.2 in
// OpenDisplay/opendisplay-protocol, checked against the 2.x firmware, and the
// copy in OpenDisplay/Firmware_Unified for the 3.x codes.
package protocol

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// BLE identity.
const (
	ServiceUUID    = "00002446-0000-1000-8000-00805f9b34fb"
	ManufacturerID = 0x2446
)

// Command opcodes (16-bit, big-endian on the wire).
const (
	CmdReboot           uint16 = 0x000F
	CmdConfigRead       uint16 = 0x0040
	CmdConfigWrite      uint16 = 0x0041
	CmdConfigChunk      uint16 = 0x0042
	CmdFirmwareVersion  uint16 = 0x0043
	CmdReadMSD          uint16 = 0x0044
	CmdConfigClear      uint16 = 0x0045
	CmdReadIdent        uint16 = 0x0046
	CmdAuthenticate     uint16 = 0x0050
	CmdEnterDFU         uint16 = 0x0051
	CmdPowerOff         uint16 = 0x0052
	CmdDeepSleep        uint16 = 0x0053
	CmdDirectWriteStart uint16 = 0x0070
	CmdDirectWriteData  uint16 = 0x0071
	CmdDirectWriteEnd   uint16 = 0x0072
	CmdLEDActivate      uint16 = 0x0073
	CmdLEDStop          uint16 = 0x0075
	CmdBuzzer           uint16 = 0x0077
	CmdPipeWriteStart   uint16 = 0x0080
	CmdPipeWriteData    uint16 = 0x0081
	CmdPipeWriteEnd     uint16 = 0x0082
	CmdNFC              uint16 = 0x0083
	CmdDriveWriteStart  uint16 = 0x0085
)

// Device-to-host codes that are not command echoes.
const (
	RespRefreshSuccess uint16 = 0x0073
	RespRefreshTimeout uint16 = 0x0074
)

// Status bytes of a reply.
const (
	StatusACK  = 0x00
	StatusNACK = 0xFF
	// StatusAuthRequired is the third byte of [0x00][echo][0xFE]: the command
	// needs a session.
	StatusAuthRequired = 0xFE
)

// Gate refusals [0xFF][cmd][code] of firmware 3.x: the display is in claim mode,
// ENTER_DFU came before a claim, or a failed claim has the display in quarantine.
const (
	GateClaimMode   = 0xFD
	GateClaimFirst  = 0xFC
	GateQuarantined = 0xFB
)

// AUTHENTICATE status (byte 2 of a 0x50 response).
const (
	AuthOK          = 0x00
	AuthWrongKey    = 0x01
	AuthAlready     = 0x02
	AuthNotConfig   = 0x03
	AuthRateLimited = 0x04
	AuthV2Required  = 0x05
	AuthGeneric     = 0xFF
)

// Size budgets.
const (
	ChunkSize          = 230 // 0x71 data bytes, plaintext
	EncryptedChunkSize = 154 // 0x71 data bytes inside a session
	ConfigChunkSize    = 200
	MaxStartPayload    = 200
	MaxCompressedSize  = 50 * 1024
	DefaultMaxFrame    = 244
	PipeFrameOverhead  = 3
	EnvelopeOverhead   = 2 + 16 + 1 + 12 // cmd + nonce + len + tag
)

// PIPE constants.
const (
	PipeVersion          = 1
	PipeFlagCompressed   = 0x01
	PipeFlagPartial      = 0x02
	PipeMaxPTO           = 3
	PipeMaxRetxFraction  = 0.5
	PipeRetxACKSpacing   = 2
	PipeStartNACKCompr   = 0x02
	PipeStartNACKSize    = 0x03
	PipeStartNACKEtag    = 0x05
	PipeStartNACKPartial = 0x06
	PipeStartNACKRect    = 0x07
)

// Upload START refusal codes shared by 0x70, 0x76 and 0x80.
const (
	StartNACKNeedsMigration = 0x08
	StartNACKPanelBusy      = 0x09
)

// Refresh modes for the END byte.
const (
	RefreshFull    = 0
	RefreshFast    = 1
	RefreshPartial = 2
)

// ErrShort is returned for a frame that is too short to parse.
var ErrShort = errors.New("protocol: frame too short")

// Frame builds [op_hi][op_lo][payload...].
func Frame(op uint16, payload ...[]byte) []byte {
	n := 2
	for _, p := range payload {
		n += len(p)
	}
	b := make([]byte, 2, n)
	binary.BigEndian.PutUint16(b, op)
	for _, p := range payload {
		b = append(b, p...)
	}
	return b
}

// Code returns the 16-bit code at the start of a frame (status and echo).
func Code(frame []byte) uint16 {
	if len(frame) < 2 {
		return 0
	}
	return binary.BigEndian.Uint16(frame)
}

// IsACK reports whether frame is a plain ACK of op: [0x00][op_lo], or the
// legacy form with the high bit set.
func IsACK(frame []byte, op uint16) bool {
	c := Code(frame)
	return len(frame) >= 2 && (c == op || c == op|0x8000)
}

// NACK returns the error byte of a [0xFF][echo][err]... frame for op.
func NACK(frame []byte, op uint16) (code byte, ok bool) {
	notNACKForOp := len(frame) < 2 || frame[0] != StatusNACK || frame[1] != byte(op)
	if notNACKForOp {
		return 0, false
	}
	if len(frame) >= 3 {
		code = frame[2]
	}
	return code, true
}

// IsAuthRequired reports a 3-byte reply that ends in 0xFE: the display wants a
// session. It does not check byte 0.
func IsAuthRequired(frame []byte) bool {
	return len(frame) == 3 && frame[2] == StatusAuthRequired
}

// IsIntegrityFailure reports a 3-byte reply that ends in 0xFF: the device could
// not decrypt the command and did not run it. It does not check byte 0.
func IsIntegrityFailure(frame []byte) bool {
	return len(frame) == 3 && frame[2] == 0xFF
}

// IsCompressedFailure reports the 2-byte frame that refuses a compressed
// DIRECT_WRITE_START: {FF FF} on old firmware, {FF 70} on newer.
func IsCompressedFailure(frame []byte) bool {
	return len(frame) == 2 && frame[0] == 0xFF && (frame[1] == 0xFF || frame[1] == byte(CmdDirectWriteStart))
}

// DeepSleep builds 0x0053 with an optional one-shot wake timer (seconds > 0).
func DeepSleep(seconds int) []byte {
	if seconds <= 0 {
		return Frame(CmdDeepSleep)
	}
	return Frame(CmdDeepSleep, be16(uint16(seconds)))
}

// AuthStep1 requests a server challenge.
func AuthStep1() []byte { return Frame(CmdAuthenticate, []byte{0x00}) }

// AuthStep2 proves knowledge of the master key.
func AuthStep2(clientNonce, mac []byte) ([]byte, error) {
	if len(clientNonce) != 16 || len(mac) != 16 {
		return nil, fmt.Errorf("protocol: auth step 2 needs 16-byte nonce and mac, got %d and %d", len(clientNonce), len(mac))
	}
	return Frame(CmdAuthenticate, clientNonce, mac), nil
}

// AuthError carries a non-OK AUTHENTICATE status.
type AuthError struct{ Status byte }

// Error gives the meaning of the status, or its hex value for an unknown status.
func (e *AuthError) Error() string {
	switch e.Status {
	case AuthWrongKey:
		return "authentication failed: wrong encryption key"
	case AuthAlready:
		return "authentication: device already has a session"
	case AuthNotConfig:
		return "authentication: device has no encryption configured"
	case AuthRateLimited:
		return "authentication rate limit exceeded, wait before you try again"
	case AuthV2Required:
		return "authentication: device requires firmware 3.0 security (SEC2)"
	case AuthGeneric:
		return "authentication error: the display refused the request, for example an old challenge or a bad length; try again"
	}
	return fmt.Sprintf("authentication failed with status 0x%02x", e.Status)
}

const (
	authChallengeLen = 23
	authSuccessLen   = 19
)

var defaultDeviceID = []byte{0, 0, 0, 1}

// authEcho gives an error unless frame is an authenticate response of 3 bytes or more.
func authEcho(frame []byte) error {
	if len(frame) < 3 {
		return fmt.Errorf("auth response: %w (%d bytes)", ErrShort, len(frame))
	}
	if c := Code(frame); c != CmdAuthenticate && c != CmdAuthenticate|0x8000 {
		return fmt.Errorf("auth response echo mismatch: 0x%04x", c)
	}
	return nil
}

// ParseAuthChallenge returns the server nonce and device ID of a step-1 reply.
func ParseAuthChallenge(frame []byte) (nonce, deviceID []byte, err error) {
	if err := authEcho(frame); err != nil {
		return nil, nil, err
	}
	if frame[2] != AuthOK {
		return nil, nil, &AuthError{frame[2]}
	}
	if len(frame) < 19 {
		return nil, nil, fmt.Errorf("auth challenge: %w (%d bytes, need 19)", ErrShort, len(frame))
	}
	deviceID = defaultDeviceID
	if len(frame) >= 23 {
		deviceID = frame[19:23]
	}
	return frame[3:19], deviceID, nil
}

// IsAuthChallenge reports a step-1 challenge. Only the length tells it apart
// from a step-2 success, which has the same status byte.
func IsAuthChallenge(frame []byte) bool {
	return len(frame) == authChallengeLen && authEcho(frame) == nil && frame[2] == AuthOK
}

// ParseAuthSuccess returns the 16-byte server proof of a step-2 reply.
func ParseAuthSuccess(frame []byte) ([]byte, error) {
	if err := authEcho(frame); err != nil {
		return nil, err
	}
	if frame[2] != AuthOK {
		return nil, &AuthError{frame[2]}
	}
	if len(frame) != authSuccessLen {
		return nil, fmt.Errorf("auth success has %d bytes, need %d", len(frame), authSuccessLen)
	}
	return frame[3:], nil
}

// ConfigWrite splits a serialized config into the 0x41 frame and 0x42 frames.
// A chunked first frame must carry a full 200 data bytes.
func ConfigWrite(data []byte) (first []byte, rest [][]byte) {
	if len(data) <= ConfigChunkSize {
		return Frame(CmdConfigWrite, data), nil
	}
	first = Frame(CmdConfigWrite, le16(uint16(len(data))), data[:ConfigChunkSize])
	for p := data[ConfigChunkSize:]; len(p) > 0; {
		n := min(len(p), ConfigChunkSize)
		rest = append(rest, Frame(CmdConfigChunk, p[:n]))
		p = p[n:]
	}
	return first, rest
}

// ConfigReader reassembles the chunked 0x40 reply:
// [00 40][chunk:2 LE][total:2 LE on chunk 0][data]. Chunks may come in any order: BlueZ
// notifications reach the client through godbus, which can reorder signals when the reader is
// slow (godbus v5.1.0 default_handler.go:320-337). The reader joins them by chunk number, and
// drops an exact repeat of a chunk.
type ConfigReader struct {
	Total  int
	chunks map[int][]byte
	buf    []byte
}

const maxConfigChunks = 256

// Add consumes one frame. It returns true when the config is complete.
func (r *ConfigReader) Add(frame []byte) (done bool, err error) {
	// Step 1: check the frame.
	if code, ok := NACK(frame, CmdConfigRead); ok {
		return false, fmt.Errorf("config read refused (NACK 0x%02x)", code)
	}
	if !IsACK(frame, CmdConfigRead) || len(frame) < 4 {
		return false, fmt.Errorf("config read: unexpected frame % x", head(frame))
	}
	// Step 2: read the chunk number and data.
	chunk := int(binary.LittleEndian.Uint16(frame[2:]))
	data, total := frame[4:], r.Total
	if chunk == 0 {
		if len(frame) < 6 {
			return false, fmt.Errorf("config read: %w (first chunk)", ErrShort)
		}
		total = int(binary.LittleEndian.Uint16(frame[4:]))
		data = frame[6:]
	}
	// Step 3: keep the chunk by number.
	if err := r.keep(chunk, total, data); err != nil {
		return false, err
	}
	if _, ok := r.chunks[0]; !ok {
		return false, nil
	}
	// Step 4: count the bytes with no gap.
	n, run := 0, 0
	for ; ; run++ {
		c, ok := r.chunks[run]
		if !ok {
			break
		}
		n += len(c)
	}
	if n > r.Total {
		return false, fmt.Errorf("config read: got %d bytes, total is %d", n, r.Total)
	}
	if n < r.Total {
		return false, nil
	}
	// Step 5: join the chunks.
	r.buf = r.buf[:0]
	for i := range run {
		r.buf = append(r.buf, r.chunks[i]...)
	}
	return true, nil
}

// keep stores the data of a chunk. It drops an exact repeat, and fails when the
// chunk comes again with other data.
func (r *ConfigReader) keep(chunk, total int, data []byte) error {
	if r.chunks == nil {
		r.chunks = map[int][]byte{}
	}
	if old, again := r.chunks[chunk]; again {
		if bytes.Equal(old, data) && total == r.Total {
			return nil
		}
		return fmt.Errorf("config read: chunk %d came twice with other data", chunk)
	}
	if len(r.chunks) >= maxConfigChunks {
		return fmt.Errorf("config read: more than %d chunks", maxConfigChunks)
	}
	r.chunks[chunk], r.Total = slices.Clone(data), total
	return nil
}

// Bytes returns the reassembled config.
func (r *ConfigReader) Bytes() []byte { return r.buf }

// DirectWriteStartCompressed builds [00 70][size:4 LE][first zlib bytes] and
// returns the bytes that did not fit. maxStart counts the whole frame.
func DirectWriteStartCompressed(uncompressedSize int, compressed []byte, maxStart int) (start, rest []byte) {
	n := min(len(compressed), maxStart-6)
	return Frame(CmdDirectWriteStart, le32(uint32(uncompressedSize)), compressed[:n]), compressed[n:]
}

// DirectWriteEnd builds [00 72][refresh] with an optional [etag:4 BE].
func DirectWriteEnd(refresh byte, etag *uint32) []byte {
	if etag == nil {
		return Frame(CmdDirectWriteEnd, []byte{refresh})
	}
	return Frame(CmdDirectWriteEnd, []byte{refresh}, be32(*etag))
}

// PipePartial is the geometry appended to a partial 0x80 START.
type PipePartial struct {
	OldEtag    uint32
	X, Y, W, H uint16
}

// PipeStart builds the 0x80 START and negotiation request. A partial START
// needs a nonzero old etag: the firmware refuses etag 0 (NACK 0x05).
func PipeStart(compressed bool, window, ackEvery byte, maxFrame uint16, totalSize uint32, partial *PipePartial) ([]byte, error) {
	if partial != nil && partial.OldEtag == 0 {
		return nil, errors.New("protocol: a partial pipe START needs a nonzero old etag")
	}
	var flags byte
	if compressed {
		flags |= PipeFlagCompressed
	}
	if partial != nil {
		flags |= PipeFlagPartial
	}
	b := Frame(CmdPipeWriteStart, []byte{PipeVersion, flags, window, ackEvery}, le16(maxFrame), le32(totalSize))
	if partial != nil {
		b = append(b, le32(partial.OldEtag)...)
		for _, v := range []uint16{partial.X, partial.Y, partial.W, partial.H} {
			b = append(b, le16(v)...)
		}
	}
	return b, nil
}

// PipeData builds [00 81][seq][data].
func PipeData(seq byte, chunk []byte) []byte { return Frame(CmdPipeWriteData, []byte{seq}, chunk) }

// PipeEnd builds [00 82][refresh] with an optional [etag:4 BE].
func PipeEnd(refresh byte, etag *uint32) []byte {
	if etag == nil {
		return Frame(CmdPipeWriteEnd, []byte{refresh})
	}
	return Frame(CmdPipeWriteEnd, []byte{refresh}, be32(*etag))
}

// PipeLimits is the device side of a 0x80 ACK.
type PipeLimits struct {
	Version, MaxWindow, MaxACKEvery byte
	MaxFrame                        uint16
	Flags                           byte
}

// ParsePipeStart parses a 0x80 reply. On a NACK it returns ok=false and the
// error byte.
func ParsePipeStart(frame []byte) (lim PipeLimits, ok bool, nack byte, err error) {
	if len(frame) < 2 {
		return lim, false, 0, ErrShort
	}
	if c, isNack := NACK(frame, CmdPipeWriteStart); isNack {
		return lim, false, c, nil
	}
	if frame[0] != 0x00 || frame[1] != 0x80 {
		return lim, false, 0, fmt.Errorf("unexpected pipe START echo % x", head(frame))
	}
	if len(frame) < 8 {
		return lim, false, 0, fmt.Errorf("pipe START ACK: %w (%d bytes, need 8)", ErrShort, len(frame))
	}
	return PipeLimits{frame[2], frame[3], frame[4], binary.LittleEndian.Uint16(frame[5:]), frame[7]}, true, 0, nil
}

// Pipe frame kinds during a transfer.
const (
	PipeOther = iota
	PipeACK
	PipeNACK
	PipeEndACK
	PipeEndNACK
)

// ClassifyPipe sorts an inbound frame during a pipe transfer.
func ClassifyPipe(f []byte) int {
	switch {
	case len(f) >= 7 && f[0] == 0x00 && f[1] == 0x81:
		return PipeACK
	case len(f) >= 8 && f[0] == 0xFF && f[1] == 0x81:
		return PipeNACK
	case len(f) >= 2 && f[0] == 0x00 && f[1] == 0x82:
		return PipeEndACK
	case len(f) >= 2 && f[0] == 0xFF && f[1] == 0x82:
		return PipeEndNACK
	}
	return PipeOther
}

// ParsePipeACK parses [00 81][highest_seen][mask:4 LE]. Call it only on a
// frame that ClassifyPipe reports as PipeACK.
func ParsePipeACK(f []byte) (highest byte, mask uint32) {
	return f[2], binary.LittleEndian.Uint32(f[3:])
}

// ParsePipeNACK parses [FF 81][err][highest_seen][mask:4 LE].
func ParsePipeNACK(f []byte) (code, highest byte, mask uint32) {
	return f[2], f[3], binary.LittleEndian.Uint32(f[4:])
}

// AckedIndexes resolves a mod-256 SACK against the lowest unacked absolute
// index and calls fn for every absolute index it marks received.
func AckedIndexes(highest byte, mask uint32, windowBase int, fn func(int)) {
	delta := (int(highest) - windowBase%256 + 256) % 256
	if delta > 128 {
		delta -= 256
	}
	h := windowBase + delta
	if h >= 0 {
		fn(h)
	}
	for i := range 32 {
		if mask&(1<<i) != 0 && h-1-i >= 0 {
			fn(h - 1 - i)
		}
	}
}

func be16(v uint16) []byte { return binary.BigEndian.AppendUint16(nil, v) }
func be32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
func le16(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

// head gives the first 3 bytes of f at most, for an error text. The rest can hold a key.
func head(f []byte) []byte { return f[:min(len(f), 3)] }
