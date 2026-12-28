// Package fwtable is a small table of firmware 2.27.1 facts, written from
// docs/adr and docs/research.md and not from the fakes. Run turns fuzz bytes
// into command frames, plays them on a fake display, and compares the replies
// and the etag with the table. So all fakes give the same replies.
package fwtable

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/protocol"
)

const (
	r1  = "R1: An opcode that the firmware does not route gets no reply and changes nothing. [ADR 15 item 4b (docs/adr/0015-test-strategy.md:30, communication.cpp:923); the routed opcodes of 2.x and 3.x are docs/research.md:97-123]"
	r2  = "R2: A config read gives frames [00 40][chunk:2 LE][size:2 LE, chunk 0 only][data] of at most 100 bytes; the data joins to the config. [ADR 15 item 4b (0015-test-strategy.md:28, communication.cpp:504-540)]"
	r3  = "R3: Each good config write and config chunk frame gets the 4-byte ACK [00 op 00 00]; a chunk with no open write gets [FF 42 00 00]. [ADR 15 item 4b (0015-test-strategy.md:27, communication.cpp:587, 620-624, 636-641)]"
	r4  = "R4: An uncompressed direct START gets [00 70] and each DATA frame before the last gets [00 71]. [no ADR line gives these bytes; display_service.cpp:2298-2299, 2459-2460]"
	r5  = "R5: The DATA frame that fills the panel ends an uncompressed direct write: [00 72], then the refresh reply; the frame has no etag. [ADR 15 item 4b (0015-test-strategy.md:31, display_service.cpp:2457); ADR 6 item 2 (0006-upload-direct-write-and-pipe.md:15)]"
	r6  = "R6: END of a direct write gets [00 72], then [00 73], or [00 74] when the refresh times out; an uncompressed write to a panel with one plane has no byte count check. [display_service.cpp:2503-2605; panels with two planes check it (2520-2530)]"
	r7  = "R7: An END 0x72 with no direct upload gets no reply and changes nothing. [ADR 15 item 4b (0015-test-strategy.md:30, display_service.cpp:2503)]"
	r8  = "R8: After a refresh the display holds the etag of the END; an END with no etag clears it; a refresh that times out clears it when the END has one or the upload is partial, else it keeps the old one. [ADR 7 items 2b and 3 (0007-partial-refresh-and-frame-state.md:14-15); ADR 15 item 4b (0015-test-strategy.md:26, display_service.cpp:2590-2603, 3139-3148)]"
	r9  = "R9: A display without the pipe does not answer 0x80. [ADR 6 item 3 (0006-upload-direct-write-and-pipe.md:19); firmware before the pipe: an opcode that is not routed (R1)]"
	r10 = "R10: A good 0x80 START gets [00 80][01][max window][max ACK every][max frame:2 LE][flags]: bit 0 (selective repeat) always, bit 1 for a partial START. The limits are the setup of the display (32, 8, 244), not a firmware fact. [ADR 15 item 4b (0015-test-strategy.md:25, display_service.cpp:2973)]"
	r11 = "R11: A refused 0x80 START gets [FF 80][code][00]: 03 for a wrong total size, 05 for a wrong etag, 07 for a rectangle that is empty, off the 8-pixel grid or out of the panel. A refused partial START clears the etag. [ADR 15 item 4b (0015-test-strategy.md:29, display_service.cpp:2849-2907); the form [FF][op][code][00] is ADR 11 item 14 (0011-device-commands.md:37)]"
	r12 = "R12: A partial START with a short header (01) or an unknown flag bit (02) is refused and keeps the etag. [ADR 7 item 3 (0007-partial-refresh-and-frame-state.md:15, display_service.cpp:2837-2858)]"
	r13 = "R13: A partial needs a mono panel and x and width on the 8-pixel grid; its stream is two planes of width/8 x height bytes. [ADR 7 items 1 and 2 (0007-partial-refresh-and-frame-state.md:12-13); display_service.cpp:2880-2903, 3544-3546; 800 x 480 mono is 48000 bytes (2187-2198)]"
	r14 = "R14: Pipe DATA in order gets an ACK [00 81][highest][mask:4 LE] after each nEff chunks (nEff: the ACK interval of the START, at most the window); with no gap a duplicate gets an ACK at once; mask bit i is chunk highest-1-i. [ADR 6 item 6 (0006-upload-direct-write-and-pipe.md:22, display_service.cpp:2685-2707, 3076-3087)]"
	r15 = "R15: Pipe DATA over 248 bytes gets NACK 03, a sequence number out of the window on both sides NACK 04: [FF 81][code][highest][mask:4 LE]. The NACK ends the upload, and a partial upload loses the etag. [ADR 15 item 4b (0015-test-strategy.md:27 and :29, display_service.cpp:2735, 3001-3090); ADR 7 item 3 (0007-partial-refresh-and-frame-state.md:15)]"
	r16 = "R16: The last byte of an uncompressed full pipe frame ends it, and a partial pipe ends on its END: [00 82], then the refresh reply. A flush ACK can come before [00 82]. [ADR 6 items 5 and 10 (0006-upload-direct-write-and-pipe.md:21, :26); ADR 7 item 9 (0007-partial-refresh-and-frame-state.md:26)]"
	r17 = "R17: A manufacturer data read 0x0044 on a display without encryption gets [00 44] and the 16-byte record, and changes nothing. [ADR 15 item 4b (0015-test-strategy.md:32, communication.cpp:428-437); docs/research.md:102; ADR 11 item 11 (0011-device-commands.md:34)]"
	r19 = "R19: A config clear gets [00 45 00 00] and removes the config: the next config read gets [FF 40 00 00]. The etag stays. [ADR 15 item 4b (0015-test-strategy.md:27, communication.cpp:549-552, 606-617; config_parser.cpp:204-227)]"
	r18 = "R18: The last frame of a config write saves the config. The save ends a 2.x session before the ACK, so that ACK is plaintext. The table plays no session, so a fake counts its saves. [ADR 10 item 3 (0010-config-format-and-json.md:16-17, communication.cpp:204-217, 379, 593-597, 648-652)]"
)

