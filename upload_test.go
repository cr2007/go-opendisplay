package opendisplay

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
)

// panel gives the bytes of an 800x480 mono test frame: a pattern in every third
// run of 100 bytes, 0xFF in the others.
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

// openFake opens fw with its key and stops the test on an error.
func openFake(t *testing.T, fw *fakeFW) *Device {
	t.Helper()
	d, err := Open(fw, fw.key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return d
}

// checkImage stops the test when the frame on fw is not want.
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
	if v.Major != 2 || v.Minor != 27 || v.Patch != 1 {
		t.Fatalf("version %+v", v)
	}
}

func TestPipeTailProbeNoIdleWait(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 8 {
		fw := newFakeFW(t)
		fw.pipe = true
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
	}
}

// pipeRun opens fw, starts a raw pipe for total bytes and sends data with
// [Device.sendPipe] and a short timeout. It gives the result of sendPipe.
func pipeRun(t *testing.T, fw *fakeFW, data []byte, total int, explicitEnd bool) (bool, error) {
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
	return d.sendPipe(chunks, *p, explicitEnd, 20*time.Millisecond, total, nil)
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
	if err == nil || err.Error() != "pipe: no ACK progress after 3 probes" {
		t.Fatalf("error %v", err)
	}
	if fw.attempts[0] != 4 {
		t.Fatalf("chunk 0 sent %d times, want 4: the first send, one selective resend, two probes", fw.attempts[0])
	}
}

func TestPipeMissingAutoCompleteEnd(t *testing.T) {
	_, err := pipeRun(t, newFakeFW(t), panel()[:1000], 1001, false)
	if err == nil || err.Error() != "pipe: auto-complete END ACK never arrived" {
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

// Write refuses the first pipe START with NACK 01 and gives each other frame
// to the fake.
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
