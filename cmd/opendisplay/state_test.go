package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func TestLoadStateDamaged(t *testing.T) {
	var errOut bytes.Buffer
	stderr = &errOut
	t.Cleanup(func() { stderr = os.Stderr })
	f := filepath.Join(t.TempDir(), "state.bin")
	if err := os.WriteFile(f, []byte("PDST cut short"), 0o644); err != nil {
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

func TestUploadKeepsAFileThatIsNoState(t *testing.T) {
	s, fd, _ := uploadShell(t, panel{0, 400, 300})
	img, dir := stripes(t, panel{0, 400, 300}, "a.png"), t.TempDir()
	notes, big := filepath.Join(dir, "notes.txt"), filepath.Join(dir, "big")
	if err := os.WriteFile(notes, []byte("my notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, []byte("PDST"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxStateBytes+1); err != nil {
		t.Fatal(err)
	}
	for file, size := range map[string]int64{notes: 8, big: maxStateBytes + 1} {
		_, err := s.exec("upload -state "+file+" "+img, nil)
		if _, ok := errors.AsType[*usageError](err); !ok {
			t.Errorf("-state %s: %v, want a usage error", filepath.Base(file), err)
		}
		if fi, err := os.Stat(file); err != nil || fi.Size() != size {
			t.Errorf("-state %s: the file changed: %v, %v", filepath.Base(file), fi, err)
		}
	}
	if len(fd.image) != 0 {
		t.Error("a refused upload sent a frame")
	}
}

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

func TestSaveStateIsPrivateAndKeepsFixedNameFree(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "state.bin")
	if err := os.Mkdir(f+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveState(f, imaging.PartialState{}); err != nil {
		t.Fatalf("saveState with a folder at FILE.tmp: %v", err)
	}
	fi, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o, want 600", fi.Mode().Perm())
	}
}

// TestStateSaveFailureSaysThatTheImageShows makes the last save of -state fail
// after the display took the frame.
func TestStateSaveFailureSaysThatTheImageShows(t *testing.T) {
	p := panel{0, 400, 300}
	img, dir := stripes(t, p, "a.png"), filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s, fd, _ := uploadShell(t, p)
	fd.onStart = func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	}
	_, err := s.exec("upload -state "+filepath.Join(dir, "s.bin")+" "+img, nil)
	if len(fd.image) == 0 {
		t.Fatal("the display got no image")
	}
	wrongText := !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "the display shows the image")
	if wrongText {
		t.Fatalf("error %v; want the file error and that the image shows", err)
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
