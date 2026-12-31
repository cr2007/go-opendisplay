package opendisplay

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Frame is an encoded panel frame ready to send.
type Frame struct {
	Data       []byte  // uncompressed panel bytes
	Compressed []byte  // zlib (9-bit window) of Data, or nil to send raw
	Refresh    byte    // protocol.RefreshFull or RefreshFast; Update also uses RefreshPartial
	Etag       *uint32 // committed on the device with END when set
}

// UploadOptions says how to upload a frame: what the device supports, read
// from its config, and what the caller chooses.
type UploadOptions struct {
	Pipe                bool // transmission_modes bit 0x10
	StreamingDecompress bool // transmission_modes bit 0x01: no 50 KB cap
	Window, ACKEvery    byte // pipe request; defaults 32 and 8
	Progress            func(sent, total int)

	// For Update: display.partial_update_support and the colour scheme.
	Partial imaging.PartialUpdateSupport
	Scheme  imaging.ColorScheme
	// Panel is the panel_ic_type of the display. For type 0x3B, Update sends
	// about half the bytes for a partial refresh; the picture is the same.
	Panel uint16
	// FullAfter makes Update send a full frame after this many partial
	// refreshes in a row; 0 never does, as py-opendisplay. Partial refreshes
	// leave a ghost and fade the black on e-paper.
	FullAfter int
	// FullShare makes Update send a full frame when more than this share of
	// the pixels changed (0.2 is 20%); 0 never does. A large partial change
	// leaves more ghost than a full refresh.
	FullShare float64
	// Rebooted says the display restarted or got a new config after state was
	// saved (the advert reboot flag), so it can show the boot screen: Update
	// sends an unchanged frame in full.
	Rebooted bool
	// Verify makes Update check an unchanged frame: it sends 8x1 pixels, or the
	// whole panel where Partial needs that, as a partial refresh. The display
	// then compares its etag, and gets the full frame when it shows another one.
	Verify bool
}

// UploadOptionsFor gives the options that the display d of a device config
// allows: pipe, streaming decompression, partial refresh, colour scheme and panel type.
// Set FullAfter and Rebooted on the result as needed.
func UploadOptionsFor(d config.DisplayConfig) UploadOptions {
	return UploadOptions{Pipe: d.SupportsPipeWrite(), StreamingDecompress: d.SupportsStreamingDecompression(),
		Partial: imaging.PartialUpdateSupport(d.PartialUpdateSupport), Scheme: imaging.ColorScheme(d.ColorScheme), Panel: d.PanelICType}
}

// Send uploads a frame and waits for the panel refresh. It uses the pipe
// (0x80) when allowed and falls back to direct write (0x70). A frame with no
// etag gets a new one when o allows partial refreshes. It first waits until a
// melody of [Device.Buzzer] ends, so that the refresh holds no note.
func (d *Device) Send(f Frame, o UploadOptions) error {
	if err := d.waitBuzzer(); err != nil {
		return err
	}
	if f.Etag == nil && o.Partial != imaging.PartialNone {
		etag := imaging.GenerateEtag()
		f.Etag = &etag
	}
	_, err := d.send(f, o)
	return err
}

// send uploads f as [Device.Send] does. auto is true when the display ended
// the upload itself, with no END from the client. It records in d.etagLost if
// the display can still hold the etag of an older frame.
func (d *Device) send(f Frame, o UploadOptions) (auto bool, err error) {
	if err := d.dropOldEtag(f, o); err != nil {
		return false, err
	}
	auto, err = d.upload(f, o)
	noEtagSent := auto || f.Etag == nil
	d.etagLost = noEtagSent || d.etagLost && err != nil
	return auto, err
}

// dropOldEtag makes the display forget its etag before a raw upload, which
// carries none (ADR 7 item 12). A partial START with an unknown etag does that.
func (d *Device) dropOldEtag(f Frame, o UploadOptions) error {
	sendsNoEtag := o.Partial != imaging.PartialNone && o.Scheme == imaging.SchemeMono && !f.compresses(o)
	if canClear := d.pipeAllowed(o) && d.room() >= partialStartRoom; !sendsNoEtag || !canClear {
		return nil
	}
	_, _, err := d.negotiatePipe(false, 2, withDefaults(o), &protocol.PipePartial{OldEtag: imaging.GenerateEtag(), W: 8, H: 1})
	return err
}

