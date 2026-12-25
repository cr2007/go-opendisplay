// Package opendisplaytest gives a fake OpenDisplay firmware for app tests.
//
// A test runs the real [opendisplay.Device] (Send, Update) on it and reads
// what went over the link: the refresh kind, the partial rectangle, the
// frames and the wire bytes of each upload. It answers the commands of an
// upload, the config, the firmware version, the manufacturer data and the
// buzzer (a config write replaces the config of later reads), and gives no reply to any other opcode. When the config has a display,
// the fake also checks the sizes and the partial rectangle of a START, as the
// firmware does.
//
// The fake has no encryption until [Display.SetKey] gives it a key. With a key
// it acts as a claimed firmware 3.x display: it opens a SEC2 session, takes
// sealed commands only and answers key rotate and unclaim. [Display.ClaimMode]
// makes it an unclaimed 3.x display that takes a claim, and [Display.ClaimCode]
// gives the code that it shows. It has no button claim, no 2.x session and no
// session expiry.
package opendisplaytest

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"sync"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/internal/sec2wire"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Fault is an error that the fake gives during one upload.
type Fault int

// Fault values.
const (
	NoFault      Fault = iota
	LinkDrop           // the link drops at the first data frame; the frame does not show
	LostEndACK         // the frame shows, then the link drops before the END ack
	RefreshError       // the frame shows, then the refresh fails (0x74)
	PanelBusy          // the display refuses the START: the panel is busy
)

// Upload is one image upload: a START that the display took or refused with a fault.
type Upload struct {
	Partial    bool            // a partial refresh (pipe with a partial rectangle)
	Rect       image.Rectangle // the partial rectangle
	Pipe       bool            // pipe write, else direct write
	Compressed bool
	Refresh    int  // the refresh mode of the END frame, or -1 for an auto end
	Frames     int  // frames from the START to the refresh reply
	WireBytes  int  // bytes of those frames
	Shown      bool // the upload ended, also after a refresh fault; END checks no byte count
	Fault      Fault
}

// Display is a fake display. It keeps its state (the etag of the shown frame)
// over links, so a test can drop the link and connect again.
type Display struct {
	mu      sync.Mutex
	cfg     []byte
	panel   fwsim.Panel
	etag    []byte
	faults  map[int]Fault
	uploads []Upload
	link    *link
	sec     *fwsim.SEC2
	written []byte
	total   int
}

// New gives a fake display with the configuration cfg.
func New(cfg *config.Config) (*Display, error) {
	raw, err := config.Serialize(cfg)
	if err != nil {
		return nil, err
	}
	return &Display{cfg: raw, panel: fwsim.PanelOf(cfg), faults: map[int]Fault{}}, nil
}

// SetKey makes the display a claimed firmware 3.x display with the 16-byte
// device key, or removes the encryption when key is nil. Call it before
// [Display.Connect].
func (d *Display) SetKey(key []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch len(key) {
	case 0:
		d.sec = nil
	case 16:
		d.sec = &fwsim.SEC2{Key: bytes.Clone(key), UID: []byte("fakeuid1"), State: sec2wire.StateClaimed}
	default:
		return errors.New("opendisplaytest: a key has 16 bytes")
	}
	return nil
}

// ClaimMode makes the display an unclaimed firmware 3.x display in claim mode.
// A claim gives it a new key. When refuse is not 0, the display refuses
// CONFIRM with that SEC2 code and stays unclaimed.
func (d *Display) ClaimMode(refuse byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sec = &fwsim.SEC2{UID: []byte("fakeuid1"), Refuse: refuse}
}

// ClaimCode gives the 6-digit code that the display shows after the NONCE of
// a claim, or "".
func (d *Display) ClaimCode() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sec == nil {
		return ""
	}
	return d.sec.Code
}

// Connect gives a new link to the display, for [opendisplay.Open] with a nil
// key, or with the key of [Display.SetKey]. A new link has no session.
func (d *Display) Connect() opendisplay.Transport {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sec != nil {
		d.sec.Session, d.sec.Body = nil, nil
	}
	d.link = &link{d: d, notes: make(chan []byte, 4096)}
	return d.link
}

// Fail makes upload n (counted from 1 over all links) give fault f.
func (d *Display) Fail(n int, f Fault) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.faults[n] = f
}

// Uploads gives a copy of all uploads so far.
func (d *Display) Uploads() []Upload {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]Upload(nil), d.uploads...)
}

var errClosed = errors.New("opendisplaytest: link closed")

type link struct {
	d      *Display
	notes  chan []byte
	closed bool

	cur                     *Upload
	wire                    int
	total, got, nEff, since int
	next, win               int
}

