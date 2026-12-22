// Package fwtable is a small table of firmware 2.27.1 facts, written from
// docs/adr and docs/research.md and not from the fakes. Script turns fuzz bytes
// into command frames and gives the replies and the etag that the table
// expects. Run plays them on a fake display. Each fake must give the replies of
// the table, so all fakes give the same replies.
package fwtable

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/protocol"
)

// Row is one firmware fact of the table and the lines of the docs that give it.
type Row struct {
	ID, Fact, Source string
}

// The rows of the table.
var (
	RUnknown = Row{"R1", "An opcode that the firmware does not route gets no reply and changes nothing.",
		"ADR 15 item 4b (docs/adr/0015-test-strategy.md:30, communication.cpp:923); the routed opcodes of 2.x and 3.x are docs/research.md:97-123"}
	RConfigRead = Row{"R2", "A config read gives frames [00 40][chunk:2 LE][size:2 LE, chunk 0 only][data] of at most 100 bytes; the data joins to the config.",
		"ADR 15 item 4b (0015-test-strategy.md:28, communication.cpp:504-540)"}
	RConfigACK = Row{"R3", "Each config write and config chunk frame gets the 4-byte ACK [00 op 00 00].",
		"ADR 15 item 4b (0015-test-strategy.md:27, communication.cpp:587)"}
	RDirect = Row{"R4", "An uncompressed direct START gets [00 70] and each DATA frame before the last gets [00 71].",
		"no ADR line gives these bytes; the handlers are docs/research.md:109-110 (display_service.cpp:2261, 2405)"}
	RDirectAuto = Row{"R5", "The DATA frame that fills the panel ends an uncompressed direct write: [00 72], then the refresh reply; the frame has no etag.",
		"ADR 15 item 4b (0015-test-strategy.md:31, display_service.cpp:2457); ADR 6 item 2 (0006-upload-direct-write-and-pipe.md:15)"}
	RDirectEnd = Row{"R6", "END of a direct write gets [00 72], then [00 73], or [00 74] when the refresh times out; an uncompressed write has no byte count check.",
		"docs/research.md:291 (display_service.cpp:2503-2504); ADR 6 item 13 (0006-upload-direct-write-and-pipe.md:29)"}
	REndNone = Row{"R7", "An END 0x72 with no direct upload gets no reply and changes nothing.",
		"ADR 15 item 4b (0015-test-strategy.md:30, display_service.cpp:2503)"}
	REtag = Row{"R8", "After a refresh the display holds the etag of the END; an END with no etag clears it; a refresh that times out clears it when the END has one and keeps the old one when it has none.",
		"ADR 7 items 2b and 3 (0007-partial-refresh-and-frame-state.md:14-15); ADR 15 item 4b (0015-test-strategy.md:26, display_service.cpp:2590-2603)"}
	RNoPipe = Row{"R9", "A display without the pipe does not answer 0x80.",
		"ADR 6 item 3 (0006-upload-direct-write-and-pipe.md:19)"}
	RStartACK = Row{"R10", "A good 0x80 START gets [00 80][01][max window][max ACK every][max frame:2 LE][flags]: bit 0 (selective repeat) always, bit 1 for a partial START. The limits are the setup of the display (32, 8, 244), not a firmware fact.",
		"ADR 15 item 4b (0015-test-strategy.md:25, display_service.cpp:2973)"}
	RStartNACK = Row{"R11", "A refused 0x80 START gets [FF 80][code][00]: 03 for a wrong total size, 05 for a wrong etag, 07 for a rectangle that is empty, off the 8-pixel grid or out of the panel. A refused partial START clears the etag.",
		"ADR 15 item 4b (0015-test-strategy.md:29, display_service.cpp:2849-2907); the form [FF][op][code][00] is ADR 11 item 14 (0011-device-commands.md:37)"}
	RStartBroken = Row{"R12", "A partial START with a short header (01) or an unknown flag bit (02) is refused and keeps the etag.",
		"no ADR line: fix 6601b6e (display_service.cpp:2837-2903). ADR 7 item 3 (0007-partial-refresh-and-frame-state.md:15) says that every NACK clears the etag"}
	RPartial = Row{"R13", "A partial needs a mono panel and x and width on the 8-pixel grid; its stream is two planes of width/8 x height bytes.",
		"ADR 7 items 1 and 2 (0007-partial-refresh-and-frame-state.md:12-13); 800 x 480 mono is 48000 bytes (docs/research-tinygo.md:143)"}
	RCadence = Row{"R14", "Pipe DATA in order gets an ACK [00 81][highest][mask:4 LE] after each nEff chunks (nEff: the ACK interval of the START, at most the window); a duplicate gets an ACK at once; mask bit i is chunk highest-1-i.",
		"ADR 6 item 6 (0006-upload-direct-write-and-pipe.md:22)"}
	RDataNACK = Row{"R15", "Pipe DATA over 248 bytes gets NACK 03, a sequence number out of the window on both sides NACK 04: [FF 81][code][highest][mask:4 LE]. The NACK ends the upload, and a partial upload loses the etag.",
		"ADR 15 item 4b (0015-test-strategy.md:27 and :29, display_service.cpp:2735, 3001-3090); ADR 7 item 3 (0007-partial-refresh-and-frame-state.md:15)"}
	RPipeEnd = Row{"R16", "The last byte of an uncompressed full pipe frame ends it, and a partial pipe ends on its END: [00 82], then the refresh reply. A flush ACK can come before [00 82].",
		"ADR 6 items 5 and 10 (0006-upload-direct-write-and-pipe.md:21, :26); ADR 7 item 9 (0007-partial-refresh-and-frame-state.md:26)"}
)

