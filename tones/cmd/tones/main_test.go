package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/payload"
	"gitlab.com/gomidi/midi/v2"
	"gitlab.com/gomidi/midi/v2/smf"
)

func TestRunMIDI(t *testing.T) {
	// Three low notes at 120 BPM: tones moves them up two octaves.
	var tr smf.Track
	for _, k := range []uint8{45, 47, 49} {
		tr.Add(0, midi.NoteOn(0, k, 100))
		tr.Add(240, midi.NoteOff(0, k))
	}
	tr.Close(0)
	s := smf.New()
	s.TimeFormat = smf.MetricTicks(480)
	s.Add(tr)
	file := filepath.Join(t.TempDir(), "song.mid")
	var b bytes.Buffer
	if _, err := s.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if err := run([]string{"-max-notes", "2", file}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	m := strings.TrimSpace(out.String())
	if want := "A4:250 B4:250"; m != want {
		t.Errorf("stdout %q, want %q", m, want)
	}
	if !strings.Contains(errOut.String(), "moved the melody up by 2 octave") || !strings.Contains(errOut.String(), "(1 note(s))") {
		t.Errorf("stderr %q", errOut.String())
	}
	if _, err := payload.BuzzerMelody(m, payload.DefaultMelodyOptions()); err != nil {
		t.Error(err)
	}
}

func TestRunErrors(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(bad, []byte("not audio"), 0o600)
	for _, args := range [][]string{{}, {"a", "b"}, {bad}, {"/no/such/file"}} {
		if err := run(args, new(bytes.Buffer), new(bytes.Buffer)); err == nil {
			t.Errorf("run(%q): no error", args)
		}
	}
}
