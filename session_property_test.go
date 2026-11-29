package opendisplay

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// P3: the client session accepts a reply only when its tag is valid, its
// session id is the session's, and its counter is above every counter it has
// accepted; a refused reply never changes that. The fuzzer picks the order of
// the replies and which are forged. Bug of this class: 929e60d (replayed,
// stale and foreign replies were accepted).
func FuzzSessionOpen(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5}, []byte{1, 0, 2, 2, 0, 3, 5})
	f.Add([]byte{9, 9, 9}, []byte{0, 0, 0})
	f.Fuzz(func(t *testing.T, seed, ops []byte) {
		if len(ops) > 64 {
			return
		}
		key := bytes.Repeat([]byte{7}, 16)
		cn, sn := append(make([]byte, 16), seed...)[:16], bytes.Repeat([]byte{5}, 16)
		dev, err := newSession(key, cn, sn, []byte{1, 2, 3, 4})
		if err != nil {
			t.Fatal(err)
		}
		cli, _ := newSession(key, cn, sn, []byte{1, 2, 3, 4})
		var replies [][]byte
		for range 8 {
			replies = append(replies, dev.seal([]byte{0x00, 0x70, byte(len(replies))}))
		}
		var best uint64
		var any bool
		for i, op := range ops {
			raw := bytes.Clone(replies[int(op)%len(replies)])
			kind := op / 64 // 0, 1: as sent; 2: forged byte; 3: wrong session id
			switch kind {
			case 2:
				raw[18+int(op)%(len(raw)-18)] ^= 0x80
			case 3:
				raw[2] ^= 1
			}
			n := binary.BigEndian.Uint64(raw[10:18])
			want := kind < 2 && (!any || n > best)
			_, err := cli.open(raw)
			if (err == nil) != want {
				t.Fatalf("step %d (reply %d, kind %d, counter %d, best %d): accepted %v, want %v (%v)",
					i, int(op)%len(replies), kind, n, best, err == nil, want, err)
			}
			if want {
				best, any = n, true
			}
		}
	})
}