// Display is the firmware setup that a fake stands for.
type Display struct {
	Config []byte // the bytes of a config read
	W, H   int    // the size of the mono panel; 0 when the config has no display (ADR 15 item 4c)
	Pipe   bool   // the display answers the pipe commands 0x80 to 0x82
	Faults bool   // the fake can make a refresh time out
}

// Reply is one notification that the table expects. In a pipe DATA ACK or
// NACK only the mask bits in Care count: no fact gives the bits of chunks
// before chunk 0.
type Reply struct {
	B        []byte
	Care     uint32
	Optional bool // the display can leave it out
}

// Step is one command frame and what the table expects for it.
type Step struct {
	Frame      []byte
	Unknown    bool // the opcode is not routed by the firmware
	Fail       bool // the refresh of the upload in progress, or of the next one, times out
	Want       []Reply
	ReadConfig []byte // for a config read: the config that the replies give
	Etag       []byte // the etag on the display after the frame
	Rows       []Row
}

const (
	maxSteps  = 3000
	directMax = 230
	pipeMax   = 248
	maxFrame  = 244
)

// Config gives a valid config of about 4*data[0] bytes more than the minimum,
// with one 800 x 480 mono display when display is true.
func Config(data []byte, display bool) *config.Config {
	c := &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}}
	if display {
		c.Displays = []config.DisplayConfig{{PixelWidth: 800, PixelHeight: 480}}
	}
	if len(data) > 0 {
		c.UnparsedTail = bytes.Repeat([]byte{0xEE}, 4*int(data[0]))
	}
	return c
}

type upload struct {
	pipe, partial, fail                bool
	total, got, next, win, nEff, since int
}

type gen struct {
	d     Display
	in    []byte
	steps []Step
	etag  []byte
	last  []byte
	up    *upload
}

// Script gives the steps of data for display d. data[0] sets the config (see
// Config); each later group of bytes is one command, which the table answers.
func Script(d Display, data []byte) []Step {
	g := &gen{d: d}
	if len(data) > 0 {
		g.in = data[1:]
	}
	for len(g.in) > 0 && len(g.steps) < maxSteps {
		g.op(g.b() % 10)
	}
	g.probe()
	return g.steps
}

// b takes the next fuzz byte, or 0 when there is none.
func (g *gen) b() byte {
	if len(g.in) == 0 {
		return 0
	}
	c := g.in[0]
	g.in = g.in[1:]
	return c
}

// op adds the steps of command k.
func (g *gen) op(k byte) {
	switch k {
	case 0:
		g.unknown()
	case 1:
		g.add(Step{Frame: frame(protocol.CmdConfigRead), ReadConfig: g.d.Config, Rows: []Row{RConfigRead}})
	case 2:
		g.configWrite()
	case 3:
		g.directStart()
	case 4:
		g.directData(1 + int(g.b())%directMax)
	case 5:
		g.directEnd()
	case 6:
		g.pipeStart()
	case 7:
		g.pipeData()
	case 8:
		g.pipeEnd()
	default:
		g.fill()
	}
}

