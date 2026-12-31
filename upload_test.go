package opendisplay

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
)

func panel() []byte {
	b := make([]byte, 800*480/8)
	for i := range b {
		if (i/100)%3 == 0 {
			b[i] = byte(i * 37)
		} else {
			b[i] = 0xFF
		}
	}
	return b
}

func openFake(t *testing.T, fw *fakeFW) *Device {
	t.Helper()
	d, err := Open(fw, fw.key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return d
}

func checkImage(t *testing.T, fw *fakeFW, want []byte) {
	t.Helper()
	if !bytes.Equal(fw.image, want) {
		t.Fatalf("device holds %d bytes, want %d identical bytes", len(fw.image), len(want))
	}
}

func TestDirectWriteUncompressed(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data, Refresh: protocol.RefreshFast}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.compressed || fw.refresh != protocol.RefreshFast {
		t.Fatalf("compressed=%v refresh=%d", fw.compressed, fw.refresh)
	}
}

func TestDirectWriteEndsAtTheLastChunk(t *testing.T) {
	fw := newFakeFW(t)
	fw.autoEnd = true
	d := openFake(t, fw)
	data := panel()
	auto, err := d.send(Frame{Data: data, Refresh: protocol.RefreshFast}, UploadOptions{})
	if err != nil || !auto {
		t.Fatalf("send: auto %v, error %v; want the display to end the write", auto, err)
	}
	checkImage(t, fw, data)
	if fw.refresh != -1 || fw.etag != nil {
		t.Fatalf("refresh %d and etag % x after an auto end, want -1 and none", fw.refresh, fw.etag)
	}
}

func TestDirectWriteCompressed(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if !fw.compressed {
		t.Fatal("upload was not compressed")
	}
}

func TestDirectWriteReportsDataThatFitsTheStart(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	data := make([]byte, 800*480/8)
	f := Frame{Data: data, Compressed: imaging.Compress(data)}
	if len(f.Compressed) > protocol.MaxStartPayload/2 {
		t.Fatalf("the blank frame has %d compressed bytes, too many for the START", len(f.Compressed))
	}
	var got [][2]int
	if err := d.Send(f, UploadOptions{Progress: func(n, total int) { got = append(got, [2]int{n, total}) }}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if n := len(f.Compressed); !slices.Equal(got, [][2]int{{n, n}}) {
		t.Fatalf("progress %v, want one report of all %d bytes", got, n)
	}
}

func TestDirectWriteFallsBackWhenCompressionRefused(t *testing.T) {
	fw := newFakeFW(t)
	fw.refuseCompressed = true
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestDirectWriteSendsEtag(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	etag := uint32(0xCAFEBABE)
	if err := d.Send(Frame{Data: panel(), Etag: &etag}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fw.etag, []byte{0xCA, 0xFE, 0xBA, 0xBE}) {
		t.Fatalf("etag % x", fw.etag)
	}
}

func TestPipeUncompressedAutoCompletes(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.refresh != -1 {
		t.Fatalf("client sent END after auto-complete (refresh=%d)", fw.refresh)
	}
}

func TestPipeCompressedExplicitEnd(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data), Refresh: protocol.RefreshFast}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if !fw.compressed || fw.refresh != protocol.RefreshFast {
		t.Fatalf("compressed=%v refresh=%d", fw.compressed, fw.refresh)
	}
}

func TestPipeSelectiveRepeatRecoversLostFrames(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	fw.drop = func(idx, attempt int) bool { return attempt == 1 && (idx == 3 || idx == 10 || idx == 40) }
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestPipeRewindsWithoutSelectiveRepeat(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe, fw.selective = true, false
	fw.drop = func(idx, attempt int) bool { return attempt == 1 && idx == 5 }
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestPipeBusyNACKIsNotNoPipe(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe, fw.pipeBusy = true, 1
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); !errors.Is(err, ErrPanelBusy) {
		t.Fatalf("first send: %v, want ErrPanelBusy", err)
	}
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	if fw.directStarts != 0 {
		t.Fatalf("direct write used %d times, want the pipe", fw.directStarts)
	}
	checkImage(t, fw, data)
}

func TestPipeCompressionRefusedRetriesRaw(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe, fw.refuseCompressed = true, true
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.pipeStarts != 2 {
		t.Fatalf("pipe START sent %d times, want 2", fw.pipeStarts)
	}
}

func TestEncryptedPipeUpload(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe, fw.key = true, bytes.Repeat([]byte{7}, 16)
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestEncryptedDirectWrite(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{9}, 16)
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestWrongKeyFailsAuthentication(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{1}, 16)
	if _, err := Open(fw, bytes.Repeat([]byte{2}, 16)); err == nil {
		t.Fatal("wrong key authenticated")
	}
}

func TestNoKeyOnEncryptedDeviceReportsAuthRequired(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{1}, 16)
	d, _ := Open(fw, nil)
	if _, err := d.ReadConfig(); err != ErrAuthRequired {
		t.Fatalf("got %v, want ErrAuthRequired", err)
	}
}

func TestFirmwareVersionIsPlaintextInSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{3}, 16)
	d := openFake(t, fw)
	v, err := d.FirmwareVersion()
	if err != nil {
		t.Fatal(err)
	}
	wrongVersion := v.Major != 2 || v.Minor != 27 || v.Patch != 1
	if wrongVersion {
		t.Fatalf("version %+v", v)
	}
}

func TestPipeTailProbeNoIdleWait(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 8 {
		fw := newFakeFW(t)
		fw.pipe, fw.panel = true, fwsim.Panel{}
		d := openFake(t, fw)
		data := make([]byte, 4000+i*231)
		for j := range data {
			data[j] = byte(rng.Uint32())
		}
		start := time.Now()
		if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{Pipe: true}); err != nil {
			t.Fatal(err)
		}
		if el := time.Since(start); el > 300*time.Millisecond {
			t.Fatalf("size %d: send took %v; the tail waited for the idle timer", len(data), el)
		}
		checkImage(t, fw, data)
		if fw.directStarts != 0 {
			t.Fatalf("size %d: the upload did not use the pipe", len(data))
		}
	}
}

func pipeRun(t *testing.T, fw *fakeFW, data []byte, total int, explicitEnd bool) (bool, error) {
	t.Helper()
	return pipeRunWait(t, fw, data, total, explicitEnd, 20*time.Millisecond)
}

func pipeRunWait(t *testing.T, fw *fakeFW, data []byte, total int, explicitEnd bool, wait time.Duration) (bool, error) {
	t.Helper()
	fw.pipe, fw.panel = true, fwsim.Panel{}
	d := openFake(t, fw)
	p, _, err := d.negotiatePipe(false, total, withDefaults(UploadOptions{Pipe: true}), nil)
	if err != nil || p == nil {
		t.Fatalf("pipe start: %v, %v", p, err)
	}
	var chunks [][]byte
	for size := p.frame - protocol.PipeFrameOverhead; len(data) > 0; data = data[min(size, len(data)):] {
		chunks = append(chunks, data[:min(size, len(data))])
	}
	return d.sendPipe(chunks, *p, explicitEnd, wait, total, nil)
}

func TestPipeProbesAfterSilence(t *testing.T) {
	fw := newFakeFW(t)
	fw.drop = func(idx, attempt int) bool { return attempt == 1 }
	data := panel()[:1000]
	if auto, err := pipeRun(t, fw, data, len(data), false); !auto || err != nil {
		t.Fatalf("%v, %v; want auto-complete", auto, err)
	}
	checkImage(t, fw, data)
}

func TestPipeGivesUpAfterProbes(t *testing.T) {
	fw := newFakeFW(t)
	fw.drop = func(idx, _ int) bool { return idx == 0 }
	_, err := pipeRun(t, fw, panel()[:1000], 1000, false)
	if err == nil || err.Error() != imageCanShow+": pipe: no ACK progress after 3 probes" {
		t.Fatalf("error %v", err)
	}
	if fw.attempts[0] != 6 {
		t.Fatalf("chunk 0 sent %d times, want 6: the first send, one selective resend, two probes, then an ACK and two probes", fw.attempts[0])
	}
}

