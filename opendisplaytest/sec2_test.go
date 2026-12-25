package opendisplaytest_test

import (
	"bytes"
	"errors"
	"image"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/opendisplaytest"
)

var key = bytes.Repeat([]byte{7}, 16)

func keyed(t *testing.T) (*opendisplaytest.Display, *opendisplay.Device) {
	t.Helper()
	fd := newPanel(t)
	if err := fd.SetKey(key); err != nil {
		t.Fatal(err)
	}
	d, err := opendisplay.Open(fd.Connect(), key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !d.Encrypted() {
		t.Fatal("no session")
	}
	return fd, d
}

func TestKeySend(t *testing.T) {
	for _, pipe := range []bool{false, true} {
		fd, d := keyed(t)
		_, f := box(image.Rect(0, 0, 64, 64))
		if err := d.Send(f, opendisplay.UploadOptions{Pipe: pipe}); err != nil {
			t.Fatalf("pipe %v: %v", pipe, err)
		}
		u := fd.Uploads()
		oneShown := len(u) == 1 && u[0].Shown && u[0].Pipe == pipe
		if !oneShown {
			t.Fatalf("pipe %v: uploads %+v", pipe, u)
		}
	}
}

func TestKeyUpdate(t *testing.T) {
	fd, d := keyed(t)
	s := &imaging.PartialState{}
	for _, r := range []image.Rectangle{image.Rect(0, 0, 64, 64), image.Rect(8, 8, 72, 72)} {
		if _, err := update(t, d, s, r); err != nil {
			t.Fatal(err)
		}
	}
	u := fd.Uploads()
	fullThenPartial := len(u) == 2 && !u[0].Partial && u[1].Partial && u[1].Shown
	if !fullThenPartial {
		t.Fatalf("uploads %+v; want a full one, then a partial one", u)
	}
}

func TestKeyWrong(t *testing.T) {
	fd := newPanel(t)
	if err := fd.SetKey(key); err != nil {
		t.Fatal(err)
	}
	_, err := opendisplay.Open(fd.Connect(), bytes.Repeat([]byte{8}, 16))
	var se *opendisplay.Sec2Error
	if !errors.As(err, &se) || se.Code != 0x07 {
		t.Fatalf("got %v, want the wrong-key refusal", err)
	}
	_, f := box(image.Rect(0, 0, 8, 8))
	err = open(t, fd).Send(f, opendisplay.UploadOptions{})
	if !errors.Is(err, opendisplay.ErrAuthRequired) {
		t.Fatalf("send with no key: got %v, want ErrAuthRequired", err)
	}
	if u := fd.Uploads(); len(u) != 0 {
		t.Fatalf("uploads %+v; want none", u)
	}
}

func TestKeyRotateUnclaimAndRemove(t *testing.T) {
	fd, d := keyed(t)
	var rotated []byte
	if err := d.RotateKey(func(k []byte) error { rotated = k; return nil }); err != nil {
		t.Fatal(err)
	}
	d, err := opendisplay.Open(fd.Connect(), rotated)
	if err != nil {
		t.Fatalf("open with the new key: %v", err)
	}
	if err := d.Unclaim(); err != nil {
		t.Fatal(err)
	}
	if _, err := opendisplay.Open(fd.Connect(), rotated); !errors.Is(err, opendisplay.ErrUnclaimed) {
		t.Fatalf("open after unclaim: %v, want ErrUnclaimed", err)
	}
	if err := fd.SetKey(nil); err != nil {
		t.Fatal(err)
	}
	open(t, fd)
	if err := fd.SetKey(key[:8]); err == nil {
		t.Fatal("a key of 8 bytes must fail")
	}
}

// claim claims fd with the code that it shows. It gives the device, the saved
// key and the error of Confirm.
func claim(t *testing.T, fd *opendisplaytest.Display) (*opendisplay.Device, []byte, error) {
	t.Helper()
	d := open(t, fd)
	c, err := d.BeginClaim()
	if err != nil {
		t.Fatal(err)
	}
	var saved []byte
	_, err = c.Confirm(fd.ClaimCode(), func(k []byte) error { saved = k; return nil })
	return d, saved, err
}

func TestClaimGivesTheKey(t *testing.T) {
	fd := newPanel(t)
	fd.ClaimMode(0)
	d, saved, err := claim(t, fd)
	if err != nil {
		t.Fatal(err)
	}
	_, f := box(image.Rect(0, 0, 64, 64))
	if err := d.Send(f, opendisplay.UploadOptions{}); err != nil {
		t.Fatalf("send in the session of the claim: %v", err)
	}
	if d, err := opendisplay.Open(fd.Connect(), saved); err != nil || !d.Encrypted() {
		t.Fatalf("open with the saved key: %v", err)
	}
}

func TestClaimRefused(t *testing.T) {
	fd := newPanel(t)
	fd.ClaimMode(0x02)
	_, saved, err := claim(t, fd)
	var se *opendisplay.Sec2Error
	if !errors.As(err, &se) || se.Code != 0x02 {
		t.Fatalf("got %v, want the refusal 0x02", err)
	}
	if _, err := opendisplay.Open(fd.Connect(), saved); !errors.Is(err, opendisplay.ErrUnclaimed) {
		t.Fatalf("open after a refused claim: %v, want ErrUnclaimed", err)
	}
}