// add appends s with the etag after it and the fault of the upload in progress.
func (g *gen) add(s Step) {
	s.Etag = bytes.Clone(g.etag)
	if g.up != nil {
		s.Fail = g.up.fail
	}
	g.steps = append(g.steps, s)
}

// unknown adds an opcode that neither 2.x nor 3.x routes, with up to 7 bytes.
func (g *gen) unknown() {
	op := uint16(g.b())<<8 | uint16(g.b())
	if routed(op) {
		op |= 0x8000
	}
	p := make([]byte, g.b()%8)
	for i := range p {
		p[i] = g.b()
	}
	g.add(Step{Frame: frame(op, p), Unknown: true, Rows: []Row{RUnknown}})
}

// routed reports whether firmware 2.x or 3.x routes op (docs/research.md:97-123).
func routed(op uint16) bool {
	hi, lo := op>>4, op&0xF
	return op == 0x000F || hi == 4 && lo <= 0xD || hi == 5 && lo <= 7 || hi == 7 && lo <= 7 || hi == 8 && lo <= 5
}

// configWrite writes back the config that a config read gives, as the client does.
func (g *gen) configWrite() {
	first, rest := protocol.ConfigWrite(g.d.Config)
	for _, f := range append([][]byte{first}, rest...) {
		g.add(Step{Frame: f, Want: []Reply{{B: []byte{0x00, f[1], 0x00, 0x00}}}, Rows: []Row{RConfigACK}})
	}
}

// size gives the bytes of a full frame, or 0 when the panel is not known.
func (g *gen) size() int { return (g.d.W + 7) / 8 * g.d.H }

// more adds one more data frame to the upload in progress.
func (g *gen) more() {
	if g.up.pipe {
		g.inOrder(1 + int(g.b())%pipeMax)
		return
	}
	g.directData(1 + int(g.b())%directMax)
}

// directStart starts an uncompressed direct write.
func (g *gen) directStart() {
	if g.up != nil {
		g.more()
		return
	}
	g.up = &upload{fail: g.b()&1 == 1 && g.d.Faults, total: g.size()}
	g.add(Step{Frame: frame(protocol.CmdDirectWriteStart), Want: want([]byte{0x00, 0x70}), Rows: []Row{RDirect}})
}

// directData sends n bytes of a direct write; the last bytes of a known panel end it.
func (g *gen) directData(n int) {
	u := g.up
	if u == nil || u.pipe {
		g.directEnd()
		return
	}
	if u.total > 0 {
		n = min(n, u.total-u.got)
	}
	u.got += n
	f := frame(protocol.CmdDirectWriteData, make([]byte, n))
	if u.total == 0 || u.got < u.total {
		g.add(Step{Frame: f, Want: want([]byte{0x00, 0x71}), Rows: []Row{RDirect}})
		return
	}
	g.etag, g.up = endEtag(g.etag, nil, !u.fail), nil
	g.add(Step{Frame: f, Fail: u.fail, Want: want([]byte{0x00, 0x72}, refresh(u.fail)), Rows: []Row{RDirectAuto, REtag}})
}

// directEnd sends END 0x72 with or without an etag.
func (g *gen) directEnd() {
	tag := g.tag()
	f := frame(protocol.CmdDirectWriteEnd, []byte{0}, tag)
	u := g.up
	if u == nil || u.pipe {
		g.add(Step{Frame: f, Rows: []Row{REndNone}})
		return
	}
	g.finish(tag)
	g.add(Step{Frame: f, Fail: u.fail, Want: want([]byte{0x00, 0x72}, refresh(u.fail)), Rows: []Row{RDirectEnd, REtag}})
}

// finish ends the upload in progress with an END that carries tag.
func (g *gen) finish(tag []byte) {
	g.etag = endEtag(g.etag, tag, !g.up.fail)
	if tag != nil {
		g.last = tag
	}
	g.up = nil
}

// tag gives an etag of four fuzz bytes, never 0, or nil when the low bit of a byte is 0.
func (g *gen) tag() []byte {
	if g.b()&1 == 0 {
		return nil
	}
	t := []byte{g.b(), g.b(), g.b(), g.b()}
	if binary.BigEndian.Uint32(t) == 0 {
		t[3] = 1
	}
	return t
}