// TestPipeTailRecoversFromEachLoss sends short tails with each set of lost first sends, also with
// the first ACK lost. The tail must not wait for the data timeout: 5 s, or 90 s for a raw partial.
func TestPipeTailRecoversFromEachLoss(t *testing.T) {
	for n := 1; n <= 7; n++ {
		for lost := range 1 << n {
			for _, loseACKs := range []int{0, 1} {
				t.Run(fmt.Sprintf("%d chunks, lost %0*b, %d ACKs lost", n, n, lost, loseACKs), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { tailLoss(t, n, lost, loseACKs) })
				})
			}
		}
	}
}

// tailLoss sends n chunks. Bit i of lost says that the first send of chunk i gets lost.
func tailLoss(t *testing.T, n, lost, loseACKs int) {
	fw := newFakeFW(t)
	fw.loseACKs = loseACKs
	fw.drop = func(idx, attempt int) bool { return attempt == 1 && lost>>idx&1 == 1 }
	data := panel()[:n*241]
	began := time.Now()
	if _, err := pipeRunWait(t, fw, data, len(data), true, pipeDataRaw); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took >= pipeDataCompr || !bytes.Equal(fw.raw, data) {
		t.Fatalf("took %v, %d of %d bytes on the display; want all of them in less than %v", took, len(fw.raw), len(data), pipeDataCompr)
	}
}

func TestSendStopsAtAFrameSizeRefusal(t *testing.T) {
	for _, compress := range []bool{false, true} {
		fw := newFakeFW(t)
		fw.pipe, fw.autoEnd = true, true
		d := openFake(t, fw)
		f := Frame{Data: panel()[:47000]}
		if compress {
			f.Compressed = imaging.Compress(f.Data)
		}
		if err := d.Send(f, UploadOptions{Pipe: true}); err == nil || fw.image != nil {
			t.Errorf("compressed %v: Send of 47000 bytes to a panel of 48000: %v, %d bytes shown; want an error and no refresh: the display refused the size", compress, err, len(fw.image))
		}
	}
}

func TestPipeMissingAutoCompleteEnd(t *testing.T) {
	_, err := pipeRun(t, newFakeFW(t), panel()[:1000], 1001, false)
	if err == nil || err.Error() != imageCanShow+": pipe: auto-complete END ACK never arrived" {
		t.Fatalf("error %v", err)
	}
}

func TestPipeExplicitEndStopsAfterLastACK(t *testing.T) {
	fw := newFakeFW(t)
	if auto, err := pipeRun(t, fw, panel()[:1000], 1001, true); auto || err != nil {
		t.Fatalf("%v, %v; want the caller to send END", auto, err)
	}
	if len(fw.raw) != 1000 {
		t.Fatalf("device got %d bytes", len(fw.raw))
	}
}

func TestPipeUnexpectedFrame(t *testing.T) {
	fw := newFakeFW(t)
	fw.drop = func(int, int) bool { fw.reply([]byte{0x00, 0x99}); return true }
	_, err := pipeRun(t, fw, panel()[:1000], 1000, false)
	if err == nil || err.Error() != "pipe: unexpected frame 00 99" {
		t.Fatalf("error %v", err)
	}
}

type nackFirstPipe struct {
	*fakeFW
	done bool
}

func (n *nackFirstPipe) Write(frame []byte, withResponse bool) error {
	if !n.done && protocol.Code(frame) == protocol.CmdPipeWriteStart {
		n.done = true
		n.fakeFW.notes <- []byte{0xFF, 0x80, 0x01, 0x00}
		return nil
	}
	return n.fakeFW.Write(frame, withResponse)
}

