package protocol

import (
	"bytes"
	"slices"
	"testing"
)

func pack(frames ...[]byte) []byte {
	var out []byte
	for _, fr := range frames {
		out = append(append(out, byte(len(fr))), fr...)
	}
	return out
}

func FuzzConfigReader(f *testing.F) {
	f.Add(pack([]byte{0x00, 0x40, 0, 0, 5, 0, 1, 2, 3}, []byte{0x00, 0x40, 1, 0, 4, 5}))
	f.Add(pack(
		[]byte{0x00, 0x40, 1, 0, 12, 13},
		[]byte{0x00, 0x40, 0, 0, 10, 0, 10, 11},
		[]byte{0x00, 0x40, 3, 0, 16, 17},
		[]byte{0x00, 0x40, 4, 0, 18, 19},
		[]byte{0x00, 0x40, 2, 0, 14, 15}))
	f.Add(pack([]byte{0x00, 0x40, 0, 0, 9, 0, 1}, []byte{0x00, 0x40, 0, 0, 9, 0, 1}))
	f.Add(pack([]byte{0xFF, 0x40, 0x02}))
	f.Fuzz(func(t *testing.T, data []byte) {
		var r ConfigReader
		for len(data) > 0 {
			n := min(int(data[0]), len(data)-1)
			frame := data[1 : 1+n]
			data = data[1+n:]
			done, err := r.Add(frame)
			if len(r.chunks) > maxConfigChunks {
				t.Fatalf("%d chunks held, limit %d", len(r.chunks), maxConfigChunks)
			}
			doneButIncomplete := done && (err != nil || len(r.Bytes()) != r.Total)
			if doneButIncomplete {
				t.Fatalf("done with %d bytes, total %d, err %v", len(r.Bytes()), r.Total, err)
			}
			if done || err != nil {
				return
			}
		}
	})
}

func FuzzParseAuth(f *testing.F) {
	f.Add(append([]byte{0x00, 0x50, AuthOK}, make([]byte, 20)...))
	f.Add(append([]byte{0x80, 0x50, AuthOK}, make([]byte, 16)...))
	f.Add([]byte{0x00, 0x50, 0x01})
	f.Add(append([]byte{0x00, 0x50, AuthOK}, make([]byte, 15)...))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, frame []byte) {
		frame = slices.Clip(frame)
		nonce, id, err := ParseAuthChallenge(frame)
		if err == nil {
			wantID := []byte{0, 0, 0, 1}
			if len(frame) >= 23 {
				wantID = frame[19:23]
			}
			if !bytes.Equal(nonce, frame[3:19]) || !bytes.Equal(id, wantID) {
				t.Fatalf("challenge % x: nonce % x, device id % x, want id % x", frame, nonce, id, wantID)
			}
		}
		proof, err := ParseAuthSuccess(frame)
		wrongProof := err == nil && (len(frame) != authSuccessLen || !bytes.Equal(proof, frame[3:]))
		if wrongProof {
			t.Fatalf("success % x: proof % x", frame, proof)
		}
		isChallenge := len(frame) == authChallengeLen && nonce != nil
		if IsAuthChallenge(frame) != isChallenge {
			t.Fatalf("% x: IsAuthChallenge gives %v", frame, !isChallenge)
		}
	})
}

func FuzzParsePipe(f *testing.F) {
	f.Add([]byte{0x00, 0x80, 1, 8, 4, 0x00, 0x01, 0})
	f.Add([]byte{0xFF, 0x80, 0x02})
	f.Add([]byte{0x00, 0x81, 5, 1, 0, 0, 0})
	f.Add([]byte{0xFF, 0x81, 3, 5, 1, 0, 0, 0})
	f.Add([]byte{0x00, 0x82})
	f.Add([]byte{0x00, 0x80, 1, 8, 4, 0x00, 0x01})
	f.Fuzz(func(t *testing.T, frame []byte) {
		frame = slices.Clip(frame)
		// Step 1: Make the START reply again from the limits.
		if l, ok, _, err := ParsePipeStart(frame); ok {
			again := append(le16(l.MaxFrame), l.Flags)
			again = append([]byte{0x00, 0x80, l.Version, l.MaxWindow, l.MaxACKEvery}, again...)
			if err != nil || !bytes.Equal(again, frame[:8]) {
				t.Fatalf("START reply % x gives %+v, %v", frame, l, err)
			}
		}
		// Step 2: Make the ACK or NACK again.
		var again []byte
		switch ClassifyPipe(frame) {
		case PipeACK:
			h, m := ParsePipeACK(frame)
			again = append([]byte{0x00, 0x81, h}, le32(m)...)
			AckedIndexes(h, m, 0, func(int) {})
		case PipeNACK:
			code, h, m := ParsePipeNACK(frame)
			again = append([]byte{0xFF, 0x81, code, h}, le32(m)...)
			AckedIndexes(h, m, 300, func(int) {})
		}
		if !bytes.HasPrefix(frame, again) {
			t.Fatalf("% x is read as % x", frame, again)
		}
	})
}