// endEtag gives the etag after an END with tag and a refresh that works when ok.
func endEtag(old, tag []byte, ok bool) []byte {
	switch {
	case tag != nil && ok:
		return tag
	case tag != nil || ok:
		return nil
	}
	return old
}

type start struct {
	flags, w, n byte
	total       int
	old         uint32
	rect        [4]int
	cut         int
}

// pipeStart sends a 0x80 START: full or partial, good or with one fault.
func (g *gen) pipeStart() {
	if g.up != nil {
		g.more()
		return
	}
	v, fail := g.b()%8, g.b()&1 == 1 && g.d.Faults
	s := start{w: 1 + g.b()%32, n: 1 + g.b()%8, total: g.size()}
	switch {
	case !g.d.Pipe:
		g.add(Step{Frame: s.frame(), Rows: []Row{RNoPipe}})
	case v == 0:
		g.up = &upload{pipe: true, fail: fail, total: s.total, win: int(s.w), nEff: int(min(s.n, s.w))}
		g.add(Step{Frame: s.frame(), Want: want(startACK(0x01)), Rows: []Row{RStartACK}})
	case v == 1:
		s.total += 1 + int(g.b())
		g.add(Step{Frame: s.frame(), Want: want(startNACK(0x03)), Rows: []Row{RStartNACK}})
	default:
		g.partialStart(s, v, fail)
	}
}

// partialStart sends a partial START with fault v: 2 none, 3 etag, 4
// rectangle, 5 size, 6 header, 7 flag. A display with no etag first gets one.
func (g *gen) partialStart(s start, v byte, fail bool) {
	if g.etag == nil && v != 3 {
		g.showFrame()
	}
	s.flags, s.rect = protocol.PipeFlagPartial, g.rect()
	s.total = 2 * (s.rect[2] / 8) * s.rect[3]
	if g.etag != nil {
		s.old = binary.BigEndian.Uint32(g.etag)
	}
	code := g.fault(&s, v)
	if code != 0 {
		if code != 0x01 && code != 0x02 {
			g.etag = nil
		}
		g.add(Step{Frame: s.frame(), Want: want(startNACK(code)), Rows: []Row{RStartNACK, RStartBroken, RPartial}})
		return
	}
	g.up = &upload{pipe: true, partial: true, fail: fail, total: s.total, win: int(s.w), nEff: int(min(s.n, s.w))}
	g.add(Step{Frame: s.frame(), Want: want(startACK(0x03)), Rows: []Row{RStartACK, RPartial}})
}

// showFrame sends a direct START and an END with an etag, so that the display holds that etag.
func (g *gen) showFrame() {
	g.up = &upload{}
	g.add(Step{Frame: frame(protocol.CmdDirectWriteStart), Want: want([]byte{0x00, 0x70}), Rows: []Row{RDirect}})
	tag := []byte{g.b(), g.b(), g.b(), 1}
	g.finish(tag)
	g.add(Step{Frame: frame(protocol.CmdDirectWriteEnd, []byte{0}, tag), Want: want([]byte{0x00, 0x72}, refresh(false)), Rows: []Row{RDirectEnd, REtag}})
}

// fault puts fault v into s and gives the NACK code of the table, or 0.
func (g *gen) fault(s *start, v byte) byte {
	switch v {
	case 3:
		s.old ^= 1 + uint32(g.b())
		return 0x05
	case 4:
		g.badRect(s)
		return 0x07
	case 5:
		s.total += 1 + int(g.b())
		return 0x03
	case 6:
		s.cut = 10 + int(g.b())%12
		return 0x01
	case 7:
		s.flags |= 0x04 << (g.b() % 6)
		return 0x02
	}
	return 0
}

// rect gives a rectangle in the panel with x and width on the 8-pixel grid.
func (g *gen) rect() [4]int {
	wb, h := 1+int(g.b())%8, 1+int(g.b())%64
	x := 8 * (int(g.b()) % (g.d.W/8 - wb + 1))
	y := int(g.b()) % (g.d.H - h + 1)
	return [4]int{x, y, 8 * wb, h}
}

