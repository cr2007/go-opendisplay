package opendisplay

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Frame is an encoded panel frame ready to send.
type Frame struct {
	Data       []byte  // uncompressed panel bytes
	Compressed []byte  // zlib (9-bit window) of Data, or nil to send raw
	Refresh    byte    // protocol.RefreshFull or protocol.RefreshFast
	Etag       *uint32 // committed on the device with END when set
}

// UploadOptions says what the device supports. Read it from the config.
type UploadOptions struct {
	Pipe                bool // transmission_modes bit 0x10
	StreamingDecompress bool // transmission_modes bit 0x01: no 50 KB cap
	Window, ACKEvery    byte // pipe request; defaults 32 and 8
	Progress            func(sent, total int)

	// For Update: display.partial_update_support and the colour scheme.
	Partial imaging.PartialUpdateSupport
	Scheme  imaging.ColorScheme
	// FullAfter makes Update send a full frame after this many partial
	// refreshes in a row; 0 never does, as py-opendisplay. Partial refreshes
	// leave a ghost and fade the black on e-paper.
	FullAfter int
	// Rebooted says the display restarted after state was saved (the advert
	// reboot flag), so it shows the boot screen: Update sends an unchanged
	// frame in full.
	Rebooted bool
}

// Send uploads a frame and waits for the panel refresh. It uses the pipe
// (0x80) when allowed and falls back to direct write (0x70).
func (d *Device) Send(f Frame, o UploadOptions) error {
	_, err := d.send(f, o)
	return err
}

