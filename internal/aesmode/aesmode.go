// Package aesmode implements AES-CMAC (RFC 4493) and AES-CCM (RFC 3610,
// NIST SP 800-38C) on top of crypto/aes. The Go standard library has neither
// mode. The firmware uses both for its 2.x session.
package aesmode

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/subtle"
	"encoding/binary"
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

// cmac gives the 16-byte AES-CMAC tag of msg under the cipher b.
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

// dbl writes src times 2 in GF(2^128) to dst, as CMAC subkeys need.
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
	badNonceLen := nonceLen < 7 || nonceLen > 13
	badTagLen := tagLen < 4 || tagLen > 16 || tagLen%2 != 0
	if badNonceLen || badTagLen {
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

// ctr writes src XOR the counter stream to dst. It gives block S0, which masks the tag.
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

// mac gives the 16-byte CBC-MAC of nonce, aad and pt, before the mask and the cut.
func (c *CCM) mac(nonce, pt, aad []byte) []byte {
	// Step 1: encrypt block B0.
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

	// Step 2: add the aad, with its length prefix.
	block := func(p []byte) {
		for len(p) > 0 {
			n := min(len(p), bs)
			subtle.XORBytes(x[:n], x[:n], p[:n])
			c.b.Encrypt(x[:], x[:])
			p = p[n:]
		}
	}
	if len(aad) > 0 {
		hdr := binary.BigEndian.AppendUint16(nil, uint16(len(aad)))
		if len(aad) >= 0xFF00 {
			hdr = binary.BigEndian.AppendUint32([]byte{0xFF, 0xFE}, uint32(len(aad)))
		}
		block(append(hdr, aad...))
	}
	// Step 3: add the plaintext.
	block(pt)
	return append([]byte(nil), x[:]...)
}
