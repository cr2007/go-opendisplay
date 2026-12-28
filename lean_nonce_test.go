package opendisplay

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestNoncesMatchLean seals one frame from each counter of the Lean table. The
// frame must open with the nonce of the table.
func TestNoncesMatchLean(t *testing.T) {
	// Step 1: read the table and make a session of each kind.
	b, err := os.ReadFile("testdata/lean_nonce.txt")
	if err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{7}, 16)
	v2, err := newSession(key, key, key, []byte{0, 0, 0, 1})
	if err != nil {
		t.Fatal(err)
	}
	v2.id = []byte{0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5, 0xA6, 0xA7}
	v3, err := newSec2Session(key, key, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Step 2: compare each row.
	rows := map[string]int{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Fields(line)
		start, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if rows[f[0]]++; rows[f[0]] == 1 {
			checkFirstCounter(t, f[0], start)
		}
		var got string
		if f[0] == "2" {
			got = sealRow(v2, start, unhex(t, f[2]))
		} else {
			got = wrapRow(v3, uint32(start), unhex(t, f[2]), f[3])
		}
		if want := strings.Join(f[2:], " "); got != want {
			t.Fatalf("%s:\n got %s\nwant %s", line, got, want)
		}
	}
	if rows["2"] != 255 || rows["3"] != 424 {
		t.Fatalf("rows %v, want 255 of 2.x and 424 of SEC2", rows)
	}
}

// checkFirstCounter compares the counter of a session after its handshake with
// the first counter of the Lean model.
func checkFirstCounter(t *testing.T, kind string, want uint64) {
	t.Helper()
	key := bytes.Repeat([]byte{7}, 16)
	fw := sec2Fake(t, key, secClaimed)
	if kind == "2" {
		fw = newFakeFW(t)
		fw.key = key
	}
	d, err := Open(fw, key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.authenticate()
	if err != nil {
		t.Fatal(err)
	}
	var got uint64
	switch s := s.(type) {
	case *session:
		got = s.counter
	case *sec2Session:
		got = uint64(s.send)
	}
	if got != want {
		t.Fatalf("a new session of kind %s starts at counter %d, want %d", kind, got, want)
	}
}

// sealRow seals a frame at counter start and gives the row of the table: the
// nonce when it opens the frame, and the next counter.
func sealRow(s *session, start uint64, nonce []byte) string {
	s.counter = start
	raw := s.seal([]byte{0x00, 0x71, 1, 2, 3})
	pt, err := s.ccm.Open(nonce, raw[18:], raw[:2])
	if err != nil || !bytes.Equal(pt, []byte{3, 1, 2, 3}) {
		return fmt.Sprintf("a frame with nonce % x that the nonce of the row does not open", raw[2:18])
	}
	return fmt.Sprintf("%x %d", raw[5:18], s.counter)
}

// wrapRow wraps a frame with the opcode op at send counter start and gives the
// row of the table: the opcode, the answer and the next counter.
func wrapRow(s *sec2Session, start uint32, op []byte, answer string) string {
	s.send = start
	frame := append(bytes.Clone(op), 1, 2, 3)
	raw, err := s.wrap(frame)
	got := "plain"
	switch {
	case errors.Is(err, ErrSessionLost):
		got = "lost"
	case !bytes.Equal(raw, frame):
		got = fmt.Sprintf("a frame % x that the answer of the row does not open", raw)
		nonce, _ := hex.DecodeString(answer)
		if len(nonce) != 13 || !bytes.Equal(nonce[1:5], raw[2:6]) {
			break
		}
		if pt, err := s.h2d.Open(nonce, raw[6:], []byte{sec2Version, op[0], op[1]}); err == nil && bytes.Equal(pt, frame[2:]) {
			got = answer
		}
	}
	return fmt.Sprintf("%x %s %d", op, got, s.send)
}
