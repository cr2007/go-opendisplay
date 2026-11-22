package opendisplay

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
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
