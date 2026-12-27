package protocol

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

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
		case "pipe_start":
			var p *PipePartial
			if a[1] == 1 {
				p = &PipePartial{0xA1B2C3D4, 8, 9, 800, 480}
			}
			got, _ = PipeStart(a[0] == 1, 32, 8, 244, 48000, p)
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
	notAssembled := !done || err != nil || !bytes.Equal(r.Bytes(), []byte{1, 2, 3, 4, 5})
	if notAssembled {
		t.Fatalf("chunk 1: %v %v %x", done, err, r.Bytes())
	}
	var dup ConfigReader
	dup.Add([]byte{0x00, 0x40, 0, 0, 9, 0, 1})
	if done, err := dup.Add([]byte{0x00, 0x40, 0, 0, 9, 0, 1}); done || err != nil {
		t.Fatalf("repeated chunk: %v %v", done, err)
	}
	for _, other := range [][]byte{{0x00, 0x40, 0, 0, 9, 0, 2}, {0x00, 0x40, 0, 0, 8, 0, 1}} {
		if _, err := dup.Add(other); err == nil {
			t.Fatalf("chunk 0 came again as % x with no error", other)
		}
	}
}

func TestConfigReaderReordered(t *testing.T) {
	want := []byte{10, 11, 12, 13, 14, 15, 16, 17, 18, 19}
	frames := map[int][]byte{0: {0x00, 0x40, 0, 0, 10, 0, 10, 11}}
	for i := 1; i <= 4; i++ {
		frames[i] = []byte{0x00, 0x40, byte(i), 0, want[2*i], want[2*i+1]}
	}
	var r ConfigReader
	order := []int{1, 0, 3, 4, 2}
	for k, i := range order {
		done, err := r.Add(frames[i])
		if err != nil || done != (k == len(order)-1) {
			t.Fatalf("chunk %d: done %v, err %v", i, done, err)
		}
	}
	if !bytes.Equal(r.Bytes(), want) {
		t.Fatalf("Bytes = %v, want %v", r.Bytes(), want)
	}
}

func TestPipeStartRefusesEtagZero(t *testing.T) {
	if _, err := PipeStart(true, 32, 8, 244, 48000, &PipePartial{OldEtag: 0, W: 8, H: 8}); err == nil {
		t.Fatal("a partial START with old etag 0 was built; the firmware refuses it (NACK 0x05)")
	}
	if b, err := PipeStart(true, 32, 8, 244, 48000, &PipePartial{OldEtag: 1, W: 8, H: 8}); err != nil || len(b) != 24 {
		t.Fatalf("etag 1: %d bytes, %v", len(b), err)
	}
	if _, err := PipeStart(false, 32, 8, 244, 48000, nil); err != nil {
		t.Fatalf("full START: %v", err)
	}
}
