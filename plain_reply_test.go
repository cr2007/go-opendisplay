package opendisplay

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

type relay struct {
	*fakeFW
	answer func(op uint16) [][]byte
}

// Write gives a command that answer knows its plaintext replies. The display
// gets only the other commands.
func (r *relay) Write(frame []byte, resp bool) error {
	if r.answer != nil {
		if replies := r.answer(protocol.Code(frame)); replies != nil {
			for _, f := range replies {
				r.notes <- f
			}
			return nil
		}
	}
	return r.fakeFW.Write(frame, resp)
}

// openRelay opens a 2.x session through a relay that has no key.
func openRelay(t *testing.T) (*relay, *Device) {
	r := &relay{fakeFW: newFakeFW(t)}
	r.key, r.pipe = bytes.Repeat([]byte{3}, 16), true
	d, err := Open(r, r.key)
	if err != nil {
		t.Fatal(err)
	}
	return r, d
}

func TestForgedPlainRepliesDoNotFakeAnUpload(t *testing.T) {
	forged := map[uint16][][]byte{
		protocol.CmdPipeWriteStart:   {{0xFF, 0x80, 1, 0}},
		protocol.CmdDirectWriteStart: {{0x00, 0x70}},
		protocol.CmdDirectWriteData:  {{0x00, 0x71}},
		protocol.CmdDirectWriteEnd:   {{0x00, 0x72}, {0x00, 0x73}},
	}
	p := image.NewPaletted(image.Rect(0, 0, 800, 480), color.Palette{color.White, color.Black})
	synctest.Test(t, func(t *testing.T) {
		r, d := openRelay(t)
		var st imaging.PartialState
		o := UploadOptions{Pipe: true, Partial: imaging.PartialRegions, Scheme: imaging.SchemeMono}
		r.answer = func(op uint16) [][]byte { return forged[op] }
		if got, err := d.Update(p, Frame{Data: panel()}, &st, o); err == nil {
			t.Errorf("Update says %v, but the display got %d image bytes", got, len(r.image))
		}
		r.answer = nil
		if got, err := d.Update(p, Frame{Data: panel()}, &st, o); err != nil || r.image == nil {
			t.Errorf("the next Update: %v, %v with %d image bytes, want a full frame", got, err, len(r.image))
		}
	})
}

func TestPlainRepliesOfASession(t *testing.T) {
	_, d := openRelay(t)
	for _, c := range []struct {
		raw  []byte
		take bool
	}{
		{[]byte{0x00, 0x43, 2, 27, 1, 'a', 'b'}, true},
		{[]byte{0x00, 0x50, 0xFF}, true},
		{[]byte{0x00, 0x40, 0xFE}, true},
		{[]byte{0x00, 0x71, 0xFF}, true},
		{[]byte{0x00, 0x41, 0, 0}, true},
		{[]byte{0x00, 0x42, 0, 0}, true},
		{[]byte{0xFF, 0x42, 0, 0}, false},
		{[]byte{0xFF, 0x40, 0}, false},
		{[]byte{0xFF, 0x40, 0, 0}, false},
		{[]byte{0x00, 0x40, 0xFE, 0}, false},
		{[]byte{0x00, 0x44, 1, 2, 3}, false},
		{[]byte{0x00, 0x45, 0, 0}, false},
		{[]byte{0x00, 0x70}, false},
		{[]byte{0x00, 0x72}, false},
		{[]byte{0x00, 0x73}, false},
		{[]byte{0x00, 0x82}, false},
		{[]byte{0xFF, 0x80, 1, 0}, false},
	} {
		if got := d.sess.acceptPlain(c.raw); got != c.take {
			t.Errorf("plaintext % x: accepted %v, want %v", c.raw, got, c.take)
		}
	}
}

type endsInRefresh struct {
	*fakeFW
	after time.Duration
}

func (e endsInRefresh) Write(frame []byte, withResponse bool) error {
	err := e.fakeFW.Write(frame, withResponse)
	if protocol.Code(frame) == protocol.CmdDirectWriteEnd {
		ack := <-e.notes
		<-e.notes
		e.sess = nil
		e.notes <- ack
		time.AfterFunc(e.after, func() { e.notes <- []byte{0x00, 0x73} })
	}
	return err
}

func TestSessionThatEndsInTheRefresh(t *testing.T) {
	for name, c := range map[string]struct {
		life, after time.Duration
		want        error
	}{
		"the life is over":             {30 * time.Second, 30 * time.Second, nil},
		"the display counts in full s": {30 * time.Second, 29 * time.Second, nil},
		"too early, so not proved":     {10 * time.Minute, 30 * time.Second, ErrTimeout},
		"the life is not known":        {0, 30 * time.Second, ErrTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFakeFW(t)
				fw.key = bytes.Repeat([]byte{4}, 16)
				d, err := Open(endsInRefresh{fw, c.after}, fw.key)
				if err != nil {
					t.Fatal(err)
				}
				d.SetSessionTimeout(c.life)
				if err := d.Send(Frame{Data: panel()}, UploadOptions{}); !errors.Is(err, c.want) {
					t.Fatalf("%v, want %v", err, c.want)
				}
			})
		})
	}
}
