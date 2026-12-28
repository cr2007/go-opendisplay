package opendisplay

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/internal/aesmode"
	"github.com/cr2007/go-opendisplay/protocol"
)

type keyRig struct {
	t         *testing.T
	fw        *fakeFW
	twoX      bool
	writes    int
	dropAt    int
	dropReply bool
	claims    byte

	body             []byte
	fragMax          int
	priv             *ecdh.PrivateKey
	qc, qd, nd, cd   []byte
	tc, prk, pending []byte
}

type keyLink struct {
	r      *keyRig
	out    chan []byte
	closed bool
}

func (l *keyLink) Notifications() <-chan []byte { return l.out }
func (l *keyLink) MaxFrame() int                { return protocol.DefaultMaxFrame }
func (l *keyLink) Close() error {
	if !l.closed {
		l.closed = true
		close(l.out)
	}
	return nil
}

func (l *keyLink) Write(frame []byte, withResponse bool) error {
	if l.closed {
		return errors.New("link closed")
	}
	r := l.r
	r.writes++
	drop := r.writes == r.dropAt
	if drop && !r.dropReply {
		l.Close()
		return errors.New("link lost")
	}
	var replies [][]byte
	switch op := protocol.Code(frame); {
	case r.twoX && op >= 0x0054 && op <= 0x0057:
	case !r.twoX && op == 0x0055:
		replies = r.claim(frame)
	default:
		if err := r.fw.Write(frame, withResponse); err != nil {
			return err
		}
		for len(r.fw.notes) > 0 {
			replies = append(replies, <-r.fw.notes)
		}
	}
	if drop {
		l.Close()
		return nil
	}
	for _, f := range replies {
		l.out <- f
	}
	return nil
}

func (r *keyRig) frags(sub byte, body []byte) [][]byte {
	chunk := r.fragMax - 4
	var out [][]byte
	for i := 0; i == 0 || i*chunk < len(body); i++ {
		frag := byte(i)
		if (i+1)*chunk >= len(body) {
			frag |= sec2FragLast
		}
		out = append(out, append([]byte{0x00, 0x55, sub, frag}, body[i*chunk:min((i+1)*chunk, len(body))]...))
	}
	return out
}

func (r *keyRig) claim(frame []byte) [][]byte {
	r.body = append(r.body, frame[4:]...)
	if frame[3]&sec2FragLast == 0 {
		return nil
	}
	sub, body := frame[2], r.body
	r.body = nil
	s := r.fw.sec2
	refuse := [][]byte{{0xFF, 0x55, sub, 0x05}}
	switch {
	case sub == 0x04:
		r.pending = nil
		return [][]byte{{0x00, 0x55, sub, sec2FragLast}}
	case s.state == secClaimed:
		return refuse
	case sub == 0x01:
		r.fragMax, r.qc = int(body[1]), body[2:66]
		var err error
		if r.priv, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
			r.t.Fatal(err)
		}
		r.qd, r.nd = r.priv.PublicKey().Bytes()[1:], bytes.Repeat([]byte{0xD8}, 16)
		r.cd = cmac(r.nd, []byte("OD2/commit"), s.uid, r.qd, r.qc)
		return r.frags(sub, append(append([]byte{0}, r.qd...), r.cd...))
	case sub == 0x02 && r.priv != nil:
		peer, err := ecdh.P256().NewPublicKey(append([]byte{0x04}, r.qc...))
		if err != nil {
			r.t.Fatal(err)
		}
		z, _ := r.priv.ECDH(peer)
		r.tc = append([]byte("OD2/claim"), sec2Version, 0)
		for _, p := range [][]byte{s.uid, r.qc, r.qd, body, r.nd} {
			r.tc = append(r.tc, p...)
		}
		r.prk = cmac(make([]byte, 16), z)
		r.claims++
		r.pending = bytes.Repeat([]byte{0xC0 + r.claims}, 16)
		ccm, err := aesmode.NewCCM(sec2KDF(r.prk, "OD2/wrap", r.tc), 13, 12)
		if err != nil {
			r.t.Fatal(err)
		}
		w := ccm.Seal(make([]byte, 13), r.pending, append([]byte("OD2/wrap"), s.uid...))
		return r.frags(sub, append(append([]byte(nil), r.nd...), w...))
	case sub == 0x03 && r.pending != nil:
		kConf := sec2KDF(r.pending, "OD2/k-conf", s.uid)
		if !bytes.Equal(body, sec2KDF(kConf, "OD2/claim-c", r.tc)) {
			return [][]byte{{0xFF, 0x55, sub, 0x07}}
		}
		s.kDev, s.state, s.sess, r.pending = r.pending, secClaimed, nil, nil
		return r.frags(sub, append(sec2KDF(kConf, "OD2/claim-d", r.tc), 0x10, 0x0E))
	}
	return [][]byte{{0xFF, 0x55, sub, 0x01}}
}

