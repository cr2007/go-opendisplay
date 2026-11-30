package opendisplay

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"testing"

	"github.com/cr2007/go-opendisplay/protocol"
)

// fakeFW emulates 2.x firmware on the far side of a Transport: the 0x0050
// handshake, AES-CCM frames, direct write (0x70..0x72) and the pipe
// (0x80..0x82) with SACKs, out-of-order buffering and auto-complete.
type fakeFW struct {
	t     *testing.T
	key   []byte // nil: encryption off
	notes chan []byte
	sess  *session
	sn    []byte    // server nonce of the open challenge
	sec2  *fakeSec2 // set: firmware 3.x with SEC2 instead of the 2.x handshake

	pipe             bool
	maxWindow        byte
	maxACK           byte
	maxFrame         uint16
	selective        bool
	refuseCompressed bool
	startNACK        []byte // reply to every direct write START, if set
	authFails        int    // reject this many next handshakes (rate limited)
	dropLink         bool   // the next write fails and the link closes
	strayChallenge   bool   // a late step-1 challenge comes before the next reply
	notConfig        bool   // encryption off: the handshake gets 00 50 03
	// drop reports whether to lose a pipe data frame (abs index, attempt n).
	drop     func(idx, attempt int) bool
	attempts map[int]int

	// received state
	compressed   bool
	total        int
	raw          []byte // bytes as sent (zlib or panel bytes)
	refresh      int    // last END refresh byte, -1 if auto-completed
	etag         []byte
	image        []byte // decoded panel bytes of the last finished transfer
	writes       int
	plain        int // plaintext commands seen while a key is set
	pipeStarts   int
	directStarts int
	partials     int             // partial pipe STARTs accepted
	partialRect  image.Rectangle // geometry of the last partial START

	// pipe state
	nEff, sinceACK, ooo, nextIdx, highest int
	gapOpen                               bool
	got                                   map[int][]byte
}

func newFakeFW(t *testing.T) *fakeFW {
	return &fakeFW{t: t, notes: make(chan []byte, 4096), maxWindow: 32, maxACK: 8, maxFrame: 244, selective: true, refresh: -2}
}

func (f *fakeFW) Notifications() <-chan []byte { return f.notes }
func (f *fakeFW) MaxFrame() int                { return protocol.DefaultMaxFrame }
func (f *fakeFW) Close() error                 { return nil }

// reply seals with the fake's own session, so the nonce is session_id ||
// a reply counter from 0, as in firmware encryptResponse (encryption.cpp:810-814).
func (f *fakeFW) reply(frame []byte) {
	if f.sec2 != nil {
		f.notes <- f.sec2.seal(frame)
		return
	}
	code := protocol.Code(frame)
	if f.sess != nil && code != protocol.CmdFirmwareVersion && code != protocol.CmdAuthenticate {
		frame = f.sess.seal(frame)
	}
	f.notes <- frame
}

