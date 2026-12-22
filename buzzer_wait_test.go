package opendisplay

import (
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/payload"
)

func oneNote(ms int) payload.BuzzerActivateConfig {
	return payload.BuzzerSingleTone(880, ms, 1)
}

func TestUploadWaitsForTheMelody(t *testing.T) {
	d := openFake(t, newFakeFW(t))
	note := oneNote(300)
	if err := d.Buzzer(0, note); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := d.Send(Frame{Data: make([]byte, 16)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, want := time.Since(start), note.MaxPlayTime()-50*time.Millisecond; got < want {
		t.Errorf("Send started after %v, want about %v: the refresh holds a note (spec/tla BuzzHeld.cfg)", got, note.MaxPlayTime())
	}
}

func TestStopBuzzerEndsTheWait(t *testing.T) {
	d := openFake(t, newFakeFW(t))
	if err := d.Buzzer(0, oneNote(1275)); err != nil {
		t.Fatal(err)
	}
	if err := d.StopBuzzer(0); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := d.Send(Frame{Data: make([]byte, 16)}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := time.Since(start); got > 500*time.Millisecond {
		t.Errorf("Send waited %v after StopBuzzer", got)
	}
}

func TestBuzzerWaitEndsOnADrop(t *testing.T) {
	fw := newFakeFW(t)
	d := openFake(t, fw)
	if err := d.Buzzer(0, oneNote(1275)); err != nil {
		t.Fatal(err)
	}
	close(fw.notes)
	start := time.Now()
	if err := d.Send(Frame{Data: make([]byte, 16)}, UploadOptions{}); err == nil {
		t.Fatal("Send after a drop gave no error")
	}
	if got := time.Since(start); got > 500*time.Millisecond {
		t.Errorf("a drop ended the wait after %v, want at once", got)
	}
}