// send is Send. auto is true when the device ended the transfer by itself,
// so it did not get the etag of f.
func (d *Device) send(f Frame, o UploadOptions) (auto bool, err error) {
	o = withDefaults(o)
	compressed := f.Compressed != nil && (o.StreamingDecompress || len(f.Compressed) < protocol.MaxCompressedSize)
	if o.Pipe && d.t.MaxFrame() <= protocol.DefaultMaxFrame && !(d.pipeProbed && !d.pipeOK) {
		p, useCompr, err := d.negotiatePipe(compressed, len(f.Data), o, nil)
		d.pipeProbed = true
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

func withDefaults(o UploadOptions) UploadOptions {
	if o.Window == 0 {
		o.Window = 32
	}
	if o.ACKEvery == 0 {
		o.ACKEvery = 8
	}
	return o
}

func startRefusal(resp []byte, op uint16) error {
	if c, ok := protocol.NACK(resp, op); ok && len(resp) >= 3 {
		switch {
		case c == protocol.StartNACKNeedsMigration:
			return ErrNeedsMigration
		case c == protocol.StartNACKPanelBusy && op != protocol.CmdPipeWriteStart:
			return ErrPanelBusy
		}
	}
	return nil
}

func (d *Device) awaitRefresh() error {
	resp, err := d.read(refreshTimeout)
	if err != nil {
		return err
	}
	switch protocol.Code(resp) {
	case protocol.RespRefreshSuccess:
		return nil
	case protocol.RespRefreshTimeout:
		return ErrRefreshTimeout
	}
	return fmt.Errorf("waiting for refresh: unexpected reply % x", resp)
}

// errCompressionRefused is the {FF FF} or {FF 70} reply to a compressed START.
var errCompressionRefused = errors.New("opendisplay: device refused compressed direct write")

func (d *Device) directStart(compressed bool, f Frame) (rest []byte, err error) {
	start, rest := protocol.Frame(protocol.CmdDirectWriteStart), f.Data
	if compressed {
		maxStart := protocol.MaxStartPayload
		if d.sess != nil {
			maxStart = protocol.EncryptedChunkSize
		}
		start, rest = protocol.DirectWriteStartCompressed(len(f.Data), f.Compressed, maxStart)
	}
	resp, err := d.roundTrip(start, firstChunkWait)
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
		return nil, fmt.Errorf("direct write START refused: % x", resp)
	}
	return rest, nil
}

func (d *Device) directWrite(f Frame, compressed bool, progress func(int, int)) (auto bool, err error) {
	rest, err := d.directStart(compressed, f)
	if errors.Is(err, errCompressionRefused) {
		rest, err = d.directStart(false, f)
	}
	if err != nil {
		return false, err
	}
	size := protocol.ChunkSize
	if d.sess != nil {
		size = protocol.EncryptedChunkSize
	}
	for sent := 0; sent < len(rest); {
		n := min(size, len(rest)-sent)
		if err := d.write(protocol.Frame(protocol.CmdDirectWriteData, rest[sent:sent+n]), false); err != nil {
			return false, err
		}
		sent += n
		if progress != nil {
			progress(sent, len(rest))
		}
		resp, err := d.read(dataACKTimeout)
		if err != nil {
			return false, err
		}
		switch protocol.Code(resp) {
		case protocol.CmdDirectWriteData:
		case protocol.CmdDirectWriteEnd: // buffer full: the device refreshes by itself
			return true, d.awaitRefresh()
		default:
			return false, fmt.Errorf("direct write DATA: unexpected reply % x", resp)
		}
	}
	if err := d.write(protocol.DirectWriteEnd(f.Refresh, f.Etag), true); err != nil {
		return false, err
	}
	resp, err := d.read(endACKTimeout)
	if err != nil {
		return false, err
	}
	if !protocol.IsACK(resp, protocol.CmdDirectWriteEnd) {
		return false, fmt.Errorf("direct write END: unexpected reply % x", resp)
	}
	return false, d.awaitRefresh()
}

// pipeParams are the negotiated settings of the pipe (0x80..0x82), a sliding
// window with selective repeat.
type pipeParams struct {
	window, ackEvery, frame int
	selective               bool
}

// negotiatePipe sends 0x80, for a partial update when partial is set. A nil
// result without error means: use direct write, or for a partial, a full frame.
func (d *Device) negotiatePipe(compressed bool, total int, o UploadOptions, partial *protocol.PipePartial) (*pipeParams, bool, error) {
	maxFrame := d.t.MaxFrame()
	for retry := true; ; retry = false {
		resp, err := d.roundTrip(protocol.PipeStart(compressed, o.Window, o.ACKEvery, uint16(maxFrame), uint32(total), partial), pipeStartTimeout)
		if errors.Is(err, ErrTimeout) {
			return nil, false, nil // firmware without the pipe stays silent
		}
		if err != nil {
			return nil, false, err
		}
		lim, ok, nack, err := protocol.ParsePipeStart(resp)
		if err != nil {
			return nil, false, nil
		}
		if !ok {
			if err := startRefusal(resp, protocol.CmdPipeWriteStart); err != nil {
				return nil, false, err
			}
			if nack == protocol.PipeStartNACKCompr && compressed && retry {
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
		}, compressed, nil
	}
}

func (d *Device) runPipe(data []byte, p pipeParams, compressed bool, f Frame, progress func(int, int)) (auto bool, err error) {
	size := p.frame - protocol.PipeFrameOverhead
	if d.sess != nil {
		size = p.frame - d.sess.overhead() - 1 // record + seq
	}
	if size < 1 {
		return false, fmt.Errorf("negotiated pipe frame %d is too small", p.frame)
	}
	chunks := [][]byte{nil} // one frame even for empty data, so END checks run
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
	auto, err = d.sendPipe(chunks, p, compressed, timeout, len(data), progress)
	if err != nil {
		return false, err
	}
	if !auto {
		if err := d.pipeEnd(f); err != nil {
			return false, err
		}
	}
	return auto, d.awaitRefresh()
}

// sendPipe streams chunks. It returns true when the device auto-completed;
// uncompressed full frames always do, and then the caller must not send END.
func (d *Device) sendPipe(chunks [][]byte, p pipeParams, explicitEnd bool, timeout time.Duration, total int, progress func(int, int)) (bool, error) {
	n := len(chunks)
	maxRetx := max(3*p.window, int(math.Ceil(float64(n)*protocol.PipeMaxRetxFraction)))
	acked := make([]bool, n)
	pending := map[int]int{} // hole -> ACKs seen since it was last sent
	highest, base, next, retx, pto, stall, sent := -1, 0, 0, 0, 0, 0, 0
	rewound := -1    // base of the last rewind: stale ACKs must not rewind again
	tailProbed := -1 // base of the last immediate tail probe

	send := func(i int) error { return d.write(protocol.PipeData(byte(i%256), chunks[i]), false) }
	spend := func() error {
		if retx++; retx > maxRetx {
			return fmt.Errorf("pipe: retransmit budget %d exceeded", maxRetx)
		}
		return nil
	}
	for {
		for next < n && next-base < p.window {
			if err := send(next); err != nil {
				return false, err
			}
			if sent += len(chunks[next]); progress != nil {
				progress(min(sent, total), total)
			}
			next++
		}
		if base >= n && explicitEnd {
			return false, nil
		}
		wait := timeout
		if explicitEnd && next >= n && n-base < p.ackEvery && highest < base {
			// A short tail never earns a cadence ACK. Probe it at once: the
			// firmware ACKs a duplicate immediately. The timer only repeats a
			// lost probe.
			if tailProbed != base {
				if err := send(base); err != nil {
					return false, err
				}
				if err := spend(); err != nil {
					return false, err
				}
				tailProbed = base
			}
			wait = pipeTailFlush
		}
		resp, err := d.read(wait)
		if errors.Is(err, ErrTimeout) {
			if base >= n {
				return false, errors.New("pipe: auto-complete END ACK never arrived")
			}
			if pto++; pto >= protocol.PipeMaxPTO {
				return false, fmt.Errorf("pipe: no ACK progress after %d probes", pto)
			}
			if err := send(base); err != nil { // a duplicate draws an immediate ACK
				return false, err
			}
			if err := spend(); err != nil {
				return false, err
			}
			continue
		}
		if err != nil {
			return false, err
		}
		switch protocol.ClassifyPipe(resp) {
		case protocol.PipeNACK:
			code, _, _ := protocol.ParsePipeNACK(resp)
			return false, fmt.Errorf("pipe: data NACK 0x%02x (fatal)", code)
		case protocol.PipeEndACK:
			return true, nil
		case protocol.PipeACK:
		default:
			return false, fmt.Errorf("pipe: unexpected frame % x", resp)
		}
		pto = 0
		hs, mask := protocol.ParsePipeACK(resp)
		protocol.AckedIndexes(hs, mask, base, func(i int) {
			if i < next { // a stale or forged ACK can name frames not yet sent
				acked[i] = true
				highest = max(highest, i)
			}
		})
		prev := base
		for base < n && acked[base] {
			delete(pending, base)
			base++
		}
		if base > prev {
			stall = 0
		}
		var missing []int
		for i := base; i < min(highest, next); i++ {
			if !acked[i] {
				missing = append(missing, i)
			}
		}
		if base >= n || len(missing) == 0 {
			if stall++; stall > maxRetx {
				return false, fmt.Errorf("pipe: %d ACKs without progress", stall)
			}
			continue
		}
		if !p.selective {
			if rewound == base {
				continue
			}
			next, rewound = base, base // rewind and resend from the first hole
			clear(pending)
			if err := spend(); err != nil {
				return false, err
			}
			continue
		}
		for _, m := range missing {
			seen, ok := pending[m]
			if ok {
				seen++
				pending[m] = seen
			}
			if !ok || seen >= protocol.PipeRetxACKSpacing {
				if err := send(m); err != nil {
					return false, err
				}
				pending[m] = 0
				if err := spend(); err != nil {
					return false, err
				}
			}
		}
	}
}

func (d *Device) pipeEnd(f Frame) error {
	if err := d.write(protocol.PipeEnd(f.Refresh, f.Etag), true); err != nil {
		return err
	}
	for stray := 0; stray <= 32; stray++ {
		resp, err := d.read(endACKTimeout)
		if err != nil {
			return err
		}
		switch protocol.ClassifyPipe(resp) {
		case protocol.PipeEndACK:
			return nil
		case protocol.PipeEndNACK:
			return errors.New("pipe END NACK: transfer incomplete")
		case protocol.PipeNACK:
			code, _, _ := protocol.ParsePipeNACK(resp)
			return fmt.Errorf("pipe data NACK 0x%02x during END", code)
		case protocol.PipeACK: // tail-flush ACK before the END ACK
		default:
			return fmt.Errorf("pipe END: unexpected frame % x", resp)
		}
	}
	return errors.New("pipe: too many ACKs while waiting for END ACK")
}
