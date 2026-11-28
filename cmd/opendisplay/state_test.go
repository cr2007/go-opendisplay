package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/cr2007/go-opendisplay/imaging"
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
