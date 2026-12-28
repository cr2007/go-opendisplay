package opendisplay

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
)

type fakeFW struct {
	t     *testing.T
	key   []byte
	notes chan []byte
	sess  *session
	sn    []byte
	sec2  *fakeSec2

	pipe             bool
	maxWindow        byte
	maxACK           byte
	maxFrame         uint16
	selective        bool
	refuseCompressed bool
	startNACK        []byte
	noSHA            bool
	pipeBusy         int
	authFails        int
	authError        bool
	loseACKs         int
	gate             byte
	refreshNACK      bool
	deviceNACK       byte
	dropLink         bool
	refreshFails     byte
	strayChallenge   bool
	notConfig        bool
	nackData         bool
	legacyACK        bool
	autoEnd          bool
	panel            fwsim.Panel
	directActive     bool
	window           int
	dead             bool
	startNACKs       int
	drop             func(idx, attempt int) bool
	attempts         map[int]int

	compressed   bool
	partial      bool
	pipeOpen     bool
	total        int
	raw          []byte
	refresh      int
	etag         []byte
	image        []byte
	writes       int
	wireBytes    int
	plain        int
	pipeStarts   int
	directStarts int
	partials     int
	partialRect  image.Rectangle
	cfgFrames    [][]byte
	cfg          []byte
	cfgReads     int
	cfgLink      func(read int, frames [][]byte) [][]byte
	cfgW         fwsim.ConfigWrite
	saves        int
	reboots      int

	nEff, sinceACK, ooo, nextIdx, highest int
	gapOpen                               bool
	got                                   map[int][]byte
}

// newFakeFW gives a fake 2.x display of 800x480 with no key and the pipe off.
func newFakeFW(t *testing.T) *fakeFW {
	return &fakeFW{t: t, notes: make(chan []byte, 4096), maxWindow: 32, maxACK: 8, maxFrame: 244, selective: true, refresh: -2, panel: fwsim.Panel{W: 800, H: 480}}
}

func (f *fakeFW) Notifications() <-chan []byte { return f.notes }
func (f *fakeFW) MaxFrame() int                { return protocol.DefaultMaxFrame }
func (f *fakeFW) Close() error                 { return nil }

// reply queues frame for the client: sealed in a session, except a plaintext
// opcode. With no sec2 and no seal, legacyACK turns a first 0x00 into 0x80.
func (f *fakeFW) reply(frame []byte) {
	if f.sec2 != nil {
		f.notes <- f.sec2.seal(frame)
		return
	}
	code := protocol.Code(frame)
	sealed := f.sess != nil && code != protocol.CmdFirmwareVersion && code != protocol.CmdAuthenticate
	if sealed {
		frame = f.sess.seal(frame)
	} else if f.legacyACK && frame[0] == 0x00 {
		frame = append([]byte{0x80}, frame[1:]...)
	}
	f.notes <- frame
}