// compresses reports whether f goes compressed to a display with the options o.
func (f Frame) compresses(o UploadOptions) bool {
	return f.Compressed != nil && (o.StreamingDecompress || len(f.Compressed) < protocol.MaxCompressedSize)
}

// upload sends f by the pipe or by direct write. auto is as in send.
func (d *Device) upload(f Frame, o UploadOptions) (auto bool, err error) {
	o = withDefaults(o)
	compressed := f.compresses(o)
	if d.pipeAllowed(o) {
		p, useCompr, err := d.negotiatePipe(compressed, len(f.Data), o, nil)
		if err != nil {
			return false, err
		}
		if p != nil {
			d.pipeOK = true
			data := f.Data
			if useCompr {
				data = f.Compressed
			}
			return d.runPipe(data, *p, useCompr, f, o.Progress)
		}
	}
	return d.directWrite(f, compressed, o.Progress)
}

// pipeAllowed says whether an upload may try the pipe: the caller asks for it,
// the link frame fits it and the display did not ignore it before.
func (d *Device) pipeAllowed(o UploadOptions) bool {
	return o.Pipe && d.t.MaxFrame() <= protocol.DefaultMaxFrame && d.room() >= pipeStartRoom && !d.noPipe
}

// withDefaults sets a window of 32 and an ACK interval of 8 where o has 0, and a Progress that does
// nothing where o has none.
func withDefaults(o UploadOptions) UploadOptions {
	if o.Window == 0 {
		o.Window = 32
	}
	if o.ACKEvery == 0 {
		o.ACKEvery = 8
	}
	if o.Progress == nil {
		o.Progress = func(int, int) {}
	}
	return o
}

// startRefusal gives [ErrNeedsMigration] or [ErrPanelBusy] for a START NACK with that code, else nil.
func startRefusal(resp []byte, op uint16) error {
	if c, ok := protocol.NACK(resp, op); ok && len(resp) >= 3 {
		switch {
		case c == protocol.StartNACKNeedsMigration:
			return ErrNeedsMigration
		case c == protocol.StartNACKPanelBusy:
			return ErrPanelBusy
		}
	}
	return nil
}

// pipeRefusal gives the error of a pipe START NACK that also stops a direct write of the frame, else nil.
func pipeRefusal(resp []byte, total int, partial bool) error {
	if c, _ := protocol.NACK(resp, protocol.CmdPipeWriteStart); c == protocol.PipeStartNACKSize && !partial {
		return refused(fmt.Sprintf("pipe START refused: %d bytes are not the frame size of the display", total))
	}
	return startRefusal(resp, protocol.CmdPipeWriteStart)
}

// awaitRefresh waits for the refresh result. It fails with [ErrRefreshTimeout],
// [ErrRefreshFailed], a read error or an error for another reply.
func (d *Device) awaitRefresh() error {
	resp, err := d.read(refreshTimeout)
	if err != nil {
		return fmt.Errorf("the frame went out, but the display gave no refresh result: %w", err)
	}
	switch {
	case protocol.IsACK(resp, protocol.RespRefreshSuccess):
		return nil
	case protocol.IsACK(resp, protocol.RespRefreshTimeout):
		return ErrRefreshTimeout
	case protocol.Code(resp) == protocol.StatusNACK<<8|protocol.CmdDirectWriteEnd,
		protocol.Code(resp) == protocol.StatusNACK<<8|protocol.CmdPipeWriteEnd:
		return ErrRefreshFailed
	}
	return fmt.Errorf("waiting for refresh: unexpected reply % x", head(resp))
}

var errCompressionRefused = errors.New("opendisplay: device refused compressed direct write")

