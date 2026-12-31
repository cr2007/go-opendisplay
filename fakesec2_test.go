package opendisplay

import (
	"bytes"
	"errors"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
)

type fakeSec2 struct {
	kDev, uid, body  []byte
	state            byte
	fragMax, refused int
	sess             *fwsim.SEC2Session
	core             fwsim.SEC2
}

// run calls f on the shared fake with the fields of s, then takes them back.
func (s *fakeSec2) run(f func(c *fwsim.SEC2)) {
	c := &s.core
	c.Key, c.UID, c.Body, c.State, c.FragMax, c.Refused, c.Session = s.kDev, s.uid, s.body, s.state, s.fragMax, s.refused, s.sess
	f(c)
	s.kDev, s.uid, s.body, s.state, s.fragMax, s.refused, s.sess = c.Key, c.UID, c.Body, c.State, c.FragMax, c.Refused, c.Session
}

// write runs one frame on the fake SEC2 layer. It gives the plaintext frame for
// the command layer, or nil when it answered the frame or holds a fragment.
func (s *fakeSec2) write(t *testing.T, notes chan []byte, frame []byte) (plain []byte) {
	var err error
	s.run(func(c *fwsim.SEC2) { plain, err = c.Write(notes, frame) })
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

func (s *fakeSec2) seal(frame []byte) (out []byte) {
	s.run(func(c *fwsim.SEC2) { out = c.Seal(frame) })
	return out
}

func sec2Fake(t *testing.T, key []byte, state byte) *fakeFW {
	fw := newFakeFW(t)
	fw.sec2 = &fakeSec2{kDev: key, uid: []byte{0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}, state: state}
	return fw
}

// openSession gives the session that the display holds, a nil pointer for none.
func (f *fakeFW) openSession() any {
	if f.sec2 != nil {
		return f.sec2.sess
	}
	return f.sess
}

// endSession ends the session on the display. The client gets no word of it.
func (f *fakeFW) endSession() {
	f.sess = nil
	if f.sec2 != nil {
		f.sec2.sess = nil
	}
}

func TestSec2PipeUpload(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	fw.pipe = true
	d, err := Open(fw, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !d.Encrypted() {
		t.Fatal("no session")
	}
	data := panel()
	if err := d.Send(Frame{Data: data, Compressed: imaging.Compress(data)}, UploadOptions{Pipe: true}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
	if fw.sec2.refused != 0 {
		t.Fatalf("%d commands went out without the session", fw.sec2.refused)
	}
}

func TestSec2DirectWrite(t *testing.T) {
	key := bytes.Repeat([]byte{9}, 16)
	fw := sec2Fake(t, key, secClaimed)
	d, err := Open(fw, key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	data := panel()
	if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
		t.Fatal(err)
	}
	checkImage(t, fw, data)
}

func TestSec2WrongKey(t *testing.T) {
	fw := sec2Fake(t, bytes.Repeat([]byte{1}, 16), secClaimed)
	_, err := Open(fw, bytes.Repeat([]byte{2}, 16))
	var se *Sec2Error
	if !errors.As(err, &se) || se.Code != 0x07 {
		t.Fatalf("got %v, want the SEC2 wrong-key refusal", err)
	}
}

func TestSec2UnclaimedWithKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	d, err := Open(sec2Fake(t, key, 0), key)
	if !errors.Is(err, ErrUnclaimed) || d == nil {
		t.Fatalf("open: %v; want ErrUnclaimed and the device", err)
	}
	if d.Encrypted() || !d.Unclaimed() {
		t.Fatalf("encrypted %v, unclaimed %v; want an open, unclaimed display", d.Encrypted(), d.Unclaimed())
	}
	if d, err := Open(sec2Fake(t, key, 0), nil); err != nil || d.Unclaimed() {
		t.Fatalf("without a key: %v", err)
	}
}

func TestNotConfigTwoX(t *testing.T) {
	fw := newFakeFW(t)
	fw.notConfig = true
	_, err := Open(fw, bytes.Repeat([]byte{7}, 16))
	var ae *protocol.AuthError
	if !errors.As(err, &ae) || ae.Status != protocol.AuthNotConfig {
		t.Fatalf("got %v, want the not-configured refusal", err)
	}
}

func TestDroppedSessionRecovers(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, fw := range []*fakeFW{newFakeFW(t), sec2Fake(t, key, secClaimed)} {
		fw.key = key
		d, err := Open(fw, key)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		fw.endSession()
		data := panel()
		if err := d.Send(Frame{Data: data}, UploadOptions{}); !errors.Is(err, ErrSessionLost) {
			t.Fatalf("SEC2 %v: got %v, want ErrSessionLost", fw.sec2 != nil, err)
		}
		if err := d.Send(Frame{Data: data}, UploadOptions{}); err != nil {
			t.Fatalf("SEC2 %v: the next command got %v, want a new session", fw.sec2 != nil, err)
		}
		checkImage(t, fw, data)
	}
}

func TestUnclaimedFirmwareWithoutSHA(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, 0)
	fw.noSHA = true
	d, err := Open(fw, key)
	if !errors.Is(err, ErrUnclaimed) || d == nil {
		t.Fatalf("open: %v; want ErrUnclaimed and the device", err)
	}
	v, err := d.FirmwareVersion()
	wrongVersion := err != nil || v.Major != 3 || v.SHA != ""
	if wrongVersion {
		t.Fatalf("version %+v, %v; want 3.x with no SHA", v, err)
	}
}

type sizedLink struct {
	*fakeFW
	payload int
}

func (l sizedLink) NotifyPayload() int { return l.payload }

func TestSec2FragMaxFollowsTheLink(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 16)
	for _, c := range []struct{ payload, want int }{{20, 20}, {185, 185}, {517, 244}, {5, 20}} {
		fw := sec2Fake(t, key, secClaimed)
		d, err := Open(sizedLink{fw, c.payload}, key)
		if err != nil || !d.Encrypted() {
			t.Fatalf("payload %d: open %v", c.payload, err)
		}
		if fw.sec2.fragMax != c.want {
			t.Errorf("payload %d: HELLO frag_max %d, want %d", c.payload, fw.sec2.fragMax, c.want)
		}
	}
	fw := sec2Fake(t, key, secClaimed)
	if _, err := Open(fw, key); err != nil || fw.sec2.fragMax != 244 {
		t.Errorf("link without a size: frag_max %d, %v; want 244", fw.sec2.fragMax, err)
	}
}