func TestPipeNACKFallsBackForOneUpload(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	d, err := Open(&nackFirstPipe{fakeFW: fw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := panel()
	for range 2 {
		if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{Pipe: true}); err != nil {
			t.Fatal(err)
		}
	}
	if fw.directStarts != 1 || fw.pipeStarts != 1 {
		t.Fatalf("direct writes %d, pipe starts %d; want 1 and 1: a NACK must not turn the pipe off", fw.directStarts, fw.pipeStarts)
	}
}

func TestDirectWriteAcceptsLegacyACK(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	fw.legacyACK = true
	data := panel()
	if err := d.Send(Frame{Data: data, Refresh: protocol.RefreshFast}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestGateRefusalsHaveErrors(t *testing.T) {
	for _, c := range []struct {
		gate byte
		want error
	}{{protocol.GateClaimMode, ErrClaimMode}, {protocol.GateQuarantined, ErrQuarantined}, {protocol.GateClaimFirst, ErrClaimFirst}} {
		fw := newFakeFW(t)
		fw.pipe, fw.gate = true, c.gate
		d := openFake(t, fw)
		err := d.Send(Frame{Data: panel()}, UploadOptions{Pipe: true})
		if !errors.Is(err, c.want) {
			t.Errorf("gate 0x%02x: send %v, want %v", c.gate, err, c.want)
		}
		if fw.directStarts != 0 {
			t.Errorf("gate 0x%02x: the client fell back to direct write", c.gate)
		}
		if err := d.LEDStop(0); !errors.Is(err, c.want) {
			t.Errorf("gate 0x%02x: LED stop %v, want %v", c.gate, err, c.want)
		}
	}
}

func TestSealedGateRefusal(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	fw.gate = protocol.GateClaimMode
	if err := d.Send(Frame{Data: panel()}, UploadOptions{}); !errors.Is(err, ErrClaimMode) {
		t.Fatalf("send %v, want ErrClaimMode", err)
	}
}

func TestRefreshFailureNACK(t *testing.T) {
	for _, c := range []struct {
		name  string
		pipe  bool
		compr bool
	}{{"direct write", false, false}, {"pipe, END sent by the display", true, false}, {"pipe, END sent by the client", true, true}} {
		fw := newFakeFW(t)
		fw.pipe, fw.refreshNACK = c.pipe, true
		data := panel()
		f := Frame{Data: data}
		if c.compr {
			f.Compressed = imaging.Compress(data)
		}
		if err := openFake(t, fw).Send(f, UploadOptions{Pipe: c.pipe}); !errors.Is(err, ErrRefreshFailed) {
			t.Errorf("%s: got %v, want ErrRefreshFailed", c.name, err)
		}
	}
}

func TestUploadOptionsFor(t *testing.T) {
	d := config.DisplayConfig{TransmissionModes: config.TransmissionPipeWrite | config.TransmissionStreamingDecompression,
		PartialUpdateSupport: 1, ColorScheme: 3}
	want := UploadOptions{Pipe: true, StreamingDecompress: true, Partial: imaging.PartialUpdateSupport(1), Scheme: imaging.ColorScheme(3)}
	if got := UploadOptionsFor(d); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got := UploadOptionsFor(config.DisplayConfig{}); !reflect.DeepEqual(got, UploadOptions{}) {
		t.Fatalf("no modes: got %+v, want the zero options", got)
	}
}

type scriptLink struct {
	notes  chan []byte
	on     func(frame []byte) [][]byte
	writes int
}

// newScriptLink gives a scriptLink and a device open on it with no key.
func newScriptLink(t *testing.T, on func([]byte) [][]byte) (*scriptLink, *Device) {
	t.Helper()
	l := &scriptLink{notes: make(chan []byte, 64), on: on}
	d, err := Open(l, nil)
	if err != nil {
		t.Fatal(err)
	}
	return l, d
}

// Write counts the frame and queues the replies that l.on gives for it.
func (l *scriptLink) Write(frame []byte, _ bool) error {
	l.writes++
	if l.on != nil {
		for _, f := range l.on(frame) {
			l.notes <- f
		}
	}
	return nil
}

func (l *scriptLink) Notifications() <-chan []byte { return l.notes }
func (l *scriptLink) MaxFrame() int                { return protocol.DefaultMaxFrame }
func (l *scriptLink) Close() error                 { return nil }

func TestRoundTripSkipsStrayChallenges(t *testing.T) {
	challenge := append([]byte{0x00, 0x50, protocol.AuthOK}, make([]byte, 20)...)
	for _, strays := range []int{1, 2, 3, 20} {
		_, d := newScriptLink(t, func([]byte) [][]byte {
			out := slices.Repeat([][]byte{challenge}, strays)
			return append(out, []byte{0x00, 0x44, 1})
		})
		got, err := d.Raw([]byte{0x00, 0x44}, time.Second)
		if err != nil || !bytes.Equal(got, []byte{0x00, 0x44, 1}) {
			t.Errorf("%d stray challenges: reply % x, %v; want the real reply", strays, got, err)
		}
	}
}

func TestRawWithNoWaitDoesNotRead(t *testing.T) {
	l, d := newScriptLink(t, func([]byte) [][]byte { return [][]byte{{0x00, 0x44}} })
	got, err := d.Raw([]byte{0x00, 0x44}, 0)
	notSkipped := got != nil || err != nil || len(l.notes) != 1
	if notSkipped {
		t.Fatalf("reply % x, %v, %d replies left; want no reply and 1 left", got, err, len(l.notes))
	}
}

func TestSilenceAndDropAreSuccessAfterDeepSleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, drop := range []bool{false, true} {
			l, d := newScriptLink(t, nil)
			if drop {
				l.on = func([]byte) [][]byte { close(l.notes); return nil }
			}
			if err := d.DeepSleep(60); err != nil {
				t.Errorf("drop %v: %v; want success", drop, err)
			}
		}
	})
}

