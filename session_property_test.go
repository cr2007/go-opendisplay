package opendisplay

import (
	"bytes"
	"encoding/binary"
	"testing"
)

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
			kind := op / 64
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

type forger struct {
	*fakeFW
	forged []byte
	on     bool
}

// Write queues the forged chunks before the fake display runs a command.
func (f *forger) Write(frame []byte, resp bool) error {
	if f.on {
		for n, rest := 0, f.forged; len(rest) > 0; n++ {
			c := []byte{0x00, 0x40, byte(n), 0}
			if n == 0 {
				c = append(c, byte(len(f.forged)), byte(len(f.forged)>>8))
			}
			k := min(len(rest), 30-len(c))
			f.notes <- append(c, rest[:k]...)
			rest = rest[k:]
		}
	}
	return f.fakeFW.Write(frame, resp)
}

func FuzzPlaintextConfigIgnored(f *testing.F) {
	f.Add([]byte("forged config"))
	f.Add(bytes.Repeat([]byte{0xEE}, 200))
	f.Fuzz(func(t *testing.T, forged []byte) {
		if len(forged) > 1000 {
			return
		}
		fw := &forger{fakeFW: newFakeFW(t), forged: forged}
		fw.key, fw.cfg = bytes.Repeat([]byte{3}, 16), []byte("the real config")
		d, err := Open(fw, fw.key)
		if err != nil {
			t.Fatal(err)
		}
		fw.on = true
		got, err := d.ReadConfig()
		if err != nil || !bytes.Equal(got, fw.cfg) {
			t.Fatalf("config read gave % x, %v; want the sealed config of the display", got, err)
		}
	})
}