// Write runs one client frame as firmware 2.27.1 does, or as 3.x with sec2
// set, and queues the replies.
func (f *fakeFW) Write(frame []byte, _ bool) error {
	// Step 1: Drop the link, or count the frame and queue a stray challenge.
	if f.dropLink {
		f.dropLink = false
		close(f.notes)
		return errors.New("fake: link closed")
	}
	f.writes++
	f.wireBytes += len(frame)
	if f.strayChallenge {
		f.strayChallenge = false
		f.notes <- append(append([]byte{0x00, 0x50, protocol.AuthOK}, bytes.Repeat([]byte{0x5B}, 16)...), 0, 0, 0, 1)
	}
	op := protocol.Code(frame)
	clearOp := op == protocol.CmdAuthenticate || op == protocol.CmdFirmwareVersion
	encrypted := !f.notConfig && !clearOp
	if f.sec2 != nil {
		if frame = f.sec2.write(f.t, f.notes, frame); frame == nil {
			return nil
		}
	} else if f.sess != nil && encrypted {
		pt, err := f.sess.open(frame)
		if err != nil {
			f.notes <- []byte{0x00, byte(op), 0xFF}
			return nil
		}
		frame = pt
	} else if f.key != nil && encrypted {
		f.plain++
		f.notes <- []byte{0x00, byte(op), protocol.StatusAuthRequired}
		return nil
	}
	gated := f.gate != 0 && !clearOp && op != protocol.CmdReboot
	if gated {
		f.reply([]byte{0xFF, byte(op), f.gate})
		return nil
	}
	p := frame[2:]
	switch op {
	case protocol.CmdFirmwareVersion:
		major := byte(2)
		if f.sec2 != nil {
			major = 3
		}
		if f.noSHA {
			f.reply([]byte{0x00, 0x43, major, 27, 0, 1})
			return nil
		}
		f.reply(fwsim.FirmwareVersion(major, 27, 1))
	case protocol.CmdAuthenticate:
		f.auth(p)
	case protocol.CmdDirectWriteStart:
		f.directStarts++
		if f.startNACK != nil {
			f.reply(f.startNACK)
			return nil
		}
		if !f.panel.DirectStartOK(p) {
			f.reply([]byte{0xFF, 0x70})
			return nil
		}
		f.raw, f.compressed, f.directActive, f.pipeOpen = nil, len(p) > 0, true, false
		if f.compressed {
			if f.refuseCompressed {
				f.reply([]byte{0xFF, 0x70})
				return nil
			}
			f.total = int(binary.LittleEndian.Uint32(p))
			f.raw = append(f.raw, p[4:]...)
		}
		f.reply([]byte{0x00, 0x70})
	case protocol.CmdDirectWriteData:
		if !f.directActive {
			return nil
		}
		f.raw = append(f.raw, p...)
		size := f.panel.Bytes()
		complete := f.autoEnd && size > 0 && !f.compressed && len(f.raw) >= size
		if complete {
			f.raw = f.raw[:size]
			f.finish(nil, 0x72)
			return nil
		}
		f.reply([]byte{0x00, 0x71})
	case protocol.CmdDirectWriteEnd:
		if f.directActive {
			f.finish(p, 0x72)
		}
	case protocol.CmdPipeWriteStart:
		f.pipeStart(p)
	case protocol.CmdPipeWriteData:
		f.pipeData(p)
	case protocol.CmdPipeWriteEnd:
		f.pipeEnd(p)
	case protocol.CmdConfigRead:
		f.cfgReads++
		frames := fwsim.ConfigRead(f.cfg)
		if f.cfgLink != nil {
			frames = f.cfgLink(f.cfgReads, frames)
		}
		for _, c := range frames {
			f.reply(c)
		}
	case protocol.CmdConfigWrite, protocol.CmdConfigChunk:
		f.cfgFrames = append(f.cfgFrames, append([]byte(nil), frame...))
		reply, cfg, saved := f.cfgW.Add(op, p)
		if saved {
			f.saves++
			f.cfg, f.sess = cfg, nil
			c, err := config.Parse(cfg, false)
			f.notConfig = f.sec2 == nil && err == nil && c.Security == nil
		}
		f.reply(reply)
	case protocol.CmdReboot:
		f.reboots++
	case protocol.CmdReadMSD:
		f.reply(append([]byte{0x00, 0x44}, bytes.Repeat([]byte{0x5A}, 16)...))
	case protocol.CmdConfigClear:
		f.cfg, f.notConfig = nil, f.sec2 == nil
		f.reply(fwsim.ACK(op))
	case protocol.CmdPowerOff:
		f.reply([]byte{0xFF, byte(op), 0x00, 0x00})
	case protocol.CmdLEDActivate, protocol.CmdLEDStop, protocol.CmdBuzzer:
		if f.deviceNACK == 0 {
			f.reply(fwsim.ACK(op))
			break
		}
		f.reply([]byte{0xFF, byte(op), f.deviceNACK, 0x00})
	default:
		f.t.Errorf("fake firmware: unexpected opcode 0x%04x", op)
	}
	return nil
}

// auth answers a 0x50 frame: the challenge, the session proof for the key, or
// a refusal.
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
	if f.authError {
		f.reply([]byte{0x00, 0x50, protocol.AuthGeneric})
		return
	}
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

// refreshReply gives the refresh result: success, a timeout when refreshFails
// is 1, or a NACK of echo when refreshNACK is set.
func (f *fakeFW) refreshReply(echo byte) []byte {
	if f.refreshNACK {
		return []byte{0xFF, echo}
	}
	return []byte{0x00, 0x73 + f.refreshFails}
}

// finish ends an upload: it keeps the image and the etag of end, then queues
// the END ACK of echo and the refresh result. Bad compressed data gets a NACK.
func (f *fakeFW) finish(end []byte, echo byte) {
	f.directActive = false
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
	f.refresh = -1
	if len(end) > 0 {
		f.refresh = int(end[0])
	}
	f.etag = fwsim.EndEtag(f.etag, end, f.refreshFails == 0)
	f.reply([]byte{0x00, echo})
	f.reply(f.refreshReply(echo))
}