func (l *link) Notifications() <-chan []byte { return l.notes }
func (l *link) MaxFrame() int                { return protocol.DefaultMaxFrame }

// Close closes the notification channel. A second call does nothing.
func (l *link) Close() error {
	l.d.mu.Lock()
	defer l.d.mu.Unlock()
	l.drop()
	return nil
}

// drop closes the link one time. The caller holds l.d.mu.
func (l *link) drop() {
	if !l.closed {
		l.closed = true
		close(l.notes)
	}
}

// reply queues frame for the client, sealed when a session is open.
func (l *link) reply(frame []byte) {
	if l.d.sec != nil {
		frame = l.d.sec.Seal(frame)
	}
	l.notes <- frame
}

// Write answers one frame as the display does and records the upload. It
// fails when the link is closed. It ignores an END with no open direct upload.
func (l *link) Write(frame []byte, _ bool) error {
	// Step 1: count the frame of the open upload.
	l.d.mu.Lock()
	defer l.d.mu.Unlock()
	if l.closed {
		return errClosed
	}
	l.wire = len(frame)
	if l.cur != nil {
		l.cur.Frames++
		l.cur.WireBytes += l.wire
	}
	// Step 2: with a key, run the SEC2 layer and open the seal.
	if l.d.sec != nil {
		var err error
		if frame, err = l.d.sec.Write(l.notes, frame); frame == nil {
			return err
		}
	}
	// Step 3: answer the command.
	op, p := protocol.Code(frame), frame[2:]
	switch op {
	case protocol.CmdFirmwareVersion:
		l.reply(fwsim.FirmwareVersion(3, 0, 1))
	case protocol.CmdConfigRead:
		for _, c := range fwsim.ConfigRead(l.d.cfg) {
			l.reply(c)
		}
	case protocol.CmdReadMSD:
		l.reply(append([]byte{0x00, 0x44}, fwsim.MSD()...))
	case protocol.CmdDirectWriteStart:
		l.directStart(frame)
	case protocol.CmdDirectWriteData:
		l.data(len(p))
	case protocol.CmdDirectWriteEnd:
		directUpload := l.cur != nil && !l.cur.Pipe
		if directUpload {
			l.end(p, 0x72)
		}
	case protocol.CmdPipeWriteStart:
		l.pipeStart(frame)
	case protocol.CmdPipeWriteData:
		l.pipeData(p)
	case protocol.CmdPipeWriteEnd:
		l.ack()
		l.end(p, 0x82)
	case protocol.CmdConfigWrite, protocol.CmdConfigChunk:
		l.configWrite(op, p)
		l.reply(fwsim.ACK(op))
	case protocol.CmdConfigClear, protocol.CmdBuzzer:
		l.reply(fwsim.ACK(op))
	case protocol.CmdReboot:
		l.d.etag = nil
		l.drop()
	}
	return nil
}

// configWrite stores the config of a write, after its last chunk. It ignores a
// chunk with no open write.
func (l *link) configWrite(op uint16, p []byte) {
	d := l.d
	switch {
	case op == protocol.CmdConfigWrite && len(p) <= protocol.ConfigChunkSize:
		d.cfg, d.total = bytes.Clone(p), 0
		return
	case op == protocol.CmdConfigWrite:
		d.total, d.written = int(binary.LittleEndian.Uint16(p)), bytes.Clone(p[2:])
	case d.total > 0:
		d.written = append(d.written, p...)
	default:
		return
	}
	if len(d.written) >= d.total {
		d.cfg, d.total = d.written, 0
	}
}

// begin starts upload u with its START frame. It is false when a fault refuses the START.
func (l *link) begin(u Upload, op byte) bool {
	l.d.uploads = append(l.d.uploads, u)
	l.cur = &l.d.uploads[len(l.d.uploads)-1]
	l.cur.Refresh, l.cur.Frames, l.cur.WireBytes = -1, 1, l.wire
	l.cur.Fault = l.d.faults[len(l.d.uploads)]
	if l.cur.Fault != PanelBusy {
		return true
	}
	l.cur = nil
	l.reply([]byte{0xFF, op, protocol.StartNACKPanelBusy, 0x00})
	return false
}

// directStart answers a direct START with an ACK or a NACK and opens the upload.
func (l *link) directStart(frame []byte) {
	if !l.d.panel.DirectStartOK(frame[2:]) {
		l.reply([]byte{0xFF, 0x70})
		return
	}
	l.got = 0
	if l.begin(Upload{Compressed: len(frame) > 2}, 0x70) {
		l.reply([]byte{0x00, 0x70})
	}
}