func (f *fakeFW) Write(frame []byte, _ bool) error {
	if f.dropLink {
		f.dropLink = false
		close(f.notes)
		return errors.New("fake: link closed")
	}
	f.writes++
	if f.strayChallenge {
		f.strayChallenge = false
		f.notes <- append(append([]byte{0x00, 0x50, protocol.AuthOK}, bytes.Repeat([]byte{0x5B}, 16)...), 0, 0, 0, 1)
	}
	op := protocol.Code(frame)
	if f.sec2 != nil {
		if frame = f.sec2.write(f.t, f.notes, frame); frame == nil {
			return nil
		}
	} else if f.sess != nil && op != protocol.CmdAuthenticate && op != protocol.CmdFirmwareVersion {
		pt, err := f.sess.open(frame)
		if err != nil {
			f.notes <- []byte{0x00, byte(op), 0xFF} // integrity failure, not executed
			return nil
		}
		frame = pt
	} else if f.key != nil && op != protocol.CmdAuthenticate && op != protocol.CmdFirmwareVersion {
		f.plain++
		f.notes <- []byte{0x00, byte(op), protocol.StatusAuthRequired}
		return nil
	}
	p := frame[2:]
	switch op {
	case protocol.CmdFirmwareVersion:
		sha := []byte("0123456789abcdef0123456789abcdef01234567")
		major := byte(2)
		if f.sec2 != nil {
			major = 3
		}
		f.reply(append(append([]byte{0x00, 0x43, major, 27, byte(len(sha))}, sha...), 1))
	case protocol.CmdAuthenticate:
		f.auth(p)
	case protocol.CmdDirectWriteStart:
		f.directStarts++
		if f.startNACK != nil {
			f.notes <- f.startNACK
			return nil
		}
		f.raw, f.compressed = nil, len(p) > 0
		if f.compressed {
			if f.refuseCompressed {
				f.notes <- []byte{0xFF, 0x70}
				return nil
			}
			f.total = int(binary.LittleEndian.Uint32(p))
			f.raw = append(f.raw, p[4:]...)
		}
		f.reply([]byte{0x00, 0x70})
	case protocol.CmdDirectWriteData:
		f.raw = append(f.raw, p...)
		f.reply([]byte{0x00, 0x71})
	case protocol.CmdDirectWriteEnd:
		f.finish(p, 0x72)
	case protocol.CmdPipeWriteStart:
		f.pipeStart(p)
	case protocol.CmdPipeWriteData:
		f.pipeData(p)
	case protocol.CmdPipeWriteEnd:
		f.ack() // tail flush
		f.finish(p, 0x82)
	default:
		f.t.Errorf("fake firmware: unexpected opcode 0x%04x", op)
	}
	return nil
}

func (f *fakeFW) auth(p []byte) {
	if f.notConfig {
		f.reply([]byte{0x00, 0x50, protocol.AuthNotConfig})
		return
	}
	if len(p) == 1 && f.authFails > 0 {
		f.authFails--
		f.reply([]byte{0x00, 0x50, protocol.AuthRateLimited})
		return
	}
	if len(p) == 1 {
		f.sn = bytes.Repeat([]byte{0x5A}, 16)
		f.reply(append(append([]byte{0x00, 0x50, protocol.AuthOK}, f.sn...), 0, 0, 0, 1))
		return
	}
	cn, mac := p[:16], p[16:32]
	dev := []byte{0, 0, 0, 1}
	if !bytes.Equal(mac, cmac(f.key, f.sn, cn, dev)) {
		f.reply([]byte{0x00, 0x50, protocol.AuthWrongKey})
		return
	}
	s, err := newSession(f.key, cn, f.sn, dev)
	if err != nil {
		f.t.Fatal(err)
	}
	f.reply(append([]byte{0x00, 0x50, protocol.AuthOK}, cmac(s.key, f.sn, cn, dev)...))
	f.sess = s
}

// finish decodes the transfer and sends END ACK and the refresh notice.
func (f *fakeFW) finish(end []byte, echo byte) {
	data := f.raw
	if f.compressed {
		r, err := zlib.NewReader(bytes.NewReader(f.raw))
		if err == nil {
			data, err = io.ReadAll(r)
		}
		if err != nil || len(data) != f.total {
			f.reply([]byte{0xFF, echo})
			return
		}
	}
	f.image = data
	f.refresh, f.etag = -1, nil // a frame without an etag clears the displayed one
	if len(end) > 0 {
		f.refresh = int(end[0])
		if len(end) > 1 {
			f.etag = end[1:]
		}
	}
	f.reply([]byte{0x00, echo})
	f.reply([]byte{0x00, 0x73})
}

