package aesmode

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"testing"
)

func rfc3610(key, nonce, pt, aad []byte, m int) []byte {
	b, _ := aes.NewCipher(key)
	l := 15 - len(nonce)
	block := func(flags byte, n uint64) []byte {
		x := append([]byte{flags}, nonce...)
		return append(x, binary.BigEndian.AppendUint64(nil, n)[8-l:]...)
	}
	flags := byte(8*((m-2)/2) + l - 1)
	if len(aad) > 0 {
		flags |= 64
	}
	var in []byte
	in = append(in, block(flags, uint64(len(pt)))...)
	if len(aad) > 0 {
		var hdr []byte
		switch {
		case len(aad) < 0xFF00:
			hdr = binary.BigEndian.AppendUint16(nil, uint16(len(aad)))
		default:
			hdr = binary.BigEndian.AppendUint32([]byte{0xFF, 0xFE}, uint32(len(aad)))
		}
		a := append(hdr, aad...)
		in = append(in, append(a, make([]byte, (16-len(a)%16)%16)...)...)
	}
	in = append(in, append(bytes.Clone(pt), make([]byte, (16-len(pt)%16)%16)...)...)
	x := make([]byte, 16)
	for i := 0; i < len(in); i += 16 {
		for j := range 16 {
			x[j] ^= in[i+j]
		}
		b.Encrypt(x, x)
	}
	out := make([]byte, len(pt)+m)
	s := make([]byte, 16)
	for i := 0; i < len(pt); i += 16 {
		b.Encrypt(s, block(byte(l-1), uint64(i/16+1)))
		for j := i; j < min(i+16, len(pt)); j++ {
			out[j] = pt[j] ^ s[j-i]
		}
	}
	b.Encrypt(s, block(byte(l-1), 0))
	for j := range m {
		out[len(pt)+j] = x[j] ^ s[j]
	}
	return out
}

func FuzzCCMMatchesRFC3610(f *testing.F) {
	f.Add([]byte("0123456789abcdef"), uint8(13), uint8(8), uint32(0xFF00), []byte("pt"))
	f.Add([]byte("fedcba9876543210"), uint8(7), uint8(16), uint32(5), []byte("plaintext of some length"))
	f.Add([]byte("k"), uint8(10), uint8(4), uint32(0x1FFFF), []byte{})
	f.Fuzz(func(t *testing.T, seed []byte, nl, tl uint8, al uint32, pt []byte) {
		if len(pt) > 1024 {
			return
		}
		key := bytes.Repeat(append(seed, 1), 16)[:16]
		nonceLen, tagLen := 7+int(nl)%7, 4+2*(int(tl)%7)
		nonce := bytes.Repeat([]byte{nl ^ 0x5A}, nonceLen)
		aad := bytes.Repeat([]byte{byte(al)}, int(al%0x20000))
		c, err := NewCCM(key, nonceLen, tagLen)
		if err != nil {
			t.Fatal(err)
		}
		got, want := c.Seal(nonce, pt, aad), rfc3610(key, nonce, pt, aad, tagLen)
		if !bytes.Equal(got, want) {
			t.Fatalf("nonce %d, tag %d, aad %d bytes, plaintext %d bytes: Seal differs from RFC 3610", nonceLen, tagLen, len(aad), len(pt))
		}
		if back, err := c.Open(nonce, got, aad); err != nil || !bytes.Equal(back, pt) {
			t.Fatalf("Open of Seal: %v", err)
		}
		at := int(al) % len(got)
		got[at] ^= 1 << (nl % 8)
		if back, err := c.Open(nonce, got, aad); err == nil || back != nil {
			t.Fatalf("Open takes %d bytes with a wrong bit in byte %d: %v, %v", len(got), at, back, err)
		}
	})
}
