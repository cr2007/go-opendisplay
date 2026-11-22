package protocol

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// Golden frames from py-opendisplay builders (tools/oracle/gen_protocol.py).
// Multi-part results are joined with '|' (0x7c), as the oracle writes them.
func TestBuildersGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Frames []struct {
			Name  string
			Args  []int64
			Frame string
		}
		Acks []struct {
			HS, Mask, Base int64
			Acked          []int
		}
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	pat := func(n int, mul int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i * mul)
		}
		return b
	}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, []byte("|")) }
	etag := func(v int64) *uint32 {
		if v < 0 {
			return nil
		}
		u := uint32(v)
		return &u
	}
	for _, f := range g.Frames {
		a := f.Args
		var got []byte
		switch f.Name {
		case "deep_sleep":
			got = DeepSleep(int(a[0]))
		case "config_write":
			first, rest := ConfigWrite(pat(int(a[0]), 7))
			got = join(append([][]byte{first}, rest...)...)
		case "dw_start_compressed":
			s, r := DirectWriteStartCompressed(int(a[0]), pat(int(a[1]), 13), int(a[2]))
			got = join(s, r)
		case "dw_end":
			got = DirectWriteEnd(byte(a[0]), etag(a[1]))
		case "pipe_end":
			got = PipeEnd(byte(a[0]), etag(a[1]))
		case "partial_start":
			s, r := PartialStart(0x11223344, 0x55667788, 1, 8, 16, 64, 32, pat(int(a[0]), 3), MaxStartPayload)
			got = join(s, r)
		case "pipe_start":
			var p *PipePartial
			if a[1] == 1 {
				p = &PipePartial{0xA1B2C3D4, 8, 9, 800, 480}
			}
			got = PipeStart(a[0] == 1, 32, 8, 244, 48000, p)
		case "pipe_data":
			got = PipeData(7, []byte{1, 2, 3})
		case "auth1":
			got = AuthStep1()
		case "auth2":
			got, _ = AuthStep2(pat(16, 1), pat(32, 1)[16:])
		default:
			t.Fatalf("unknown case %q", f.Name)
		}
		if hex.EncodeToString(got) != f.Frame {
			t.Errorf("%s %v:\n got %x\nwant %s", f.Name, a, got, f.Frame)
		}
	}
	for _, c := range g.Acks {
		var got []int
		AckedIndexes(byte(c.HS), uint32(c.Mask), int(c.Base), func(i int) { got = append(got, i) })
		slices.Sort(got)
		got = slices.Compact(got)
		if !slices.Equal(got, c.Acked) {
			t.Errorf("ack %+v: got %v", c, got)
		}
	}
}

func TestConfigReader(t *testing.T) {
	var r ConfigReader
	done, err := r.Add([]byte{0x00, 0x40, 0, 0, 5, 0, 1, 2, 3})
	if done || err != nil {
		t.Fatalf("chunk 0: %v %v", done, err)
	}
	done, err = r.Add([]byte{0x00, 0x40, 1, 0, 4, 5})
	if !done || err != nil || !bytes.Equal(r.Bytes(), []byte{1, 2, 3, 4, 5}) {
		t.Fatalf("chunk 1: %v %v %x", done, err, r.Bytes())
	}
	if _, err := (&ConfigReader{}).Add([]byte{0x00, 0x40, 1, 0}); err == nil {
		t.Fatal("out-of-order chunk accepted")
	}
}