// data handles a direct write DATA frame. The last chunk of an uncompressed
// frame ends the write, so the display sends the END ack and no DATA ack.
func (l *link) data(n int) {
	if l.cur == nil || l.faulted(LinkDrop) {
		return
	}
	l.got += n
	size := l.d.panel.Bytes()
	rawImageDone := !l.cur.Compressed && size > 0 && l.got >= size
	if rawImageDone {
		l.end(nil, 0x72)
		return
	}
	l.reply([]byte{0x00, 0x71})
}

// faulted drops the link and reports true when the open upload has the fault f.
func (l *link) faulted(f Fault) bool {
	if l.cur == nil || l.cur.Fault != f {
		return false
	}
	l.cur = nil
	l.drop()
	return true
}

// end takes the END: it sets the etag, then sends the END ack and the refresh reply.
// With no upload, it sends a NACK for a pipe END and nothing for a direct END.
func (l *link) end(end []byte, echo byte) {
	if l.cur == nil {
		if echo == 0x82 {
			l.reply([]byte{0xFF, echo})
		}
		return
	}
	if len(end) > 0 {
		l.cur.Refresh = int(end[0])
	}
	l.d.etag = fwsim.EndEtag(l.d.etag, end, l.cur.Fault != RefreshError)
	l.cur.Shown = true
	if l.faulted(LostEndACK) {
		return
	}
	l.reply([]byte{0x00, echo})
	if l.cur.Fault == RefreshError {
		l.reply([]byte{0x00, 0x74})
	} else {
		l.reply([]byte{0x00, 0x73})
	}
	l.cur = nil
}

// pipeStart answers a pipe START with an ACK or a NACK and opens the upload.
func (l *link) pipeStart(frame []byte) {
	p := frame[2:]
	if code := l.d.panel.PipeStartNACK(p, l.d.etag); code != 0 {
		partialClearsEtag := len(p) > 1 && p[1]&protocol.PipeFlagPartial != 0 && fwsim.StartNACKClearsEtag(code)
		if partialClearsEtag {
			l.d.etag = nil
		}
		l.reply(fwsim.StartNACK(code))
		return
	}
	flags, w, n := p[1], p[2], p[3]
	u := Upload{Pipe: true, Compressed: flags&protocol.PipeFlagCompressed != 0, Partial: flags&protocol.PipeFlagPartial != 0}
	if u.Partial {
		g := func(i int) int { return int(binary.LittleEndian.Uint16(p[14+2*i:])) }
		u.Rect = image.Rect(g(0), g(1), g(0)+g(2), g(1)+g(3))
	}
	if !l.begin(u, 0x80) {
		return
	}
	l.total, l.got, l.since, l.next = int(binary.LittleEndian.Uint32(p[6:])), 0, 0, 0
	l.win = max(1, min(int(w), 32))
	l.nEff = max(1, min(int(n), 8, l.win))
	l.reply(fwsim.PipeStartACK(32, 8, protocol.DefaultMaxFrame, true, u.Partial))
}

// pipeData takes chunks in order. A repeat (the tail probe of the device) gets an ACK.
func (l *link) pipeData(p []byte) {
	if l.cur == nil || l.faulted(LinkDrop) {
		return
	}
	v, _ := fwsim.Classify(p[0], l.next, l.win)
	switch {
	case len(p)-1 > fwsim.MaxChunk:
		l.nack(fwsim.DataNACKSize)
		return
	case v == fwsim.Violation:
		l.nack(fwsim.DataNACKWindow)
		return
	case v != fwsim.InOrder:
		l.ack()
		return
	}
	l.next++
	l.got += len(p) - 1
	l.since++
	rawImageDone := !l.cur.Compressed && !l.cur.Partial && l.got >= l.total
	if rawImageDone {
		l.ack()
		l.end(nil, 0x82)
		return
	}
	if l.since >= l.nEff {
		l.ack()
	}
}

// nack sends a pipe DATA NACK. It ends the upload, and a partial upload clears the etag.
func (l *link) nack(code byte) {
	if l.cur.Partial {
		l.d.etag = nil
	}
	l.cur = nil
	l.reply(fwsim.DataNACK(code, byte(max(l.next-1, 0)), 0xFFFFFFFF))
}

// ack sends a DATA ACK up to the last sequence. It does nothing before the first frame.
func (l *link) ack() {
	if l.next == 0 {
		return
	}
	l.since = 0
	l.reply(fwsim.DataACK(byte(l.next-1), 0xFFFFFFFF))
}
