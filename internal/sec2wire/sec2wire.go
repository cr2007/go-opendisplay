// Package sec2wire holds the SEC2 wire code that the client and the fake
// displays share: CMAC, key derivation, nonces, fragments and the plaintext
// opcodes.
package sec2wire

import (
	"encoding/binary"

	"github.com/cr2007/go-opendisplay/internal/aesmode"
)

// SEC2 wire values.
const (
	CmdStatus    = 0x0054 // SEC_STATUS
	CmdClaim     = 0x0055 // SEC_CLAIM
	CmdAuth      = 0x0056 // SEC_AUTH
	Version      = 0x02
	SealedD2H    = 0xE5 // first byte of a sealed reply
	FragLast     = 0x80 // flag of the last fragment
	StateClaimed = 2    // SEC_STATUS state of a claimed display
)

// CMAC gives the AES-CMAC of the joined parts. It panics on a bad key length.
func CMAC(key []byte, parts ...[]byte) []byte {
	var msg []byte
	for _, p := range parts {
		msg = append(msg, p...)
	}
	m, err := aesmode.CMAC(key, msg)
	if err != nil {
		panic(err)
	}
	return m
}

// KDFInput gives the KDF input for label and ctx: counter 1, label, 0,
// ctx and the output length of 128 bits.
func KDFInput(label string, ctx []byte) []byte {
	b := append([]byte{0x01}, label...)
	b = append(append(append(b, 0x00), ctx...), 0x00, 0x80)
	return b
}

// KDF derives a 16-byte key from k for label and ctx.
func KDF(k []byte, label string, ctx []byte) []byte { return CMAC(k, KDFInput(label, ctx)) }

// SessionKeys derives the key of each direction and the session ID from prk
// and the transcript.
func SessionKeys(prk, transcript []byte) (h2d, d2h, sid []byte) {
	return KDF(prk, "OD2/h2d", transcript), KDF(prk, "OD2/d2h", transcript), KDF(prk, "OD2/sid", transcript)
}

// Nonce gives the 13-byte CCM nonce of direction dir and counter ctr.
func Nonce(dir byte, ctr uint32) []byte {
	return append(binary.LittleEndian.AppendUint32([]byte{dir}, ctr), make([]byte, 8)...)
}

// PlainSet reports whether the opcode 0x00 op goes without a seal in a SEC2 session.
func PlainSet(op byte) bool {
	switch op {
	case 0x43, 0x44, 0x46, 0x50, 0x54, 0x55, 0x56:
		return true
	}
	return false
}

// Fragments splits body into SEC2 frames of at most fragMax bytes.
func Fragments(cmd, sub byte, body []byte, fragMax int) [][]byte {
	chunk := fragMax - 4
	var out [][]byte
	for i := 0; i == 0 || i*chunk < len(body); i++ {
		frag := byte(i)
		if (i+1)*chunk >= len(body) {
			frag |= FragLast
		}
		out = append(out, append([]byte{0x00, cmd, sub, frag}, body[i*chunk:min((i+1)*chunk, len(body))]...))
	}
	return out
}
