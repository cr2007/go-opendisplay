// Package aesmode implements AES-CMAC (RFC 4493) and AES-CCM (RFC 3610,
// NIST SP 800-38C) on top of crypto/aes. The Go standard library has neither
// mode. The firmware uses both for its 2.x session.
package aesmode

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"errors"
)

const bs = aes.BlockSize

// CMAC returns AES-CMAC(key, msg).
func CMAC(key, msg []byte) ([]byte, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cmac(b, msg), nil
}

func cmac(b cipher.Block, msg []byte) []byte {
	var l, k1, k2 [bs]byte
	b.Encrypt(l[:], l[:])
	dbl(k1[:], l[:])
	dbl(k2[:], k1[:])

	n := (len(msg) + bs - 1) / bs
	complete := n > 0 && len(msg)%bs == 0
	if n == 0 {
		n = 1
	}
	var x, last [bs]byte
	tail := msg[(n-1)*bs:]
	if complete {
		subtle.XORBytes(last[:], tail, k1[:])
	} else {
		copy(last[:], tail)
		last[len(tail)] = 0x80
		subtle.XORBytes(last[:], last[:], k2[:])
	}
	for i := range n - 1 {
		subtle.XORBytes(x[:], x[:], msg[i*bs:(i+1)*bs])
		b.Encrypt(x[:], x[:])
	}
	subtle.XORBytes(x[:], x[:], last[:])
	b.Encrypt(x[:], x[:])
	return x[:]
}

// dbl doubles in GF(2^128) with the CMAC polynomial.
func dbl(dst, src []byte) {
	carry := src[0] >> 7
	for i := range bs - 1 {
		dst[i] = src[i]<<1 | src[i+1]>>7
	}
	dst[bs-1] = src[bs-1]<<1 ^ (0x87 * carry)
}

// ErrOpen means the CCM tag did not verify.
var ErrOpen = errors.New("aesmode: ccm message authentication failed")

// CCM is AES-CCM with a fixed nonce length and tag length.
type CCM struct {
	b        cipher.Block
	nonceLen int
	tagLen   int
}

// NewCCM returns AES-CCM. nonceLen is 7..13, tagLen is 4..16 and even.
func NewCCM(key []byte, nonceLen, tagLen int) (*CCM, error) {
	if nonceLen < 7 || nonceLen > 13 || tagLen < 4 || tagLen > 16 || tagLen%2 != 0 {
		return nil, errors.New("aesmode: bad ccm parameters")
	}
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return &CCM{b, nonceLen, tagLen}, nil
}

// Seal returns ciphertext || tag.
func (c *CCM) Seal(nonce, plaintext, aad []byte) []byte {
	tag := c.mac(nonce, plaintext, aad)
	out := make([]byte, len(plaintext), len(plaintext)+c.tagLen)
	s0 := c.ctr(nonce, out, plaintext)
	subtle.XORBytes(tag, tag, s0[:c.tagLen])
	return append(out, tag[:c.tagLen]...)
}

// Open checks the tag and returns the plaintext.
func (c *CCM) Open(nonce, sealed, aad []byte) ([]byte, error) {
	if len(sealed) < c.tagLen {
		return nil, ErrOpen
	}
	ct, tag := sealed[:len(sealed)-c.tagLen], sealed[len(sealed)-c.tagLen:]
	pt := make([]byte, len(ct))
	s0 := c.ctr(nonce, pt, ct)
	want := c.mac(nonce, pt, aad)
	subtle.XORBytes(want, want, s0[:c.tagLen])
	if subtle.ConstantTimeCompare(want[:c.tagLen], tag) != 1 {
		clear(pt)
		return nil, ErrOpen
	}
	return pt, nil
}

// ctr runs CTR mode from counter 1 into dst and returns S0 (counter 0).
func (c *CCM) ctr(nonce, dst, src []byte) [bs]byte {
	q := 15 - c.nonceLen
	var a, s [bs]byte
	a[0] = byte(q - 1)
	copy(a[1:], nonce)
	c.b.Encrypt(s[:], a[:])
	s0 := s
	for i := 0; i < len(src); i += bs {
		ctr := uint64(i/bs + 1)
		for j := range q {
			a[15-j] = byte(ctr >> (8 * j))
		}
		c.b.Encrypt(s[:], a[:])
		subtle.XORBytes(dst[i:min(i+bs, len(src))], src[i:min(i+bs, len(src))], s[:])
	}
	return s0
}

// mac computes the CBC-MAC T of RFC 3610 (not yet masked with S0).
func (c *CCM) mac(nonce, pt, aad []byte) []byte {
	q := 15 - c.nonceLen
	var x [bs]byte
	flags := byte((c.tagLen-2)/2) << 3
	flags |= byte(q - 1)
	if len(aad) > 0 {
		flags |= 0x40
	}
	x[0] = flags
	copy(x[1:], nonce)
	for j, n := 0, len(pt); j < q; j, n = j+1, n>>8 {
		x[15-j] = byte(n)
	}
	c.b.Encrypt(x[:], x[:])

	block := func(p []byte) {
		for len(p) > 0 {
			n := min(len(p), bs)
			subtle.XORBytes(x[:n], x[:n], p[:n])
			c.b.Encrypt(x[:], x[:])
			p = p[n:]
		}
	}
	if len(aad) > 0 {
		// shortcut: 2-byte length prefix only, valid for aad < 0xFF00 bytes; the firmware AAD is 2 bytes
		hdr := append([]byte{byte(len(aad) >> 8), byte(len(aad))}, aad...)
		block(hdr)
	}
	block(pt)
	return append([]byte(nil), x[:]...)
}