// badRect breaks the rectangle of s in one way and keeps the size rule.
func (g *gen) badRect(s *start) {
	r := &s.rect
	switch k := int(g.b()); k % 5 {
	case 0:
		r[0] += 1 + k%7
	case 1:
		r[2] = 0
	case 2:
		r[3] = 0
	case 3:
		r[0] = g.d.W - r[2] + 8*(1+k%8)
	default:
		r[1] = g.d.H - r[3] + 1 + k%8
	}
	s.total = 2 * (r[2] / 8) * r[3]
}

// frame gives the 0x80 frame of s.
func (s start) frame() []byte {
	p := binary.LittleEndian.AppendUint16([]byte{protocol.PipeVersion, s.flags, s.w, s.n}, maxFrame)
	p = binary.LittleEndian.AppendUint32(p, uint32(s.total))
	if s.flags&protocol.PipeFlagPartial != 0 {
		p = binary.LittleEndian.AppendUint32(p, s.old)
		for _, v := range s.rect {
			p = binary.LittleEndian.AppendUint16(p, uint16(v))
		}
	}
	if s.cut > 0 {
		p = p[:s.cut]
	}
	return frame(protocol.CmdPipeWriteStart, p)
}

// pipeData sends a pipe DATA frame: in order, a duplicate, too long or out of
// the window. The two refusals come only in a partial pipe after its first chunk.
func (g *gen) pipeData() {
	u := g.up
	if u == nil || !u.pipe {
		g.directEnd()
		return
	}
	switch v, k := g.b()%4, int(g.b()); {
	case u.next == 0 || v == 0 || !u.partial && v > 1:
		g.inOrder(1 + k%pipeMax)
	case v == 1:
		u.since = 0
		g.add(Step{Frame: frame(protocol.CmdPipeWriteData, []byte{byte(u.next - 1 - k%min(u.next, u.win)), 0}), Want: []Reply{dataACK(u.next)}, Rows: []Row{RCadence}})
	case v == 2:
		g.dataNACK(frame(protocol.CmdPipeWriteData, []byte{byte(u.next)}, make([]byte, pipeMax+1+k%8)), 0x03)
	default:
		g.dataNACK(frame(protocol.CmdPipeWriteData, []byte{byte(u.next + u.win + k%(256-2*u.win)), 0}), 0x04)
	}
}

// dataNACK sends f, which the display refuses with code: the partial pipe ends without an etag.
func (g *gen) dataNACK(f []byte, code byte) {
	h := g.up.next - 1
	g.etag, g.up = nil, nil
	nack := binary.LittleEndian.AppendUint32([]byte{0xFF, 0x81, code, byte(h)}, ^uint32(0))
	g.add(Step{Frame: f, Want: []Reply{{B: nack, Care: care(h)}}, Rows: []Row{RDataNACK}})
}

// inOrder sends the next chunk with up to n bytes; a partial pipe with all its bytes gets END.
func (g *gen) inOrder(n int) {
	u := g.up
	if u.got == u.total {
		g.pipeEnd()
		return
	}
	n = min(n, u.total-u.got)
	f := frame(protocol.CmdPipeWriteData, []byte{byte(u.next)}, make([]byte, n))
	u.got, u.next, u.since = u.got+n, u.next+1, u.since+1
	switch {
	case !u.partial && u.got == u.total:
		g.etag, g.up = endEtag(g.etag, nil, !u.fail), nil
		g.add(Step{Frame: f, Fail: u.fail, Want: g.endReplies(u), Rows: []Row{RPipeEnd, RCadence, REtag}})
	case u.since >= u.nEff:
		u.since = 0
		g.add(Step{Frame: f, Want: []Reply{dataACK(u.next)}, Rows: []Row{RCadence}})
	default:
		g.add(Step{Frame: f, Rows: []Row{RCadence}})
	}
}

// pipeEnd sends END 0x82 when a partial pipe has all its bytes, else more data or a direct END.
func (g *gen) pipeEnd() {
	u := g.up
	switch {
	case u == nil || !u.pipe:
		g.directEnd()
	case !u.partial || u.got < u.total:
		g.inOrder(1 + int(g.b())%pipeMax)
	default:
		tag := g.tag()
		g.finish(tag)
		g.add(Step{Frame: frame(protocol.CmdPipeWriteEnd, []byte{0}, tag), Fail: u.fail, Want: g.endReplies(u), Rows: []Row{RPipeEnd, REtag}})
	}
}