func (r *keyRig) connect() *keyLink {
	if r.fw.sec2 != nil {
		r.fw.sec2.sess, r.fw.sec2.body = nil, nil
	}
	r.fw.sess, r.body, r.priv, r.pending = nil, nil, nil, nil
	return &keyLink{r: r, out: make(chan []byte, 4096)}
}

type keyFiles struct{ file, staged []byte }

func (k *keyFiles) promote() { k.file, k.staged = k.staged, nil }

func (k *keyFiles) open(r *keyRig) (*Device, error) {
	l := r.connect()
	d, err := Open(l, k.file)
	var se *Sec2Error
	retryStaged := err != nil && errors.As(err, &se) && se.Code == 0x07 && k.staged != nil
	if retryStaged {
		if d, err = Open(l, k.staged); err == nil {
			k.promote()
		}
	}
	if err != nil && !errors.Is(err, ErrUnclaimed) {
		l.Close()
	}
	return d, err
}

func (k *keyFiles) save(fails bool, to *[]byte) func([]byte) error {
	return func(key []byte) error {
		if fails {
			return errors.New("disk full")
		}
		*to = bytes.Clone(key)
		return nil
	}
}

func (k *keyFiles) step(t *testing.T, r *keyRig, d *Device, op byte) error {
	saveFails, wrongCode := op&0x04 != 0, op&0x08 != 0
	switch op & 0x03 {
	case 0:
		if r.twoX {
			start := time.Now()
			_, err := d.BeginClaim()
			if err == nil || time.Since(start) > time.Second {
				t.Fatalf("claim on firmware 2.x: %v after %v; want a refusal at once", err, time.Since(start))
			}
			return nil
		}
		c, err := d.BeginClaim()
		if err != nil {
			return err
		}
		if c.code == "" {
			t.Fatal("BeginClaim gave no error and no code")
		}
		code := []byte(c.code)
		if wrongCode {
			code[0] = '0' + (code[0]-'0'+1)%10
		}
		var saved []byte
		key, err := c.Confirm(string(code), k.save(saveFails, &saved))
		if err == nil && saved == nil {
			_ = k.save(saveFails, &saved)(key)
		}
		if saved != nil {
			k.file = saved
		}
		return err
	case 1:
		err := d.RotateKey(k.save(saveFails, &k.staged))
		if err == nil {
			k.promote()
		}
		return err
	case 2:
		err := d.Unclaim()
		if err == nil {
			k.file = nil
		}
		return err
	}
	return nil
}