const (
	panelW, panelH = 800, 480
	panelBytes     = panelW / 8 * panelH
	maxSteps       = 3000
	directMax      = 230
	pipeMax        = 248
	maxFrame       = 244
)

// Config gives a valid config of about 4*data[0] bytes more than the minimum,
// with one 800 x 480 mono display when display is true.
func Config(data []byte, display bool) *config.Config {
	c := &config.Config{System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1}}
	if display {
		c.Displays = []config.DisplayConfig{{PixelWidth: panelW, PixelHeight: panelH}}
	}
	if len(data) > 0 {
		c.UnparsedTail = bytes.Repeat([]byte{0xEE}, 4*int(data[0]))
	}
	return c
}

// Step is one command frame and what the table expects for it: the replies
// (the first can be absent for a flush ACK), the config of a config read, the
// mask bits of a pipe DATA ACK or NACK that count, and the rules that say so.
type Step struct {
	Frame   []byte
	Unknown bool   // the opcode is not routed by the firmware
	Fail    bool   // the refresh of the upload in progress, or of the next one, times out
	Etag    []byte // the etag on the display after the frame
	Saves   bool   // the frame ends a config write: the display saves the config (R18)

	want     [][]byte
	flush    bool
	care     uint32
	config   []byte
	msdReply bool
	rules    []string
}

type upload struct {
	pipe, partial, fail                bool
	total, got, next, win, nEff, since int
}

type gen struct {
	cfg   []byte
	panel bool
	in    []byte
	steps []Step
	etag  []byte
	last  []byte
	up    *upload
}

