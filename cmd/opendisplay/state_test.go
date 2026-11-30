package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

// A damaged state file must not stop every later upload: it counts as no
// state, so the next upload sends a full frame.
func TestLoadStateDamaged(t *testing.T) {
	var errOut bytes.Buffer
	stderr = &errOut
	t.Cleanup(func() { stderr = os.Stderr })
	f := filepath.Join(t.TempDir(), "state.bin")
	if err := os.WriteFile(f, []byte("cut short"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := loadState(f)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	if b, _ := s.MarshalBinary(); !bytes.Equal(b, mustMarshal(t, imaging.PartialState{})) {
		t.Fatal("a damaged file gives a state that is not empty")
	}
	if errOut.Len() == 0 {
		t.Fatal("no warning for a damaged state file")
	}
}

// saveState replaces the file in one step and leaves no temp file.
func TestSaveStateReplaces(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "state.bin")
	if err := os.WriteFile(f, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var s imaging.PartialState
	if err := saveState(f, s); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(f)
	if !bytes.Equal(got, mustMarshal(t, s)) {
		t.Fatalf("file holds %q", got)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("%d files in the folder, want 1 (no temp file left)", len(ents))
	}
}

func mustMarshal(t *testing.T, s imaging.PartialState) []byte {
	t.Helper()
	b, err := s.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The state file is empty while a frame goes out, so a process that stops
// before the save leaves no state, not a stale one (spec/tla/State.tla,
// StateCrash.cfg).
func TestStateEmptyDuringSend(t *testing.T) {
	p := panel{0, 400, 300}
	fd, err := fakeDisplayWith(p.config())
	if err != nil {
		t.Fatal(err)
	}
	dev, err := opendisplay.Open(fd, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
	s := &shell{base: context.Background(), open: func(context.Context) (*link, error) { return l, nil }}
	var o, e bytes.Buffer
	stdout, stderr, st.tty = &o, &e, false
	t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })

	f := filepath.Join(t.TempDir(), "state.bin")
	img := stripes(t, p, "a.png")
	var during [][]byte
	fd.onStart = func() {
		b, _ := os.ReadFile(f)
		during = append(during, b)
	}
	in := "upload -state " + f + " " + img + "\nupload -state " + f + " " + img + "\n"
	if err := s.run(strings.NewReader(in)); err != nil {
		t.Fatalf("run: %v\n%s", err, &e)
	}
	empty := mustMarshal(t, imaging.PartialState{})
	if len(during) != 2 || !bytes.Equal(during[1], empty) {
		t.Fatalf("%d sends; the state during the last one is not empty", len(during))
	}
	if after, _ := os.ReadFile(f); bytes.Equal(after, empty) {
		t.Fatal("no state saved after the send")
	}
}