// endReplies gives the replies to the end of pipe u: a flush ACK that can come, [00 82] and the refresh reply.
func (g *gen) endReplies(u *upload) []Reply {
	ack := dataACK(u.next)
	ack.Optional = true
	return []Reply{ack, {B: []byte{0x00, 0x82}}, {B: refresh(u.fail)}}
}

// fill sends the rest of the upload in progress, or 256 frames, in chunks of the largest size.
func (g *gen) fill() {
	for n := 0; g.up != nil && n < 256 && len(g.steps) < maxSteps; n++ {
		switch u := g.up; {
		case !u.pipe:
			g.directData(directMax)
		case u.got == u.total:
			return
		default:
			g.inOrder(pipeMax)
		}
	}
}

// probe ends the script with a partial START that shows the etag of the
// display: it names the etag of the table, or else the last END etag.
func (g *gen) probe() {
	if !g.d.Pipe || g.up != nil {
		return
	}
	s := start{flags: protocol.PipeFlagPartial, w: 1, n: 1, total: 2, old: 1, rect: [4]int{0, 0, 8, 1}}
	switch {
	case g.etag != nil:
		s.old = binary.BigEndian.Uint32(g.etag)
		g.add(Step{Frame: s.frame(), Want: want(startACK(0x03)), Rows: []Row{RStartACK, REtag}})
		return
	case g.last != nil:
		s.old = binary.BigEndian.Uint32(g.last)
	}
	g.add(Step{Frame: s.frame(), Want: want(startNACK(0x05)), Rows: []Row{RStartNACK, REtag}})
}

func frame(op uint16, p ...[]byte) []byte { return protocol.Frame(op, p...) }

// want gives the replies bs, all required and compared byte for byte.
func want(bs ...[]byte) []Reply {
	r := make([]Reply, len(bs))
	for i, b := range bs {
		r[i] = Reply{B: b}
	}
	return r
}

// refresh gives the refresh reply: [00 74] when it times out, else [00 73].
func refresh(fail bool) []byte {
	if fail {
		return []byte{0x00, 0x74}
	}
	return []byte{0x00, 0x73}
}

// startACK gives the START ACK of the display with flags.
func startACK(flags byte) []byte {
	return append(binary.LittleEndian.AppendUint16([]byte{0x00, 0x80, protocol.PipeVersion, 32, 8}, maxFrame), flags)
}

// startNACK gives the START NACK with code.
func startNACK(code byte) []byte { return []byte{0xFF, 0x80, code, 0x00} }

// dataACK gives the ACK after chunk next-1, when all chunks before it are on the display.
func dataACK(next int) Reply {
	return Reply{B: binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, byte(next - 1)}, ^uint32(0)), Care: care(next - 1)}
}

// care gives the mask bits of the chunks 0 to h-1 below chunk h.
func care(h int) uint32 {
	if h >= 32 {
		return ^uint32(0)
	}
	return 1<<h - 1
}

// match reports whether g is the reply r.
func (r Reply) match(g []byte) bool {
	if len(g) != len(r.B) || len(g) < 7 || g[1] != 0x81 {
		return bytes.Equal(g, r.B)
	}
	k := len(g) - 4
	diff := binary.LittleEndian.Uint32(g[k:]) ^ binary.LittleEndian.Uint32(r.B[k:])
	return bytes.Equal(g[:k], r.B[:k]) && diff&r.Care == 0
}

// Check gives an error when the replies got differ from the replies of s.
func Check(s Step, got [][]byte) error {
	if s.ReadConfig != nil {
		return checkConfig(s.ReadConfig, got)
	}
	j := 0
	for _, r := range s.Want {
		switch {
		case j < len(got) && r.match(got[j]):
			j++
		case !r.Optional:
			return fmt.Errorf("replies % x, want %s", got, wantText(s.Want))
		}
	}
	if j != len(got) {
		return fmt.Errorf("replies % x, want %s", got, wantText(s.Want))
	}
	return nil
}