// script gives the steps of data. data[0] sets the config (see Config); each
// later group of bytes is one command, which the table answers.
func script(cfg []byte, panel bool, data []byte) []Step {
	g := &gen{cfg: cfg, panel: panel}
	if len(data) > 0 {
		g.in = data[1:]
	}
	for len(g.in) > 0 && len(g.steps) < maxSteps {
		g.op(g.b() % 10)
	}
	g.msd()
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

// op adds the steps of command k. A START during an upload sends more data of
// it; a DATA or END that does not fit the upload becomes an END 0x72.
func (g *gen) op(k byte) {
	// Step 1: route data ops to the open upload.
	direct := g.up != nil && !g.up.pipe
	pipe := g.up != nil && g.up.pipe
	switch {
	case (k == 3 || k == 6) && direct:
		g.directData(1 + int(g.b())%directMax)
		return
	case (k == 3 || k == 6) && pipe:
		g.inOrder(1 + int(g.b())%pipeMax)
		return
	case (k == 7 || k == 8) && !pipe:
		k = 5
	}
	// Step 2: add the steps of the op.
	switch k {
	case 0:
		g.unknown()
	case 1:
		g.add(Step{Frame: protocol.Frame(protocol.CmdConfigRead), config: g.cfg, rules: []string{r2}})
	case 2:
		g.configWrite()
	case 3:
		g.directStart()
	case 4:
		if n := 1 + int(g.b())%directMax; direct {
			g.directData(n)
		} else {
			g.directEnd()
		}
	case 5:
		g.directEnd()
	case 6:
		g.pipeStart()
	case 7:
		g.pipeData()
	case 8:
		g.pipeEnd()
	default:
		if g.up == nil {
			g.clearConfig()
			return
		}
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

// end adds the frame that ends the upload in progress with tag; the refresh
// reply follows the replies of s. A refresh that works keeps tag (nil clears
// the etag). One that times out clears the etag when tag is set or the upload is partial.
func (g *gen) end(s Step, tag []byte) {
	s.Fail = g.up.fail
	reply := []byte{0x00, 0x73}
	switch {
	case s.Fail:
		reply[1] = 0x74
		if tag != nil || g.up.partial {
			g.etag = nil
		}
	default:
		g.etag = tag
	}
	if tag != nil {
		g.last = tag
	}
	g.up = nil
	s.want = append(s.want, reply)
	g.add(s)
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
	g.add(Step{Frame: protocol.Frame(op, p), Unknown: true, rules: []string{r1}})
}

// routed reports whether firmware 2.x or 3.x routes op (docs/research.md:97-123).
func routed(op uint16) bool {
	hi, lo := op>>4, op&0xF
	return op == 0x000F || hi == 4 && lo <= 0xD || hi == 5 && lo <= 7 || hi == 7 && lo <= 7 || hi == 8 && lo <= 5
}

// clearConfig clears the config, reads it, writes it back and sends one chunk too many.
func (g *gen) clearConfig() {
	g.add(Step{Frame: protocol.Frame(protocol.CmdConfigClear), want: [][]byte{{0x00, 0x45, 0x00, 0x00}}, rules: []string{r19}})
	g.add(Step{Frame: protocol.Frame(protocol.CmdConfigRead), want: [][]byte{{0xFF, 0x40, 0x00, 0x00}}, rules: []string{r19}})
	g.configWrite()
	g.add(Step{Frame: protocol.Frame(protocol.CmdConfigRead), config: g.cfg, rules: []string{r2}})
	g.add(Step{Frame: protocol.Frame(protocol.CmdConfigChunk, []byte{1, 2, 3}), want: [][]byte{{0xFF, 0x42, 0x00, 0x00}}, rules: []string{r3}})
}

// configWrite writes back the config that a config read gives, as the client does.
func (g *gen) configWrite() {
	first, rest := protocol.ConfigWrite(g.cfg)
	for i, f := range append([][]byte{first}, rest...) {
		g.add(Step{Frame: f, Saves: i == len(rest), want: [][]byte{{0x00, f[1], 0x00, 0x00}}, rules: []string{r3, r18}})
	}
}

// directStart starts an uncompressed direct write.
func (g *gen) directStart() {
	g.up = &upload{fail: g.b()&1 == 1 && g.panel}
	if g.panel {
		g.up.total = panelBytes
	}
	g.add(Step{Frame: protocol.Frame(protocol.CmdDirectWriteStart), want: [][]byte{{0x00, 0x70}}, rules: []string{r4}})
}

// directData sends n bytes of a direct write; the last bytes of a known panel end it.
func (g *gen) directData(n int) {
	u := g.up
	if u.total > 0 {
		n = min(n, u.total-u.got)
	}
	u.got += n
	f := protocol.Frame(protocol.CmdDirectWriteData, make([]byte, n))
	if u.total == 0 || u.got < u.total {
		g.add(Step{Frame: f, want: [][]byte{{0x00, 0x71}}, rules: []string{r4}})
		return
	}
	g.end(Step{Frame: f, want: [][]byte{{0x00, 0x72}}, rules: []string{r5, r8}}, nil)
}

// directEnd sends END 0x72 with or without an etag.
func (g *gen) directEnd() {
	tag := g.tag()
	f := protocol.Frame(protocol.CmdDirectWriteEnd, []byte{0}, tag)
	if g.up == nil || g.up.pipe {
		g.add(Step{Frame: f, rules: []string{r7}})
		return
	}
	g.end(Step{Frame: f, want: [][]byte{{0x00, 0x72}}, rules: []string{r6, r8}}, tag)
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

type start struct {
	flags, w, n byte
	total       int
	old         uint32
	rect        [4]int
	cut         int
}

// pipeStart sends a 0x80 START, full or partial, good or with one fault.
func (g *gen) pipeStart() {
	// Step 1: Take the choices.
	v, fail := g.b()%8, g.b()&1 == 1 && g.panel
	s := start{w: 1 + g.b()%32, n: 1 + g.b()%8}
	if g.panel {
		s.total = panelBytes
	}
	// Step 2: Send the full START or make a partial one.
	switch {
	case !g.panel:
		g.add(Step{Frame: s.frame(), rules: []string{r9}})
	case v == 0:
		g.accept(s, fail, r10)
	case v == 1:
		s.total += 1 + int(g.b())
		g.refuse(s, 0x03, r11)
	default:
		g.partialStart(s, v, fail)
	}
}

// accept starts the pipe upload of s and adds the START with its ACK.
func (g *gen) accept(s start, fail bool, rules ...string) {
	partial, flags := false, byte(0x01)
	if s.flags&protocol.PipeFlagPartial != 0 {
		partial, flags = true, 0x03
	}
	ack := binary.LittleEndian.AppendUint16([]byte{0x00, 0x80, protocol.PipeVersion, 32, 8}, maxFrame)
	g.up = &upload{pipe: true, partial: partial, fail: fail, total: s.total, win: int(s.w), nEff: int(min(s.n, s.w))}
	g.add(Step{Frame: s.frame(), want: [][]byte{append(ack, flags)}, rules: rules})
}

// refuse adds the START of s with its NACK.
func (g *gen) refuse(s start, code byte, rules ...string) {
	g.add(Step{Frame: s.frame(), want: [][]byte{{0xFF, 0x80, code, 0x00}}, rules: rules})
}

// partialStart sends a partial START with fault v: 2 none, 3 etag, 4
// rectangle, 5 size, 6 header, 7 flag. A display with no etag first gets one.
func (g *gen) partialStart(s start, v byte, fail bool) {
	// Step 1: Make a good partial START.
	if g.etag == nil && v != 3 {
		g.showFrame()
	}
	s.flags, s.rect = protocol.PipeFlagPartial, g.rect()
	s.total = 2 * (s.rect[2] / 8) * s.rect[3]
	if g.etag != nil {
		s.old = binary.BigEndian.Uint32(g.etag)
	}
	// Step 2: Put the fault in.
	code := g.fault(&s, v)
	if code == 0 {
		g.accept(s, fail, r10, r13)
		return
	}
	// Step 3: A bad header keeps the etag; each other refusal clears it.
	if badHeader := code == 0x01 || code == 0x02; !badHeader {
		g.etag = nil
	}
	g.refuse(s, code, r11, r12, r13)
}

// showFrame sends a direct START and an END with an etag, so that the display holds that etag.
func (g *gen) showFrame() {
	g.up = &upload{}
	g.add(Step{Frame: protocol.Frame(protocol.CmdDirectWriteStart), want: [][]byte{{0x00, 0x70}}, rules: []string{r4}})
	tag := []byte{g.b(), g.b(), g.b(), 1}
	g.end(Step{Frame: protocol.Frame(protocol.CmdDirectWriteEnd, []byte{0}, tag), want: [][]byte{{0x00, 0x72}}, rules: []string{r6, r8}}, tag)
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
	x := 8 * (int(g.b()) % (panelW/8 - wb + 1))
	y := int(g.b()) % (panelH - h + 1)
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
		r[0] = panelW - r[2] + 8*(1+k%8)
	default:
		r[1] = panelH - r[3] + 1 + k%8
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
	return protocol.Frame(protocol.CmdPipeWriteStart, p)
}

// pipeData sends a pipe DATA frame: in order, a duplicate, too long or out of
// the window. The two refusals come only in a partial pipe after its first chunk.
func (g *gen) pipeData() {
	u := g.up
	v, k := g.b()%4, int(g.b())
	next := u.next == 0 || v == 0 || !u.partial && v > 1
	switch {
	case next:
		g.inOrder(1 + k%pipeMax)
	case v == 1:
		u.since = 0
		dup := byte(u.next - 1 - k%min(u.next, u.win))
		g.add(ackStep(protocol.Frame(protocol.CmdPipeWriteData, []byte{dup, 0}), u.next, r14))
	case v == 2:
		g.dataNACK(protocol.Frame(protocol.CmdPipeWriteData, []byte{byte(u.next)}, make([]byte, pipeMax+1+k%8)), 0x03)
	default:
		g.dataNACK(protocol.Frame(protocol.CmdPipeWriteData, []byte{byte(u.next + u.win + k%(256-2*u.win)), 0}), 0x04)
	}
}

// ackStep gives the step of f with the ACK after chunk next-1, when all chunks
// before it are on the display. No fact gives the mask bits before chunk 0.
func ackStep(f []byte, next int, rules ...string) Step {
	ack := binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, byte(next - 1)}, ^uint32(0))
	return Step{Frame: f, want: [][]byte{ack}, care: uint32(1)<<(next-1) - 1, rules: rules}
}

// dataNACK sends f, which the display refuses with code: the partial pipe ends without an etag.
func (g *gen) dataNACK(f []byte, code byte) {
	h := g.up.next - 1
	g.etag, g.up = nil, nil
	nack := binary.LittleEndian.AppendUint32([]byte{0xFF, 0x81, code, byte(h)}, ^uint32(0))
	g.add(Step{Frame: f, want: [][]byte{nack}, care: uint32(1)<<h - 1, rules: []string{r15}})
}

// inOrder sends the next chunk with up to n bytes; a partial pipe with all its bytes gets END.
func (g *gen) inOrder(n int) {
	// Step 1: Send END when no bytes are left.
	u := g.up
	if u.got == u.total {
		g.pipeEnd()
		return
	}
	// Step 2: Take the chunk.
	n = min(n, u.total-u.got)
	f := protocol.Frame(protocol.CmdPipeWriteData, []byte{byte(u.next)}, make([]byte, n))
	u.got, u.next, u.since = u.got+n, u.next+1, u.since+1
	// Step 3: Answer: end a full frame, ACK an interval, or stay silent.
	fullDone := !u.partial && u.got == u.total
	switch {
	case fullDone:
		g.endPipe(f, nil, r16, r14, r8)
	case u.since >= u.nEff:
		u.since = 0
		g.add(ackStep(f, u.next, r14))
	default:
		g.add(Step{Frame: f, rules: []string{r14}})
	}
}

// pipeEnd sends END 0x82 when a partial pipe has all its bytes, else more data.
func (g *gen) pipeEnd() {
	u := g.up
	if moreData := !u.partial || u.got < u.total; moreData {
		g.inOrder(1 + int(g.b())%pipeMax)
		return
	}
	tag := g.tag()
	g.endPipe(protocol.Frame(protocol.CmdPipeWriteEnd, []byte{0}, tag), tag, r16, r8)
}

// endPipe ends the pipe upload with frame f: a flush ACK that can come,
// [00 82] and the refresh reply.
func (g *gen) endPipe(f, tag []byte, rules ...string) {
	s := ackStep(f, g.up.next, rules...)
	s.want, s.flush = append(s.want, []byte{0x00, 0x82}), true
	g.end(s, tag)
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

// msd adds a manufacturer data read when no upload is open.
func (g *gen) msd() {
	if g.up == nil {
		g.add(Step{Frame: protocol.Frame(protocol.CmdReadMSD), msdReply: true, rules: []string{r17}})
	}
}

// probe ends the script with a partial START that shows the etag of the
// display: it names the etag of the table, or else the last END etag.
func (g *gen) probe() {
	if !g.panel || g.up != nil {
		return
	}
	s := start{flags: protocol.PipeFlagPartial, w: 1, n: 1, total: 2, old: 1, rect: [4]int{0, 0, 8, 1}}
	switch {
	case g.etag != nil:
		s.old = binary.BigEndian.Uint32(g.etag)
		g.accept(s, false, r10, r8)
		return
	case g.last != nil:
		s.old = binary.BigEndian.Uint32(g.last)
	}
	g.refuse(s, 0x05, r11, r8)
}

// same reports whether the reply got is the reply want. In a pipe DATA ACK or
// NACK only the mask bits in s.care count.
func (s Step) same(got, want []byte) bool {
	masked := len(got) == len(want) && len(got) >= 7 && got[1] == 0x81
	if !masked {
		return bytes.Equal(got, want)
	}
	k := len(got) - 4
	diff := binary.LittleEndian.Uint32(got[k:]) ^ binary.LittleEndian.Uint32(want[k:])
	return bytes.Equal(got[:k], want[:k]) && diff&s.care == 0
}

// check gives an error when the replies got differ from the replies of s.
func (s Step) check(got [][]byte) error {
	if s.config != nil {
		return checkConfig(s.config, got)
	}
	if s.msdReply {
		return checkMSD(got)
	}
	want := s.want
	flushAbsent := s.flush && (len(got) == 0 || !s.same(got[0], want[0]))
	if flushAbsent {
		want = want[1:]
	}
	if !slices.EqualFunc(got, want, s.same) {
		return fmt.Errorf("replies % x, want % x (flush ACK can be absent: %t)", got, s.want, s.flush)
	}
	return nil
}

// checkMSD checks that got is one [00 44] reply with a 16-byte record.
func checkMSD(got [][]byte) error {
	oneRecord := len(got) == 1 && len(got[0]) == 18 && bytes.HasPrefix(got[0], []byte{0x00, 0x44})
	if !oneRecord {
		return fmt.Errorf("replies % x, want one [00 44] reply with a 16-byte record", got)
	}
	return nil
}

// checkConfig checks the frames of a config read of cfg.
func checkConfig(cfg []byte, got [][]byte) error {
	var data []byte
	for i, f := range got {
		head := binary.LittleEndian.AppendUint16([]byte{0x00, 0x40}, uint16(i))
		if i == 0 {
			head = binary.LittleEndian.AppendUint16(head, uint16(len(cfg)))
		}
		chunk, ok := bytes.CutPrefix(f, head)
		if !ok || len(f) > 100 {
			return fmt.Errorf("config read frame %d of %d: % x", i, len(got), f)
		}
		data = append(data, chunk...)
	}
	if !bytes.Equal(data, cfg) {
		return fmt.Errorf("config read gives %d bytes in %d frames, want the %d config bytes", len(data), len(got), len(cfg))
	}
	return nil
}

// Fake is a fake display: it queues the replies of a frame during Write.
type Fake interface {
	Write(frame []byte, withResponse bool) error
	Notifications() <-chan []byte
}

// Run plays the steps of data on f and gives the first difference. panel says
// that f has an 800 x 480 mono panel and the pipe. before sets the fault of a
// step, or gives false to skip it. etag, when not nil, gives the etag of f.
func Run(cfg []byte, panel bool, data []byte, f Fake, before func(Step) bool, etag func() []byte) error {
	steps := script(cfg, panel, data)
	for i, s := range steps {
		if !before(s) {
			continue
		}
		// Step 1: Send the frame and take the replies.
		if err := f.Write(s.Frame, true); err != nil {
			return err
		}
		var got [][]byte
		for len(f.Notifications()) > 0 {
			got = append(got, <-f.Notifications())
		}
		// Step 2: Compare the replies and the etag with the table.
		err := s.check(got)
		wrongEtag := err == nil && etag != nil && !bytes.Equal(etag(), s.Etag)
		if wrongEtag {
			err = fmt.Errorf("etag % x, want % x", etag(), s.Etag)
		}
		if err != nil {
			return fmt.Errorf("step %d of %d: %w\n%s", i, len(steps), err, trace(steps[:i+1]))
		}
	}
	return nil
}

// trace gives the last frames up to the failed step and the rules of that step.
func trace(steps []Step) string {
	var b strings.Builder
	for _, s := range steps[max(0, len(steps)-8):] {
		fmt.Fprintf(&b, "  sent % x (%d bytes)\n", s.Frame[:min(len(s.Frame), 24)], len(s.Frame))
	}
	for _, r := range steps[len(steps)-1].rules {
		fmt.Fprintf(&b, "  %s\n", r)
	}
	return b.String()
}

// Seeds gives one input for each fixed fake bug of the class (926f0a9, e7fde8b,
// c975a65, 0a9cd35, a2578f7, 6601b6e, in this order, so seed#N stays the same
// input), then two inputs that reach the partial pipe rules and one that clears the config.
func Seeds() [][]byte {
	tag := []byte{1, 0x11, 0x22, 0x33, 0x44}
	setEtag := append([]byte{0, 3, 0, 5}, tag...)
	return [][]byte{
		append(bytes.Clone(setEtag), 6, 2, 0, 31, 7, 1, 9, 3, 4),
		append([]byte{0, 3, 1, 5}, tag...),
		{64, 2},
		{0, 0, 0x12, 0x34, 2, 0xAA, 0xBB},
		{64, 1},
		append(bytes.Clone(setEtag), 6, 6, 0, 31, 7, 1, 9, 3, 4, 11),
		{0, 6, 2, 0, 31, 0, 5, 6, 7, 1, 9, 3, 4, 7, 0, 9, 7, 2, 0},
		{0, 6, 2, 1, 31, 1, 5, 6, 7, 1, 9, 3, 4, 7, 0, 9, 7, 1, 0, 9, 8, 1, 0xA1, 0xB2, 0xC3, 0xD4},
		{64, 9},
	}
}
