package opendisplay

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/payload"
)

// oneNote gives a buzzer config of one 880 Hz note of ms milliseconds.
func oneNote(ms int) payload.BuzzerActivateConfig {
	return payload.BuzzerSingleTone(880, ms, 1)
}

// sendTime gives the time that a small upload takes on d, and its error.
func sendTime(d *Device) (time.Duration, error) {
	start := time.Now()
	err := d.Send(Frame{Data: make([]byte, 16)}, UploadOptions{})
	return time.Since(start), err
}

func TestUploadWaitsForTheMelody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := openFake(t, newFakeFW(t))
		note := oneNote(300)
		if err := d.Buzzer(0, note); err != nil {
			t.Fatal(err)
		}
		got, err := sendTime(d)
		if err != nil {
			t.Fatal(err)
		}
		if want := note.MaxPlayTime(); got < want {
			t.Errorf("Send ended after %v, want %v or more: the refresh holds a note (spec/tla BuzzHeld.cfg)", got, want)
		}
	})
}

func TestStopBuzzerEndsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := openFake(t, newFakeFW(t))
		if err := d.Buzzer(0, oneNote(1275)); err != nil {
			t.Fatal(err)
		}
		if err := d.StopBuzzer(0); err != nil {
			t.Fatal(err)
		}
		if got, err := sendTime(d); err != nil || got > 500*time.Millisecond {
			t.Errorf("Send after StopBuzzer took %v, %v; want no wait", got, err)
		}
	})
}

func TestBuzzerWaitEndsOnADrop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFakeFW(t)
		d := openFake(t, fw)
		if err := d.Buzzer(0, oneNote(1275)); err != nil {
			t.Fatal(err)
		}
		close(fw.notes)
		if got, err := sendTime(d); err == nil || got > 500*time.Millisecond {
			t.Errorf("Send after a drop took %v, %v; want an error at once", got, err)
		}
	})
}

func TestRefusedStopKeepsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFakeFW(t)
		d := openFake(t, fw)
		note := oneNote(1275)
		if err := d.Buzzer(0, note); err != nil {
			t.Fatal(err)
		}
		fw.deviceNACK = 2
		if err := d.StopBuzzer(0); err == nil {
			t.Fatal("a refused stop gave no error")
		}
		if got, err := sendTime(d); err != nil || got < note.MaxPlayTime() {
			t.Errorf("Send after a refused stop took %v, %v; want %v or more", got, err, note.MaxPlayTime())
		}
	})
}