func (f *fakeFW) pipeStart(p []byte) {
	f.pipeStarts++
	if !f.pipe {
		return // firmware without pipe stays silent
	}
	flags, w, n := p[1], p[2], p[3]
	f.compressed = flags&protocol.PipeFlagCompressed != 0
	if f.compressed && f.refuseCompressed {
		f.reply([]byte{0xFF, 0x80, protocol.PipeStartNACKCompr, 0x00})
		return
	}
	f.total = int(binary.LittleEndian.Uint32(p[6:]))
	if flags&protocol.PipeFlagPartial != 0 {
		old, g := binary.LittleEndian.Uint32(p[10:]), func(i int) int { return int(binary.LittleEndian.Uint16(p[14+2*i:])) }
		if old == 0 || len(f.etag) != 4 || binary.BigEndian.Uint32(f.etag) != old {
			f.etag = nil // every NACK clears the displayed etag
			f.reply([]byte{0xFF, 0x80, protocol.PipeStartNACKEtag, 0x00})
			return
		}
		f.partials++
		f.partialRect = image.Rect(g(0), g(1), g(0)+g(2), g(1)+g(3))
	}
	weff := max(1, min(int(w), int(f.maxWindow), 32))
	f.nEff = max(1, min(int(n), int(f.maxACK), weff))
	f.raw, f.got, f.sinceACK, f.ooo, f.nextIdx, f.highest, f.gapOpen = nil, map[int][]byte{}, 0, 0, 0, -1, false
	f.attempts = map[int]int{}
	var sel byte
	if f.selective {
		sel = 1
	}
	f.reply([]byte{0x00, 0x80, protocol.PipeVersion, f.maxWindow, f.maxACK, byte(f.maxFrame), byte(f.maxFrame >> 8), sel})
}

func (f *fakeFW) pipeData(p []byte) {
	seq, data := int(p[0]), p[1:]
	delta := (seq - f.nextIdx%256 + 256) % 256
	if delta > 128 {
		f.ack() // duplicate of an old chunk: ACK at once
		return
	}
	idx := f.nextIdx + delta
	f.attempts[idx]++
	if f.drop != nil && f.drop(idx, f.attempts[idx]) {
		return
	}
	if idx != f.nextIdx {
		// Out of order. Firmware rule: buffer it (if selective), then send a
		// gap ACK when the gap opens and one per nEff later arrivals.
		if _, dup := f.got[idx]; !dup && f.selective && idx < f.nextIdx+33 {
			f.got[idx] = append([]byte(nil), data...)
		}
		f.highest = max(f.highest, idx) // firmware updates highest_seen either way
		if !f.gapOpen {
			f.gapOpen = true
			f.ack()
		} else if f.ooo++; f.ooo >= f.nEff {
			f.ack()
		}
		return
	}
	f.got[idx] = append([]byte(nil), data...)
	f.highest = max(f.highest, idx)
	for {
		c, ok := f.got[f.nextIdx]
		if !ok {
			break
		}
		f.raw = append(f.raw, c...)
		delete(f.got, f.nextIdx)
		f.nextIdx++
		f.sinceACK++ // drained frames count toward the cadence
	}
	if len(f.got) == 0 {
		f.gapOpen = false
	}
	if !f.compressed && len(f.raw) >= f.total {
		f.ack()
		f.image, f.refresh, f.etag = f.raw, -1, nil
		f.reply([]byte{0x00, 0x82})
		f.reply([]byte{0x00, 0x73})
		return
	}
	if f.sinceACK >= f.nEff {
		f.ack()
	}
}

// ack sends a SACK: highest seen, and mask bit i for chunk highest-1-i.
func (f *fakeFW) ack() {
	if f.highest < 0 {
		return
	}
	var mask uint32
	for i := range 32 {
		j := f.highest - 1 - i
		if j >= 0 && (j < f.nextIdx || f.got[j] != nil) {
			mask |= 1 << i
		}
	}
	f.sinceACK, f.ooo = 0, 0
	f.reply(binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, byte(f.highest % 256)}, mask))
}