// wantText gives the replies of a step as text; a reply that can be left out is in brackets.
func wantText(rs []Reply) string {
	var b strings.Builder
	for _, r := range rs {
		if r.Optional {
			fmt.Fprintf(&b, "[% x] ", r.B)
			continue
		}
		fmt.Fprintf(&b, "{% x} ", r.B)
	}
	return b.String()
}

// checkConfig checks the frames of a config read of cfg.
func checkConfig(cfg []byte, got [][]byte) error {
	var data []byte
	for i, f := range got {
		head := configHead(f, i, len(cfg))
		if head == 0 || len(f) > 100 {
			return fmt.Errorf("config read frame %d of %d: % x", i, len(got), f)
		}
		data = append(data, f[head:]...)
	}
	if !bytes.Equal(data, cfg) {
		return fmt.Errorf("config read gives %d bytes in %d frames, want the %d config bytes", len(data), len(got), len(cfg))
	}
	return nil
}

// configHead gives the header size of config read frame i of a config of n
// bytes, or 0 when the header is wrong.
func configHead(f []byte, i, n int) int {
	head := 4
	if i == 0 {
		head = 6
	}
	switch {
	case len(f) < head || f[0] != 0x00 || f[1] != 0x40 || int(binary.LittleEndian.Uint16(f[2:])) != i:
		return 0
	case i == 0 && int(binary.LittleEndian.Uint16(f[4:])) != n:
		return 0
	}
	return head
}

// Run plays the steps of data on a fake. send writes the frame of a step and
// gives the replies, or false for a step that the fake cannot take. etag, when
// not nil, gives the etag that the fake holds. Run gives the first difference.
func Run(d Display, data []byte, send func(Step) ([][]byte, bool), etag func() []byte) error {
	steps := Script(d, data)
	for i, s := range steps {
		got, ok := send(s)
		if !ok {
			continue
		}
		err := Check(s, got)
		if err == nil && etag != nil && !bytes.Equal(etag(), s.Etag) {
			err = fmt.Errorf("etag % x, want % x", etag(), s.Etag)
		}
		if err != nil {
			return fmt.Errorf("step %d of %d: %w\n%s", i, len(steps), err, trace(steps[:i+1]))
		}
	}
	return nil
}

// trace gives the last frames up to the failed step and the rows of that step.
func trace(steps []Step) string {
	var b strings.Builder
	for _, s := range steps[max(0, len(steps)-8):] {
		fmt.Fprintf(&b, "  sent % x (%d bytes)\n", s.Frame[:min(len(s.Frame), 24)], len(s.Frame))
	}
	for _, r := range steps[len(steps)-1].Rows {
		fmt.Fprintf(&b, "  %s: %s [%s]\n", r.ID, r.Fact, r.Source)
	}
	return b.String()
}

// Seeds gives one input for each fixed fake bug of the class, in the order of
// the fixes, so that seed#N stays the same input, then two inputs that reach
// the partial pipe rows.
func Seeds() [][]byte {
	tag := []byte{1, 0x11, 0x22, 0x33, 0x44}
	setEtag := append([]byte{0, 3, 0, 5}, tag...)
	var out [][]byte
	for _, s := range []struct {
		fix  string
		data []byte
	}{
		{"926f0a9 partial START ACK flags", append(bytes.Clone(setEtag), 6, 2, 0, 31, 7, 1, 9, 3, 4)},
		{"e7fde8b failed refresh with an etag", append([]byte{0, 3, 1, 5}, tag...)},
		{"c975a65 config ACK shape", []byte{64, 2}},
		{"0a9cd35 unknown opcode", []byte{0, 0, 0x12, 0x34, 2, 0xAA, 0xBB}},
		{"a2578f7 config read over 100 bytes", []byte{64, 1}},
		{"6601b6e header NACK keeps the etag", append(bytes.Clone(setEtag), 6, 6, 0, 31, 7, 1, 9, 3, 4, 11)},
		{"partial DATA NACK", []byte{0, 6, 2, 0, 31, 0, 5, 6, 7, 1, 9, 3, 4, 7, 0, 9, 7, 2, 0}},
		{"partial END after a timeout", []byte{0, 6, 2, 1, 31, 1, 5, 6, 7, 1, 9, 3, 4, 7, 0, 9, 7, 1, 0, 9, 8, 1, 0xA1, 0xB2, 0xC3, 0xD4}},
	} {
		out = append(out, s.data)
	}
	return out
}
