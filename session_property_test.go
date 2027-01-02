package opendisplay

import (
	"bytes"
	"encoding/binary"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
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

func FuzzSessionInnerLength(f *testing.F) {
	f.Add(append([]byte{255}, make([]byte, 255)...))
	f.Add([]byte{3, 1, 2, 3})
	f.Add([]byte{9, 1})
	f.Fuzz(func(t *testing.T, pt []byte) {
		if len(pt) > 1024 {
			return
		}
		key, n := bytes.Repeat([]byte{7}, 16), bytes.Repeat([]byte{5}, 16)
		s, err := newSession(key, n, n, []byte{1, 2, 3, 4})
		if err != nil {
			t.Fatal(err)
		}
		raw := append([]byte{0x00, 0x40}, binary.BigEndian.AppendUint64(append([]byte(nil), s.id...), 1)...)
		got, err := s.open(append(raw, s.ccm.Seal(raw[5:18], pt, raw[:2])...))
		bad := len(pt) == 0 || int(pt[0]) > len(pt)-1
		wrongResult := bad != (err != nil) || !bad && len(got) != 2+int(pt[0])
		if wrongResult {
			t.Fatalf("plaintext of %d bytes: got %d bytes, %v", len(pt), len(got), err)
		}
	})
}

// FuzzSessionReflectedCommand sends each command back to the client, which must not take it as a reply.
// The version and the auth reply come unsealed, so the client takes any bytes with their opcode.
func FuzzSessionReflectedCommand(f *testing.F) {
	f.Add([]byte{0x00, 0x42, 1, 2, 3})
	f.Add([]byte{0x00, 0x81, 0, 9, 9, 9, 9})
	f.Add([]byte{0x00, 0x43})
	f.Fuzz(func(t *testing.T, frame []byte) {
		if len(frame) < 2 || len(frame) > 200 {
			return
		}
		fw := newFakeFW(t)
		fw.key = bytes.Repeat([]byte{3}, 16)
		d := openFake(t, fw)
		sealed, err := d.sess.wrap(frame)
		comesPlain := err == nil && !d.sess.isSealed(sealed)
		if comesPlain {
			return
		}
		if got, err := d.sess.open(sealed); err == nil {
			t.Fatalf("the client took its own command % x as a reply: % x", frame, got)
		}
		fw.notes <- sealed
		if _, err := d.read(time.Second); err == nil {
			t.Fatal("read took a reflected command")
		}
		fw.notes <- fw.sess.seal([]byte{0x00, 0x70})
		if _, err := d.read(time.Second); err != nil {
			t.Fatalf("the reply after a reflected command: %v", err)
		}
	})
}

type repeater struct {
	notes      chan []byte
	start, ack []byte
	stop       chan struct{}
	over       bool
}

func (r *repeater) Notifications() <-chan []byte { return r.notes }
func (r *repeater) MaxFrame() int                { return 244 }
func (r *repeater) Close() error                 { return nil }

// Write answers a START and then repeats the ACK, at most 5000 times.
func (r *repeater) Write(frame []byte, _ bool) error {
	switch protocol.Code(frame) {
	case protocol.CmdFirmwareVersion:
		r.notes <- fwsim.FirmwareVersion(2, 27, 1)
	case protocol.CmdPipeWriteStart:
		r.notes <- r.start
		go func() {
			for range 5000 {
				select {
				case r.notes <- r.ack:
				case <-r.stop:
					return
				}
			}
			r.over = true
			close(r.notes)
		}()
	}
	return nil
}

func FuzzPipeRepeatedACK(f *testing.F) {
	f.Add(false, byte(2), uint32(0))
	f.Add(true, byte(2), uint32(0))
	f.Add(false, byte(0), uint32(0))
	f.Fuzz(func(t *testing.T, selective bool, highest byte, mask uint32) {
		flags := byte(0)
		if selective {
			flags = 1
		}
		r := &repeater{
			notes: make(chan []byte, 1),
			start: []byte{0x00, 0x80, 1, 32, 1, 0xf4, 0, flags},
			ack:   binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, highest}, mask),
			stop:  make(chan struct{}),
		}
		defer close(r.stop)
		d, err := Open(r, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = d.Send(Frame{Data: make([]byte, 48000)}, UploadOptions{Pipe: true, Window: 32, ACKEvery: 1})
		if err != nil && r.over {
			t.Fatalf("the upload ran to the end of 5000 repeated ACKs: %v", err)
		}
	})
}