func (k *keyFiles) check(t *testing.T, r *keyRig, i int) {
	s := r.fw.sec2
	claimed := s != nil && s.state == secClaimed
	keyLost := claimed && !bytes.Equal(k.file, s.kDev) && !bytes.Equal(k.staged, s.kDev)
	if keyLost {
		t.Fatalf("after step %d the display has key %x; the key file has %x and the staged file %x", i, s.kDev, k.file, k.staged)
	}
	d, err := k.open(r)
	if errors.Is(err, ErrUnclaimed) && !claimed {
		d.Close()
		return
	}
	if err != nil {
		t.Fatalf("after step %d a valid key exists (claimed %v, key file %x), but open fails: %v", i, claimed, k.file, err)
	}
	if (claimed || r.fw.key != nil) != d.Encrypted() {
		t.Fatalf("after step %d: claimed %v, session %v", i, claimed, d.Encrypted())
	}
	d.Close()
}

func FuzzKeyHeldAndOpens(f *testing.F) {
	f.Add(byte(0), []byte{0x00, 0x01, 0x02})
	f.Add(byte(2), []byte{0x01})
	f.Fuzz(func(t *testing.T, setup byte, ops []byte) {
		if len(ops) > 12 {
			return
		}
		r := &keyRig{t: t, fw: newFakeFW(t), twoX: setup&0x01 != 0}
		k := &keyFiles{}
		key := bytes.Repeat([]byte{0x7A}, 16)
		switch {
		case r.twoX && setup&0x02 != 0:
			r.fw.key, k.file = key, key
		case !r.twoX:
			r.fw.sec2 = &fakeSec2{kDev: key, uid: []byte{0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}}
			if setup&0x02 != 0 {
				r.fw.sec2.state = secClaimed
				k.file = key
			} else {
				r.fw.sec2.kDev = nil
			}
			if setup&0x04 != 0 && k.file == nil {
				k.file = bytes.Repeat([]byte{0x5C}, 16)
			}
		}
		k.check(t, r, -1)
		for i, op := range ops {
			if h := int(op >> 4); h > 0 {
				r.dropAt, r.dropReply = r.writes+(h-1)/2+1, h&1 == 1
			}
			if d, err := k.open(r); err == nil || errors.Is(err, ErrUnclaimed) {
				k.step(t, r, d, op)
				d.Close()
			}
			r.dropAt = 0
			k.check(t, r, i)
		}
	})
}

// runLosing opens the display and runs key command op; write n of the command
// loses its reply, and n 0 loses none.
func (k *keyFiles) runLosing(t *testing.T, r *keyRig, op byte, n int) error {
	d, err := k.open(r)
	if err != nil && !errors.Is(err, ErrUnclaimed) {
		return err
	}
	defer d.Close()
	r.dropAt, r.dropReply = r.writes+n, true
	defer func() { r.dropAt = 0 }()
	return k.step(t, r, d, op)
}

// namesNextStep reports whether err tells the caller the next step.
func namesNextStep(err error) bool {
	return errors.Is(err, ErrUnclaimed) || errors.Is(err, ErrClaimUnknown)
}

// FuzzKeyCommandLostReply loses one reply of a key command. The command or its
// next run must finish or name the next step, and the key on disk must still
// open a claimed display.
func FuzzKeyCommandLostReply(f *testing.F) {
	for op := range byte(3) {
		for n := range byte(8) {
			f.Add(op, n+1)
		}
	}
	f.Fuzz(func(t *testing.T, op, n byte) {
		op %= 3
		r := &keyRig{t: t, fw: newFakeFW(t)}
		r.fw.sec2 = &fakeSec2{uid: []byte{0, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66, 0x77}}
		k := &keyFiles{}
		if op != 0 {
			key := bytes.Repeat([]byte{0x7A}, 16)
			r.fw.sec2.kDev, r.fw.sec2.state, k.file = key, secClaimed, key
		}
		first := k.runLosing(t, r, op, int(n))
		k.check(t, r, 0)
		if first == nil || namesNextStep(first) {
			return
		}
		if err := k.runLosing(t, r, op, 0); err != nil && !namesNextStep(err) {
			t.Fatalf("command %d lost the reply of write %d (%v); the next run fails and names no next step: %v", op, n, first, err)
		}
		k.check(t, r, 1)
	})
}