// directStart sends the 0x70 START and gives the data that DATA frames must
// send. A compressed START that the display refuses gives errCompressionRefused.
func (d *Device) directStart(compressed bool, f Frame) (rest []byte, err error) {
	start, rest := protocol.Frame(protocol.CmdDirectWriteStart), f.Data
	if compressed {
		maxStart := protocol.MaxStartPayload
		if d.sess != nil {
			maxStart = protocol.EncryptedChunkSize
		}
		maxStart = min(maxStart, d.room()+2)
		start, rest = protocol.DirectWriteStartCompressed(len(f.Data), f.Compressed, maxStart)
	}
	resp, err := d.startUpload(start, len(f.Data), firstChunkWait)
	if err != nil {
		return nil, err
	}
	if err := startRefusal(resp, protocol.CmdDirectWriteStart); err != nil {
		return nil, err
	}
	if compressed && protocol.IsCompressedFailure(resp) {
		return nil, errCompressionRefused
	}
	if !protocol.IsACK(resp, protocol.CmdDirectWriteStart) {
		return nil, badReply("direct write START refused:", protocol.CmdDirectWriteStart, resp)
	}
	return rest, nil
}

// directWrite uploads f with 0x70 to 0x72 and waits for the refresh. auto is
// true when the display ended the write at the last chunk.
func (d *Device) directWrite(f Frame, compressed bool, progress func(int, int)) (auto bool, err error) {
	// Step 1: check the link, then start, without compression if refused
	size, err := d.chunkSize()
	if err != nil {
		return false, err
	}
	rest, err := d.directStart(compressed, f)
	if errors.Is(err, errCompressionRefused) {
		compressed = false
		rest, err = d.directStart(false, f)
	}
	if err != nil {
		return false, err
	}
	// Step 2: send the data chunk by chunk, if the START did not hold all of it
	began := time.Now()
	if len(rest) == 0 && len(f.Compressed) > 0 {
		progress(len(f.Compressed), len(f.Compressed))
	}
	for sent := 0; sent < len(rest); {
		n := min(size, len(rest)-sent)
		if err := d.write(protocol.Frame(protocol.CmdDirectWriteData, rest[sent:sent+n]), false); err != nil {
			return false, err
		}
		sent += n
		progress(sent, len(rest))
		resp, err := d.read(dataACKTimeout)
		if err != nil {
			return false, lastFrame(err, dataEnds(compressed, sent, len(rest)), imageCanShow)
		}
		switch {
		case protocol.IsACK(resp, protocol.CmdDirectWriteData):
		case protocol.IsACK(resp, protocol.CmdDirectWriteEnd):
			d.noteRate(len(rest), began)
			return true, d.awaitRefresh()
		default:
			return false, badReply("direct write DATA: unexpected reply", protocol.CmdDirectWriteData, resp)
		}
	}
	// Step 3: send END and wait for the refresh
	if err := d.write(protocol.DirectWriteEnd(f.Refresh, f.Etag), true); err != nil {
		return false, lastFrame(err, true, imageCanShow)
	}
	resp, err := d.read(endACKTimeout)
	if err != nil {
		return false, lastFrame(err, true, imageCanShow)
	}
	if !protocol.IsACK(resp, protocol.CmdDirectWriteEnd) {
		return false, badReply("direct write END: unexpected reply", protocol.CmdDirectWriteEnd, resp)
	}
	d.noteRate(len(rest), began)
	return false, d.awaitRefresh()
}

// dataEnds reports whether the data that went out ends the upload: all of it
// went out, and the display needs no END.
func dataEnds(needsEnd bool, sent, total int) bool { return !needsEnd && sent == total }

type pipeParams struct {
	window, ackEvery, frame int
	selective, partial      bool
}

