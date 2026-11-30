package opendisplay

import (
	"bytes"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/imaging"
)

// Regression: a failed renew set the session to nil, so the next commands went out in plaintext.
func TestFailedRenewKeepsSession(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{4}, 16)
	d := openFake(t, fw)
	d.SetSessionTimeout(time.Minute)
	d.sess.(*session).started = time.Now().Add(-time.Hour)
	fw.authFails = 1
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err == nil {
		t.Fatal("upload succeeded although the renew failed")
	}
	if !d.Encrypted() {
		t.Fatal("failed renew dropped the session")
	}
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.plain != 0 {
		t.Fatalf("%d commands went out in plaintext", fw.plain)
	}
}

func TestSealCounterIsUniqueAcrossGoroutines(t *testing.T) {
	s, err := newSession(bytes.Repeat([]byte{1}, 16), make([]byte, 16), make([]byte, 16), []byte{0, 0, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 500 {
				s.seal([]byte{0x00, 0x71, 1})
			}
		})
	}
	wg.Wait()
	if s.counter != 2000 {
		t.Fatalf("counter %d, want 2000: nonces repeated", s.counter)
	}
}

// Regression: any START error, not only a compression refusal, sent a second START.
func TestDirectWritePanelBusyDoesNotRetry(t *testing.T) {
	fw := newFakeFW(t)
	fw.startNACK = []byte{0xFF, 0x70, 0x09, 0x00}
	d := openFake(t, fw)
	data := panel()
	err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{})
	if !errors.Is(err, ErrPanelBusy) {
		t.Fatalf("got %v, want ErrPanelBusy", err)
	}
	if fw.directStarts != 1 {
		t.Fatalf("START sent %d times, want 1", fw.directStarts)
	}
}

// Regression: an ACK for frames not yet sent marked them received, so the
// client never resent them when they were lost.
func TestPipeIgnoresACKForUnsentFrames(t *testing.T) {
	fw := newFakeFW(t)
	fw.pipe = true
	forged := []byte{0x00, 0x81, 40, 0xFF, 0xFF, 0xFF, 0xFF} // highest 40, and 8..39 received
	fw.drop = func(idx, attempt int) bool {
		if idx == 0 && attempt == 1 {
			fw.notes <- forged
		}
		return attempt == 1 && idx >= 32 && idx <= 40 // the forged ACK named these before they were sent
	}
	d := openFake(t, fw)
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

// Regression: Reboot returned the transport error when the link dropped during the write.
func TestRebootOnDroppedLinkSucceeds(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	fw.dropLink = true
	if err := d.Reboot(); err != nil {
		t.Fatalf("reboot on a dropped link: %v", err)
	}
}

// Regression: seconds above 65535 wrapped to a short timer.
func TestDeepSleepRejectsLongTimer(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	if err := d.DeepSleep(70000); err == nil {
		t.Fatal("70000 s accepted")
	}
	if fw.writes != 0 {
		t.Fatalf("%d frames sent", fw.writes)
	}
}

// Regression: the inner length byte wrapped for a sealed payload above 255 bytes.
func TestSealedPayloadLimit(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{5}, 16)
	d := openFake(t, fw)
	before := fw.writes
	if _, err := d.Raw(append([]byte{0x00, 0x71}, make([]byte, 256)...), time.Second); err == nil {
		t.Fatal("256-byte payload accepted in a session")
	}
	if fw.writes != before {
		t.Fatal("the frame was sent")
	}
}

// A link that is already closed fails at once. Before, Reboot returned nil
// and sent nothing, and a read wrote to the closed link.
func TestClosedLinkReturnsDisconnected(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	close(fw.notes)
	if err := d.Reboot(); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("Reboot: %v, want ErrDisconnected", err)
	}
	if _, err := d.FirmwareVersion(); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("FirmwareVersion: %v, want ErrDisconnected", err)
	}
	if fw.writes != 0 {
		t.Fatalf("%d frames sent on a closed link", fw.writes)
	}
}

// A link that drops during a command write gives ErrDisconnected, not the
// transport error, so a caller can tell a drop apart.
func TestDropDuringWriteReturnsDisconnected(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	fw.dropLink = true
	if _, err := d.FirmwareVersion(); !errors.Is(err, ErrDisconnected) {
		t.Fatalf("FirmwareVersion: %v, want ErrDisconnected", err)
	}
}

// A display can send a step-1 challenge twice. The second one can come after
// the handshake and the drain, so it is not the reply to the next command.
func TestStrayChallengeIsSkipped(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{6}, 16)
	d := openFake(t, fw)
	fw.strayChallenge = true
	if _, err := d.FirmwareVersion(); err != nil {
		t.Fatalf("FirmwareVersion after a stray challenge: %v", err)
	}
}
