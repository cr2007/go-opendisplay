package opendisplay

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readJSON[T any](t *testing.T, path string) T {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSessionCryptoGolden(t *testing.T) {
	for i, c := range readJSON[[]map[string]any](t, "testdata/crypto_golden.json") {
		s := func(k string) []byte { return unhex(t, c[k].(string)) }
		key, cn, sn, dev := s("key"), s("client_nonce"), s("server_nonce"), s("device_id")
		if got := cmac(key, sn, cn, dev); !bytes.Equal(got, s("challenge")) {
			t.Errorf("%d challenge: %x", i, got)
		}
		sess, err := newSession(key, cn, sn, dev)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(sess.key, s("session_key")) || !bytes.Equal(sess.id, s("session_id")) {
			t.Errorf("%d session key/id mismatch", i)
		}
		if got := cmac(sess.key, sn, cn, dev); !bytes.Equal(got, s("server_proof")) {
			t.Errorf("%d server proof: %x", i, got)
		}
		sess.counter = uint64(c["counter"].(float64))
		frame := append(s("cmd"), s("payload")...)
		sealed := sess.seal(frame)
		if !bytes.Equal(sealed, s("frame")) {
			t.Errorf("%d sealed frame mismatch\n got %x\nwant %s", i, sealed, c["frame"])
		}
		if !sess.sealed(sealed) {
			continue
		}
		back, err := sess.open(sealed)
		if err != nil || !bytes.Equal(back, frame) {
			t.Errorf("%d open: %v", i, err)
		}
	}
}

func TestReplayedReplyRejected(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{3}, 16)
	d := openFake(t, fw)
	old := fw.sess.seal([]byte{0x00, 0x70})
	cur := fw.sess.seal([]byte{0x00, 0x70})
	if !bytes.Equal(cur[2:10], d.sess.(*session).id) || binary.BigEndian.Uint64(cur[10:18]) != binary.BigEndian.Uint64(old[10:18])+1 {
		t.Fatalf("fake nonce layout: % x, want session id % x and a counter one above the last", cur[2:18], d.sess.(*session).id)
	}
	badID := fw.sess.seal([]byte{0x00, 0x70})
	badID[2] ^= 1
	next := fw.sess.seal([]byte{0x00, 0x70})
	for _, c := range []struct {
		name string
		raw  []byte
		ok   bool
	}{{"fresh", cur, true}, {"replay", cur, false}, {"stale counter", old, false}, {"bad session id", badID, false}, {"next", next, true}} {
		fw.notes <- c.raw
		if _, err := d.read(time.Second); (err == nil) != c.ok {
			t.Errorf("%s: err %v, want ok=%v", c.name, err, c.ok)
		}
	}
}

func TestCommandAndReplyNoncesDiffer(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{3}, 16)
	d := openFake(t, fw)
	seen := map[string]string{}
	for i := range 4 {
		for who, raw := range map[string][]byte{"command": d.sess.(*session).seal([]byte{0x00, 0x70}), "reply": fw.sess.seal([]byte{0x00, 0x70})} {
			n := string(raw[5:18])
			if prev, ok := seen[n]; ok {
				t.Fatalf("%s %d has the CCM nonce of a %s: % x", who, i, prev, raw[5:18])
			}
			seen[n] = who
		}
	}
	if _, err := fw.sess.open(d.sess.(*session).seal([]byte{0x00, 0x70})); err != nil {
		t.Fatalf("the firmware window must take the client counter: %v", err)
	}
}

func TestPlaintextPipeACKDropped(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{3}, 16)
	d := openFake(t, fw)
	forged := []byte{0x00, 0x81, 0x05, 0xFF, 0xFF, 0xFF, 0xFF}
	real := fw.sess.seal([]byte{0x00, 0x81, 0x00, 0x00, 0x00, 0x00, 0x00})
	fw.notes <- forged
	fw.notes <- real
	got, err := d.read(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte{0x00, 0x81, 0x00, 0x00, 0x00, 0x00, 0x00}) {
		t.Fatalf("read returned % x, want the sealed ACK; the plaintext one must be dropped", got)
	}
}

func TestSessionTakesAPlainConfigRefusal(t *testing.T) {
	n := bytes.Repeat([]byte{5}, 16)
	s, err := newSession(bytes.Repeat([]byte{7}, 16), n, n, []byte{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	if !s.acceptPlain([]byte{0x00, 0x40, 0xFE}) || s.acceptPlain([]byte{0x00, 0x40, 0, 0}) {
		t.Fatal("a plain 3-byte config refusal must pass and a plain config chunk must not")
	}
}
