// Command tones prints a buzzer melody for "opendisplay buzz -melody".
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/cr2007/go-opendisplay/tones"
)

const usage = `Usage: tones [flags] FILE

tones reads a MIDI, WAV, MP3, FLAC or Ogg Vorbis file and prints a melody
for the buzzer. Use it with the opendisplay command:

  opendisplay buzz -melody "$(tones song.mid)"

MIDI: tones plays the track and channel with the most notes (not the drums
on channel 9). When notes overlap, the highest note plays.

Audio: tones finds the pitch of one voice with the YIN method. It works for
a whistle, a single instrument or a ringtone. It does not work for full
songs with chords or several instruments.

The buzzer plays 400 to 12000 Hz, in steps of 5 ms, for at most 30 s and
104 notes. tones moves notes by octaves into this range and cuts what does
not fit. It writes what it changed to stderr.

Flags:
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "tones:", err)
		}
		os.Exit(2)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tones", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage); fs.PrintDefaults() }
	track := fs.Int("track", -1, "MIDI: play track `N` (0 is the first); -1 picks one")
	channel := fs.Int("channel", -1, "MIDI: play channel `N`, 0 to 15; -1 picks one")
	maxNotes := fs.Int("max-notes", tones.MaxNotesSealed, "cut the melody at `N` notes (104 fits one encrypted frame, 119 a plain one)")
	threshold := fs.Float64("threshold", 0.15, "audio: YIN threshold `T`, 0.1 to 0.15 for clean audio; a higher value finds more notes")
	minNote := fs.Int("min-note", 60, "audio: shortest note in `MS`")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		fs.Usage()
		return errors.New("give one FILE")
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	var notes []tones.Note
	if tones.IsMIDI(data) {
		notes, err = tones.FromMIDI(bytes.NewReader(data), tones.MIDIOptions{Track: *track, Channel: *channel})
	} else {
		var s []float32
		var rate int
		if s, rate, err = tones.Decode(data); err == nil {
			notes, err = tones.FromPCM(s, rate, tones.PCMOptions{Threshold: *threshold, MinNoteMS: *minNote})
		}
	}
	if err != nil {
		return err
	}
	notes, warns := tones.Fit(notes, tones.FitOptions{MaxNotes: *maxNotes})
	for _, w := range warns {
		fmt.Fprintln(stderr, "tones:", w)
	}
	if len(notes) == 0 {
		return errors.New("found no notes")
	}
	_, err = fmt.Fprintln(stdout, tones.Melody(notes))
	return err
}