func (f *fakeFW) pipeStart(p []byte) {
	f.pipeStarts++
	if !f.pipe {
		return
	}
	if f.pipeBusy > 0 {
		f.pipeBusy--
		f.reply([]byte{0xFF, 0x80, protocol.StartNACKPanelBusy, 0x00})
		return
	}
	f.directActive, f.pipeOpen = false, false
	flags, w, n := p[1], p[2], p[3]
	f.compressed, f.partial = flags&protocol.PipeFlagCompressed != 0, flags&protocol.PipeFlagPartial != 0
	if f.compressed && f.refuseCompressed {
		f.reply([]byte{0xFF, 0x80, protocol.PipeStartNACKCompr, 0x00})
		return
	}
	if code := f.panel.PipeStartNACK(p, f.etag); code != 0 {
		if f.partial && fwsim.StartNACKClearsEtag(code) {
			f.etag = nil
		}
		f.startNACKs++
		f.reply(fwsim.StartNACK(code))
		return
	}
	f.total = int(binary.LittleEndian.Uint32(p[6:]))
	if f.partial {
		g := func(i int) int { return int(binary.LittleEndian.Uint16(p[14+2*i:])) }
		f.partials++
		f.partialRect = image.Rect(g(0), g(1), g(0)+g(2), g(1)+g(3))
	}
	weff := max(1, min(int(w), int(f.maxWindow), 32))
	f.nEff = max(1, min(int(n), int(f.maxACK), weff))
	f.window, f.dead, f.pipeOpen = weff, false, true
	f.raw, f.got, f.sinceACK, f.ooo, f.nextIdx, f.highest, f.gapOpen = nil, map[int][]byte{}, 0, 0, 0, -1, false
	f.attempts = map[int]int{}
	f.reply(fwsim.PipeStartACK(f.maxWindow, f.maxACK, f.maxFrame, f.selective, f.partial))
}

func (f *fakeFW) pipeData(p []byte) {
	if f.dead || !f.pipeOpen {
		return
	}
	data := p[1:]
	v, idx := fwsim.Classify(p[0], f.nextIdx, f.window)
	switch {
	case f.nackData:
		f.nackData = false
		f.nack(fwsim.DataNACKSize)
		return
	case len(data) > fwsim.MaxChunk:
		f.nack(fwsim.DataNACKSize)
		return
	case v == fwsim.Violation:
		f.nack(fwsim.DataNACKWindow)
		return
	case v == fwsim.Duplicate:
		f.gapACK()
		return
	}
	// Step 1: Drop a chunk as drop says; keep or ACK one that is out of order.
	f.attempts[idx]++
	if f.drop != nil && f.drop(idx, f.attempts[idx]) {
		return
	}
	if idx != f.nextIdx {
		if _, dup := f.got[idx]; !dup && f.selective {
			f.got[idx] = append([]byte(nil), data...)
		}
		f.highest = max(f.highest, idx)
		f.gapACK()
		f.gapOpen = true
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
		f.sinceACK++
	}
	if len(f.got) == 0 {
		f.gapOpen = false
	}
	rawComplete := !f.compressed && !f.partial && len(f.raw) >= f.total
	if rawComplete {
		f.pipeOpen = false
		f.ack()
		f.image, f.refresh = f.raw, -1
		f.etag = fwsim.EndEtag(f.etag, nil, f.refreshFails == 0)
		f.reply([]byte{0x00, 0x82})
		f.reply(f.refreshReply(0x82))
		return
	}
	if f.sinceACK >= f.nEff {
		f.ack()
	}
}

// pipeEnd answers a pipe END: a NACK with no open pipe, after a data NACK and
// for missing chunks. A partial END drops the old etag in each case.
func (f *fakeFW) pipeEnd(end []byte) {
	open := f.pipeOpen && !f.dead
	f.pipeOpen = false
	if !open {
		f.reply([]byte{0xFF, 0x82})
		return
	}
	f.ack()
	if f.partial {
		f.etag = nil
	}
	incomplete := len(f.got) > 0 || !f.compressed && len(f.raw) < f.total
	if incomplete {
		f.reply([]byte{0xFF, 0x82})
		return
	}
	f.finish(end, 0x82)
}

// gapACK sends an ACK for a chunk that is out of order or old: at once with no
// open gap, else only for each nEff of them.
func (f *fakeFW) gapACK() {
	f.ooo++
	if !f.gapOpen || f.ooo >= f.nEff {
		f.ack()
	}
}

// ack sends the position, after the first chunk. loseACKs of them get lost.
func (f *fakeFW) ack() {
	if f.highest < 0 {
		return
	}
	f.sinceACK, f.ooo = 0, 0
	if f.loseACKs > 0 {
		f.loseACKs--
		return
	}
	f.reply(fwsim.DataACK(f.position()))
}

// nack queues a data NACK with code and stops the pipe. A partial pipe drops
// the etag.
func (f *fakeFW) nack(code byte) {
	f.dead = true
	if f.partial {
		f.etag = nil
	}
	h, m := f.position()
	f.reply(fwsim.DataNACK(code, h, m))
}

// position gives the highest chunk index and the mask of the 32 chunks below
// it that arrived.
func (f *fakeFW) position() (highest byte, mask uint32) {
	for i := range 32 {
		j := f.highest - 1 - i
		received := j >= 0 && (j < f.nextIdx || f.got[j] != nil)
		if received {
			mask |= 1 << i
		}
	}
	return byte(max(f.highest, 0) % 256), mask
}