// negotiatePipe sends the 0x80 START and gives the pipe limits and if the data
// goes compressed. A nil pipe and no error means: use direct write.
func (d *Device) negotiatePipe(compressed bool, total int, o UploadOptions, partial *protocol.PipePartial) (*pipeParams, bool, error) {
	maxFrame := d.t.MaxFrame()
	for retry := true; ; retry = false {
		// Step 1: Send START; silence turns the pipe off when it never worked.
		resp, err := d.pipeStart(compressed, uint16(maxFrame), total, o, partial)
		if errors.Is(err, ErrTimeout) {
			d.noPipe = !d.pipeOK
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		// Step 2: Read the reply; retry raw once after a compression NACK.
		lim, ok, nack, err := protocol.ParsePipeStart(resp)
		if err != nil {
			return nil, false, nil
		}
		if !ok {
			if err := pipeRefusal(resp, total, partial != nil); err != nil {
				return nil, false, err
			}
			retryRaw := nack == protocol.PipeStartNACKCompr && compressed && retry
			if retryRaw {
				compressed = false
				continue
			}
			return nil, false, nil
		}
		w := max(1, min(int(o.Window), int(lim.MaxWindow), 32))
		return &pipeParams{
			window:    w,
			ackEvery:  max(1, min(int(o.ACKEvery), int(lim.MaxACKEvery), w)),
			frame:     min(maxFrame, int(lim.MaxFrame)),
			selective: lim.Flags&0x01 != 0,
			partial:   partial != nil,
		}, compressed, nil
	}
}

// runPipe sends data through the pipe p, ends it and waits for the refresh.
// auto is true when the display ended the pipe itself.
func (d *Device) runPipe(data []byte, p pipeParams, compressed bool, f Frame, progress func(int, int)) (auto bool, err error) {
	size := p.frame - protocol.PipeFrameOverhead
	if d.sess != nil {
		size = p.frame - d.sess.overhead() - 1
	}
	if size < 1 {
		return false, fmt.Errorf("negotiated pipe frame %d is too small", p.frame)
	}
	chunks := [][]byte{nil}
	if len(data) > 0 {
		chunks = chunks[:0]
		for i := 0; i < len(data); i += size {
			chunks = append(chunks, data[i:min(i+size, len(data))])
		}
	}
	timeout := pipeDataRaw
	if compressed {
		timeout = pipeDataCompr
	}
	began := time.Now()
	auto, err = d.sendPipe(chunks, p, compressed || p.partial, timeout, len(data), progress)
	if err != nil {
		return false, err
	}
	if !auto {
		if err := d.pipeEnd(f); err != nil {
			return false, err
		}
	}
	d.noteRate(len(data), began)
	return auto, d.awaitRefresh()
}

type pipeSender struct {
	d           *Device
	chunks      [][]byte
	p           pipeParams
	explicitEnd bool
	timeout     time.Duration
	total       int
	progress    func(int, int)

	acked                                    []bool
	pending                                  map[int]int
	maxRetx, retx, pto, stall, sent          int
	base, next, highest, rewound, tailProbed int
}

// sendPipe sends chunks until each has an ACK. It gives true when the display
// ended the pipe; false means the caller sends END.
func (d *Device) sendPipe(chunks [][]byte, p pipeParams, explicitEnd bool, timeout time.Duration, total int, progress func(int, int)) (bool, error) {
	// Step 1: set up the sender
	n := len(chunks)
	s := &pipeSender{
		d: d, chunks: chunks, p: p, explicitEnd: explicitEnd, timeout: timeout, total: total, progress: progress,
		acked: make([]bool, n), pending: map[int]int{}, highest: -1, rewound: -1, tailProbed: -1,
		maxRetx: max(3*p.window, int(math.Ceil(float64(n)*protocol.PipeMaxRetxFraction))),
	}
	// Step 2: send and handle ACKs until done
	for {
		if err := s.fill(); err != nil {
			return false, err
		}
		if s.base >= n && explicitEnd {
			return false, nil
		}
		wait, err := s.wait()
		if err != nil {
			return false, err
		}
		resp, err := d.read(wait)
		if errors.Is(err, ErrTimeout) {
			err = s.probe()
		} else if err == nil {
			var ended bool
			if ended, err = s.receive(resp); ended {
				return true, nil
			}
		}
		if err != nil {
			return false, lastFrame(err, dataEnds(explicitEnd, s.next, n), imageCanShow)
		}
	}
}

// send writes chunk i as one 0x81 frame.
func (s *pipeSender) send(i int) error {
	return s.d.write(protocol.PipeData(byte(i%256), s.chunks[i]), false)
}

// spend counts one retransmit and fails when the count is above the budget.
func (s *pipeSender) spend() error {
	if s.retx++; s.retx > s.maxRetx {
		return fmt.Errorf("pipe: retransmit budget %d exceeded", s.maxRetx)
	}
	return nil
}

// resend sends chunk i again and counts it against the retransmit budget.
func (s *pipeSender) resend(i int) error {
	if err := s.send(i); err != nil {
		return err
	}
	return s.spend()
}

// fill sends new chunks until the window is full or no chunk remains.
func (s *pipeSender) fill() error {
	for ; s.next < len(s.chunks) && s.next-s.base < s.p.window; s.next++ {
		if err := s.send(s.next); err != nil {
			return err
		}
		if s.sent += len(s.chunks[s.next]); s.progress != nil {
			s.progress(min(s.sent, s.total), s.total)
		}
	}
	return nil
}

// wait gives the time to wait for the next reply. At the tail of an explicit END pipe it is short
// at first and doubles, and with no gap known there, wait sends the base chunk again once.
func (s *pipeSender) wait() (time.Duration, error) {
	if !s.atTail() {
		return s.timeout, nil
	}
	if s.highest < s.base && s.tailProbed != s.base {
		s.tailProbed = s.base
		if err := s.resend(s.base); err != nil {
			return 0, err
		}
	}
	return pipeTailFlush << s.pto, nil
}

// atTail reports whether the last chunks went out and are too few for a cadence ACK.
func (s *pipeSender) atTail() bool {
	n := len(s.chunks)
	return s.explicitEnd && s.next >= n && n-s.base < s.p.ackEvery
}

// probe sends the base chunk again after a silence, and at a short tail each chunk with no ACK.
// It fails at silence number [protocol.PipeMaxPTO] (pipeTailPTO at the tail) or with no END ACK of an auto-complete.
func (s *pipeSender) probe() error {
	if s.base >= len(s.chunks) {
		return fmt.Errorf("%s: pipe: auto-complete END ACK never arrived", imageCanShow)
	}
	limit := protocol.PipeMaxPTO
	if s.atTail() {
		limit = pipeTailPTO
	}
	if s.pto++; s.pto >= limit {
		err := fmt.Errorf("pipe: no ACK progress after %d probes", s.pto)
		if dataEnds(s.explicitEnd, s.next, len(s.chunks)) {
			err = fmt.Errorf("%s: %w", imageCanShow, err)
		}
		return err
	}
	end := s.base + 1
	if s.next-s.base < s.p.ackEvery {
		end = s.next
	}
	for i := s.base; i < end; i++ {
		if s.acked[i] {
			continue
		}
		if err := s.resend(i); err != nil {
			return err
		}
	}
	return nil
}

// receive handles one reply. ended is true at the END ACK. A data NACK, an
// unknown frame or too many ACKs without progress fail.
func (s *pipeSender) receive(resp []byte) (ended bool, err error) {
	switch protocol.ClassifyPipe(resp) {
	case protocol.PipeNACK:
		code, _, _ := protocol.ParsePipeNACK(resp)
		return false, refused(fmt.Sprintf("pipe: data NACK 0x%02x (fatal)", code))
	case protocol.PipeEndACK:
		return true, nil
	case protocol.PipeACK:
	default:
		return false, fmt.Errorf("pipe: unexpected frame % x", head(resp))
	}
	s.pto = 0
	s.ack(resp)
	missing := s.missing()
	rewoundAlready := !s.p.selective && s.rewound == s.base
	if len(missing) == 0 || rewoundAlready {
		if s.stall++; s.stall > s.maxRetx {
			return false, fmt.Errorf("pipe: %d ACKs without progress", s.stall)
		}
		return false, nil
	}
	return false, s.repair(missing)
}

// ack records the chunks that a pipe ACK reports and moves the window base.
func (s *pipeSender) ack(resp []byte) {
	hs, mask := protocol.ParsePipeACK(resp)
	protocol.AckedIndexes(hs, mask, s.base, func(i int) {
		if i < s.next {
			s.acked[i] = true
			s.highest = max(s.highest, i)
		}
	})
	prev := s.base
	for s.base < len(s.chunks) && s.acked[s.base] {
		delete(s.pending, s.base)
		s.base++
	}
	if s.base > prev {
		s.stall = 0
	}
}

// missing gives the indexes with no ACK below the highest ACK.
func (s *pipeSender) missing() []int {
	var m []int
	for i := s.base; i < min(s.highest, s.next); i++ {
		if !s.acked[i] {
			m = append(m, i)
		}
	}
	return m
}

// repair sends the missing chunks again. With selective repeat, a chunk sent
// again waits [protocol.PipeRetxACKSpacing] ACKs before the next send. Else
// the window goes back to the base once.
func (s *pipeSender) repair(missing []int) error {
	if !s.p.selective {
		s.next, s.rewound = s.base, s.base
		clear(s.pending)
		return s.spend()
	}
	for _, m := range missing {
		if seen, ok := s.pending[m]; ok && seen+1 < protocol.PipeRetxACKSpacing {
			s.pending[m] = seen + 1
			continue
		}
		if err := s.resend(m); err != nil {
			return err
		}
		s.pending[m] = 0
	}
	return nil
}

// pipeEnd sends the 0x82 END of f and waits for its ACK. It fails on an END
// NACK, a data NACK, another frame or more than 32 stray ACKs.
func (d *Device) pipeEnd(f Frame) error {
	if err := d.write(protocol.PipeEnd(f.Refresh, f.Etag), true); err != nil {
		return lastFrame(err, true, imageCanShow)
	}
	for stray := 0; stray <= 32; stray++ {
		resp, err := d.read(endACKTimeout)
		if err != nil {
			return lastFrame(err, true, imageCanShow)
		}
		switch protocol.ClassifyPipe(resp) {
		case protocol.PipeEndACK:
			return nil
		case protocol.PipeEndNACK:
			return refused("pipe END NACK: transfer incomplete")
		case protocol.PipeNACK:
			code, _, _ := protocol.ParsePipeNACK(resp)
			return refused(fmt.Sprintf("pipe data NACK 0x%02x during END", code))
		case protocol.PipeACK:
		default:
			return fmt.Errorf("pipe END: unexpected frame % x", head(resp))
		}
	}
	return errors.New("pipe: too many ACKs while waiting for END ACK")
}

const (
	endRoom          = 5
	pipeStartRoom    = 10
	partialStartRoom = 22
)

// room gives the most bytes after the opcode that fit in one link frame.
func (d *Device) room() int {
	if d.sess != nil {
		return d.t.MaxFrame() - d.sess.overhead()
	}
	return d.t.MaxFrame() - 2
}

// chunkSize gives the data bytes of one direct write chunk. It fails when the link frame cannot carry an END with an etag.
func (d *Device) chunkSize() (int, error) {
	size := protocol.ChunkSize
	if d.sess != nil {
		size = protocol.EncryptedChunkSize
	}
	if d.room() < endRoom {
		return 0, fmt.Errorf("link frame of %d bytes is too small for a direct write", d.t.MaxFrame())
	}
	return min(size, d.room()), nil
}

// pipeStart sends PIPE START and gives the reply.
func (d *Device) pipeStart(compressed bool, maxFrame uint16, total int, o UploadOptions, partial *protocol.PipePartial) ([]byte, error) {
	start, err := protocol.PipeStart(compressed, o.Window, o.ACKEvery, maxFrame, uint32(total), partial)
	if err != nil {
		return nil, err
	}
	return d.startUpload(start, total, pipeStartTimeout)
}

// startUpload sends the START of an upload of n bytes and gives the reply. It
// renews the session first when the estimated send does not fit in the time left.
func (d *Device) startUpload(start []byte, n int, timeout time.Duration) ([]byte, error) {
	send := time.Duration(n)*cmp.Or(d.byteTime, defaultByteTime) + uploadSendMargin
	if err := d.renewFor(uploadSessionMargin, send); err != nil {
		return nil, err
	}
	return d.roundTrip(start, timeout)
}

// noteRate keeps the link time per byte of a transfer of n bytes that began at
// began. A small transfer says little about the rate and does not count.
func (d *Device) noteRate(n int, began time.Time) {
	if n >= rateMinBytes {
		d.byteTime = time.Since(began) / time.Duration(n)
	}
}
