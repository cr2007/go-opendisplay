package aesmode

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func h(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func TestCMACRFC4493(t *testing.T) {
	key := h("2b7e151628aed2a6abf7158809cf4f3c")
	msg := h("6bc1bee22e409f96e93d7e117393172aae2d8a571e03ac9c9eb76fac45af8e5130c81c46a35ce411e5fbc1191a0a52eff69f2445df4f9b17ad2b417be66c3710")
	for _, tc := range []struct {
		n    int
		want string
	}{
		{0, "bb1d6929e95937287fa37d129b756746"},
		{16, "070a16b46b4d4144f79bdd9dd04a287c"},
		{40, "dfa66747de9ae63030ca32611497c827"},
		{64, "51f0bebf7e3b9d92fc49741779363cfe"},
	} {
		got, err := CMAC(key, msg[:tc.n])
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, h(tc.want)) {
			t.Errorf("len %d: got %x want %s", tc.n, got, tc.want)
		}
	}
}

func TestCCMRFC3610(t *testing.T) {
	key := h("c0c1c2c3c4c5c6c7c8c9cacbcccdcecf")
	nonce := h("00000003020100a0a1a2a3a4a5")
	aad := h("0001020304050607")
	pt := h("08090a0b0c0d0e0f101112131415161718191a1b1c1d1e")
	want := h("588c979a61c663d2f066d0c2c0f989806d5f6b61dac38417e8d12cfdf926e0")
	c, err := NewCCM(key, 13, 8)
	if err != nil {
		t.Fatal(err)
	}
	got := c.Seal(nonce, pt, aad)
	if !bytes.Equal(got, want) {
		t.Fatalf("seal: got %x want %x", got, want)
	}
	back, err := c.Open(nonce, got, aad)
	if err != nil || !bytes.Equal(back, pt) {
		t.Fatalf("open: %v %x", err, back)
	}
	got[3] ^= 1
	if _, err := c.Open(nonce, got, aad); err != ErrOpen {
		t.Fatalf("tampered frame opened: %v", err)
	}
}

func TestCCMLongAAD(t *testing.T) {
	key := h("000102030405060708090a0b0c0d0e0f")
	nonce := h("101112131415161718191a1b1c")
	c, err := NewCCM(key, 13, 12)
	if err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]string{
		0xFEFF:  "1391152fdc359da4d738318c2f3f4fe7f40dc59720c031",
		0xFF00:  "1391152fdc359da4d738311f74c5b2a3179e38bf9031c2",
		0x10005: "1391152fdc359da4d738310ee4aa7bb69cee028dd68698",
	} {
		aad := make([]byte, n)
		for i := range aad {
			aad[i] = byte(i % 251)
		}
		if got := c.Seal(nonce, []byte("opendisplay"), aad); !bytes.Equal(got, h(want)) {
			t.Errorf("aad of %#x bytes: got %x want %s", n, got, want)
		}
	}
}

func TestNewCCMBounds(t *testing.T) {
	for _, c := range []struct {
		nonce, tag int
		ok         bool
	}{{7, 4, true}, {13, 16, true}, {6, 8, false}, {14, 8, false}, {13, 2, false}, {13, 18, false}, {13, 5, false}} {
		if _, err := NewCCM(make([]byte, 16), c.nonce, c.tag); (err == nil) != c.ok {
			t.Errorf("nonce %d, tag %d: %v; want good %v", c.nonce, c.tag, err, c.ok)
		}
	}
}
