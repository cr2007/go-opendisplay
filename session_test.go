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

// Golden vectors from py-opendisplay crypto.py (tools/oracle/gen_crypto.py).
func TestSessionCryptoGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/crypto_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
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
			continue // too short to be sealed on the wire is impossible here
		}
		back, err := sess.open(sealed)
		if err != nil || !bytes.Equal(back, frame) {
			t.Errorf("%d open: %v", i, err)
		}
	}
}

// Firmware seals each reply with the nonce session_id || counter, and the
// counter starts at 0 per session and only grows (encryption.cpp:195-211,
// 696, 810-814). The fake does the same, so Go must refuse a replayed reply,
// an older reply, and a reply with a changed session id.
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
	badID[2] ^= 1 // CCM uses nonce bytes 3..15, so only the id check sees this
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

// TestCommandAndReplyNoncesDiffer is the TLC counterexample of
// spec/tla/Session.tla (SessionToday.cfg): the client seals counter 0 and the
// device seals its reply under counter 0. One key serves both directions and
// the firmware reply counter starts at 0 (encryption.cpp resetNonceState), so
// equal counters give the same CCM (key, nonce): firmware finding H4.
func TestCommandAndReplyNoncesDiffer(t *testing.T) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{3}, 16)
	d := openFake(t, fw)
	seen := map[string]string{}
	for i := range 4 {
		for who, raw := range map[string][]byte{"command": d.sess.(*session).seal([]byte{0x00, 0x70}), "reply": fw.sess.seal([]byte{0x00, 0x70})} {
			n := string(raw[5:18]) // the bytes CCM uses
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

// TestPlaintextPipeACKDropped is the TLC counterexample of spec/tla/Pipe.tla
// (PipeForge.cfg): in an encrypted session the firmware seals every pipe ACK
// (communication.cpp sendResponse), so a plaintext 00 81 ACK comes from
// someone without the key. If read returned it, it would mark chunks as
// received that the device never got.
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