func TestPipeEndAllows32StrayACKs(t *testing.T) {
	for strays, ok := range map[int]bool{32: true, 33: false} {
		_, d := newScriptLink(t, func([]byte) [][]byte {
			return append(slices.Repeat([][]byte{fwsim.DataACK(0, 0)}, strays), []byte{0x00, 0x82})
		})
		if err := d.pipeEnd(Frame{}); (err == nil) != ok {
			t.Errorf("%d stray ACKs: %v; want success: %v", strays, err, ok)
		}
	}
}

func TestPipeTailProbeSendsTheBaseOnce(t *testing.T) {
	l, d := newScriptLink(t, nil)
	s := &pipeSender{d: d, chunks: [][]byte{{1}, {2}}, p: pipeParams{window: 32, ackEvery: 8},
		explicitEnd: true, next: 2, highest: -1, tailProbed: -1, maxRetx: 8, timeout: time.Second}
	for range 3 {
		if wait, err := s.wait(); err != nil || wait != pipeTailFlush {
			t.Fatalf("wait %v, %v; want %v", wait, err, pipeTailFlush)
		}
	}
	if l.writes != 1 {
		t.Fatalf("base chunk sent %d times, want 1", l.writes)
	}
}

func TestPipeFailsOnACKsWithoutProgress(t *testing.T) {
	s := &pipeSender{maxRetx: 2, highest: -1}
	for i := 1; i <= 3; i++ {
		if _, err := s.receive(fwsim.DataACK(0, 0)); (err != nil) != (i == 3) {
			t.Fatalf("ACK %d with no progress: %v; want an error at ACK 3 only", i, err)
		}
	}
}

func TestUploadOptionDefaults(t *testing.T) {
	if o := withDefaults(UploadOptions{}); o.Window != 32 || o.ACKEvery != 8 {
		t.Fatalf("window %d, ACK interval %d; want 32 and 8", o.Window, o.ACKEvery)
	}
}

func TestSilentPipeStartTurnsOffAPipeThatNeverWorked(t *testing.T) {
	for _, worked := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) { silentPipeStart(t, worked) })
	}
}

// silentPipeStart uploads with a silent pipe START, after a good pipe upload when worked.
func silentPipeStart(t *testing.T, worked bool) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	send := func(pipe bool) {
		fw.pipe = pipe
		if err := d.Send(Frame{Data: panel()}, UploadOptions{Pipe: true}); err != nil {
			t.Fatal(err)
		}
	}
	if worked {
		send(true)
	}
	send(false)
	if d.noPipe == worked {
		t.Errorf("pipe worked before %v: pipe off %v", worked, d.noPipe)
	}
}

func TestPipeTailSurvivesAStall(t *testing.T) {
	for _, stall := range []time.Duration{1600 * time.Millisecond, 4 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			fw := newFakeFW(t)
			var lost time.Time
			fw.drop = func(idx, attempt int) bool {
				if idx == 5 && attempt == 1 {
					lost = time.Now()
					return true
				}
				return attempt > 1 && time.Since(lost) < stall
			}
			data := panel()[:8*241]
			if _, err := pipeRunWait(t, fw, data, len(data), true, pipeDataCompr); err != nil || !bytes.Equal(fw.raw, data) {
				t.Errorf("a link that stalls for %v: %v, %d of %d bytes", stall, err, len(fw.raw), len(data))
			}
		})
	}
}
