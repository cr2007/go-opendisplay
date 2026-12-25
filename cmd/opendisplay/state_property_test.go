package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

type watchedDisplay struct {
	*fakeDisplay
	t      *testing.T
	file   string
	shown  []byte
	stopAt int
	writes int
}

// Write fails the write number w.stopAt. At each refresh, it checks that a
// frame the state file names is both the frame on the panel and the new one.
func (w *watchedDisplay) Write(frame []byte, withResponse bool) error {
	switch protocol.Code(frame) {
	case protocol.CmdDirectWriteStart, protocol.CmdDirectWriteData, protocol.CmdDirectWriteEnd:
		if w.writes++; w.writes == w.stopAt {
			close(w.notes)
			return errors.New("watched: stopped")
		}
	}
	if protocol.Code(frame) == protocol.CmdPipeWriteStart {
		w.notes <- []byte{0xFF, 0x80, protocol.PipeStartNACKEtag, 0x00}
		return nil
	}
	if protocol.Code(frame) != protocol.CmdDirectWriteEnd {
		return w.fakeDisplay.Write(frame, withResponse)
	}
	named, ok := stateImage(w.file)
	namesUnshown := ok && (!bytes.Equal(named, w.shown) || !bytes.Equal(named, w.image))
	if namesUnshown {
		w.t.Error("a stop at the refresh leaves a state file that names a frame the panel may not show")
	}
	err := w.fakeDisplay.Write(frame, withResponse)
	w.shown = bytes.Clone(w.image)
	return err
}

// stateImage gives the panel bytes of the last frame in the state file.
func stateImage(file string) ([]byte, bool) {
	b, err := os.ReadFile(file)
	var s imaging.PartialState
	noFrame := err != nil || s.UnmarshalBinary(b) != nil || s.Etag == 0 || s.Last() == nil
	if noFrame {
		return nil, false
	}
	enc, err := imaging.EncodeImage(s.Last(), imaging.SchemeMono)
	return enc, err == nil
}

// boxPNG writes a white PNG of p with black box number i (none for 0) and
// gives its path.
func boxPNG(t *testing.T, dir string, i int, p panel) string {
	img := image.NewGray(image.Rect(0, 0, p.w, p.h))
	for j := range img.Pix {
		img.Pix[j] = 0xFF
	}
	for y := 4 * i; y < 4*i+8 && i > 0; y++ {
		for x := 8 * i; x < 8*i+16; x++ {
			img.SetGray(x, y, color.Gray{})
		}
	}
	path := filepath.Join(dir, fmt.Sprintf("%d.png", i))
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func FuzzStateFileTrue(f *testing.F) {
	f.Add([]byte{0, 1, 0, 2, 0, 2, 0xC0, 0, 0, 2})
	f.Add([]byte{0, 1, 0x88, 0, 0, 1, 0x60, 0, 0, 1})
	f.Add([]byte{0, 1, 0x41, 2, 0, 3, 0x83, 1, 0, 1})
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 24 {
			return
		}
		p := panel{0, 64, 32}
		dir := t.TempDir()
		file := filepath.Join(dir, "state.bin")
		var imgs []string
		for i := range 4 {
			imgs = append(imgs, boxPNG(t, dir, i, p))
		}
		var o, e bytes.Buffer
		stdout, stderr, st.tty = &o, &e, false
		t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })

		w := &watchedDisplay{t: t, file: file}
		var l *link
		boot := false
		connect := func() {
			c := p.config()
			c.Displays[0].TransmissionModes, c.Displays[0].PartialUpdateSupport = config.TransmissionPipeWrite, uint8(imaging.PartialRegions)
			fd, err := fakeDisplayWith(c)
			if err != nil {
				t.Fatal(err)
			}
			w.fakeDisplay, w.writes, w.stopAt = fd, 0, 0
			dev, err := opendisplay.Open(w, nil)
			if err != nil {
				t.Fatal(err)
			}
			l = &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
			if boot {
				l.rebooted = true
			}
		}
		connect()
		s := &shell{base: context.Background(), open: func(context.Context) (*link, error) { return l, nil }}
		seen := map[int][]byte{}
		for i := 0; i+1 < len(ops); i += 2 {
			kind, arg, k := ops[i]>>6, int(ops[i]&0x3F), int(ops[i+1])%len(imgs)
			switch kind {
			case 1:
				if b, err := os.ReadFile(file); err == nil {
					if err := os.WriteFile(file, b[:len(b)*arg/64], 0o600); err != nil {
						t.Fatal(err)
					}
				}
				continue
			case 3:
				w.shown, boot = nil, true
				l.rebooted = true
				continue
			case 2:
				w.stopAt = 1 + arg
			}
			w.writes = 0
			err := s.run(strings.NewReader("upload -state " + file + " " + imgs[k] + "\n"))
			stopped := w.stopAt > 0 && w.writes >= w.stopAt
			w.stopAt = 0
			switch {
			case stopped:
				connect()
			case err != nil:
				t.Fatalf("step %d: upload of image %d: %v\n%s", i/2, k, err, &e)
			case seen[k] == nil && w.writes == 0:
				t.Fatalf("step %d: image %d was never sent, but the upload sent nothing", i/2, k)
			case seen[k] == nil:
				seen[k] = bytes.Clone(w.shown)
			case !bytes.Equal(seen[k], w.shown):
				t.Fatalf("step %d: the panel does not show image %d after its upload", i/2, k)
			}
			if !stopped {
				boot = false
			}
			if named, ok := stateImage(file); ok && !bytes.Equal(named, w.shown) {
				t.Fatalf("step %d: the state file names a frame that the panel does not show", i/2)
			}
		}
	})
}
