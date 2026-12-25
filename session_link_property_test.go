package opendisplay

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"github.com/cr2007/go-opendisplay/protocol"
)

type tap struct {
	fw       *fakeFW
	notes    chan []byte
	inject   bool
	failAuth int
	stray    bool
	data     int
	leaks    []string
	trace    []string
	out, in  map[string]bool
}

func newTap(fw *fakeFW) *tap {
	return &tap{fw: fw, notes: make(chan []byte, 4096), out: map[string]bool{}, in: map[string]bool{}}
}

func (p *tap) Notifications() <-chan []byte { return p.notes }
func (p *tap) MaxFrame() int                { return p.fw.MaxFrame() }
func (p *tap) Close() error                 { return nil }

func (p *tap) sealed(frame []byte) (string, bool) {
	s := p.fw.sess
	notSealed := s == nil || len(frame) < protocol.EnvelopeOverhead || !bytes.Equal(frame[2:10], s.id)
	if notSealed {
		return "", false
	}
	return string(frame[2:18]), true
}

func (p *tap) Write(frame []byte, withResponse bool) error {
	op := protocol.Code(frame)
	p.trace = append(p.trace, fmt.Sprintf("%04x/%d", op, len(frame)))
	mustBeSealed := p.fw.sess != nil && op != protocol.CmdAuthenticate && op != protocol.CmdFirmwareVersion
	if mustBeSealed {
		k, ok := p.sealed(frame)
		if !ok {
			p.leaks = append(p.leaks, fmt.Sprintf("% x", frame[:min(len(frame), 8)]))
			p.notes <- []byte{0x00, byte(op), 0xFF}
			return nil
		}
		p.out[k] = true
	}
	rateLimit := op == protocol.CmdAuthenticate && p.fw.sess != nil && len(frame) == 3 && p.failAuth > 0
	if rateLimit {
		p.failAuth--
		p.notes <- []byte{0x00, 0x50, protocol.AuthRateLimited}
		return nil
	}
	err := p.fw.Write(frame, withResponse)
	if op == protocol.CmdPipeWriteData {
		p.data++
	}
	for {
		select {
		case raw, ok := <-p.fw.notes:
			if !ok {
				close(p.notes)
				return err
			}
			if k, ok := p.sealed(raw); ok {
				p.in[k] = true
			}
			if p.inject && p.stray {
				p.stray = false
				p.notes <- append(append([]byte{0x00, 0x50, protocol.AuthOK}, bytes.Repeat([]byte{0x5B}, 16)...), 0, 0, 0, 1)
			}
			p.notes <- raw
		default:
			injectACK := p.inject && op == protocol.CmdPipeWriteData && p.data == 4
			if injectACK {
				p.notes <- binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, byte(p.data)}, 0xFFFFFFFF)
			}
			return err
		}
	}
}

type linkStep struct {
	ok    bool
	image []byte
}

func runLink(t *testing.T, ops []byte, inject bool) ([]linkStep, *tap) {
	fw := newFakeFW(t)
	fw.key = bytes.Repeat([]byte{3}, 16)
	fw.pipe = true
	fw.drop = func(idx, attempt int) bool { return idx == 2 && attempt == 0 }
	p := newTap(fw)
	p.inject = inject
	d, err := Open(p, fw.key)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var steps []linkStep
	for i, op := range ops {
		p.stray = op&0x40 != 0
		if op&0x20 != 0 {
			p.failAuth = 1
			d.SetSessionTimeout(time.Nanosecond)
		}
		switch op % 2 {
		case 0:
			_, err = d.FirmwareVersion()
		default:
			data := bytes.Repeat([]byte{byte(i), op}, 1000+int(op)*8)
			p.data = 0
			fw.attempts = map[int]int{}
			err = d.Send(Frame{Data: data, Refresh: protocol.RefreshFast}, UploadOptions{Pipe: true})
		}
		d.SetSessionTimeout(0)
		steps = append(steps, linkStep{err == nil, bytes.Clone(fw.image)})
	}
	return steps, p
}

func FuzzSessionLink(f *testing.F) {
	f.Add([]byte{1})
	f.Add([]byte{0, 0x21, 1})
	f.Add([]byte{0x41, 0x40, 1})
	f.Add([]byte{3, 0x22, 5})
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) == 0 || len(ops) > 6 {
			return
		}
		clean, c := runLink(t, ops, false)
		dirty, p := runLink(t, ops, true)
		if leaks := append(c.leaks, p.leaks...); len(leaks) > 0 {
			t.Fatalf("plaintext frames in a session: %v", leaks)
		}
		for k := range p.out {
			if p.in[k] {
				t.Fatalf("one CCM nonce sealed a command and a reply: % x", k)
			}
		}
		if a, b := fmt.Sprint(c.trace), fmt.Sprint(p.trace); a != b {
			t.Fatalf("frames the firmware never sent changed what the client wrote:\n clean %s\n dirty %s", a, b)
		}
		for i := range clean {
			if clean[i].ok != dirty[i].ok || !bytes.Equal(clean[i].image, dirty[i].image) {
				t.Fatalf("step %d (op %#x): frames the firmware never sent changed the result: ok %v, want %v; image equal %v",
					i, ops[i], dirty[i].ok, clean[i].ok, bytes.Equal(clean[i].image, dirty[i].image))
			}
		}
	})
}

func FuzzSessionDropsForgedACK(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3})
	f.Add([]byte{5, 4, 4, 7})
	f.Fuzz(func(t *testing.T, mix []byte) {
		if len(mix) == 0 || len(mix) > 16 {
			return
		}
		fw := newFakeFW(t)
		fw.key = bytes.Repeat([]byte{3}, 16)
		d, err := Open(fw, fw.key)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		var want [][]byte
		for _, m := range mix {
			ack := binary.LittleEndian.AppendUint32([]byte{0x00, 0x81, m}, uint32(m)*0x01010101)
			if m%2 == 0 {
				fw.notes <- ack
				continue
			}
			fw.notes <- fw.sess.seal(ack)
			want = append(want, ack)
		}
		for i, w := range want {
			got, err := d.read(time.Second)
			if err != nil || !bytes.Equal(got, w) {
				t.Fatalf("read %d: got % x (%v), want the sealed ACK % x; a plaintext ACK in a session is forged", i, got, err, w)
			}
		}
	})
}
