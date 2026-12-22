package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

type wireTap struct {
	*fakeDisplay
	log        []byte
	got, total int
	auto       bool
}

// Write logs frame with no random etag and answers it as the firmware does.
func (w *wireTap) Write(frame []byte, resp bool) error {
	op := binary.BigEndian.Uint16(frame)
	if op < 0x70 || op > 0x82 {
		return w.fakeDisplay.Write(frame, resp)
	}
	b := slices.Clone(frame)
	switch {
	case op == 0x80 && len(b) >= 16 && b[3]&2 != 0:
		clear(b[12:16])
	case (op == 0x72 || op == 0x82) && len(b) >= 7:
		clear(b[3:7])
	}
	w.log = append(binary.BigEndian.AppendUint16(w.log, uint16(len(b))), b...)
	switch op {
	case 0x80:
		w.got, w.total, w.auto = 0, int(binary.LittleEndian.Uint32(frame[8:])), frame[3]&3 == 0
		w.notes <- []byte{0x00, 0x80, 1, 1, 1, 244, 0, 3}
	case 0x81:
		w.got += len(frame) - 3
		w.notes <- []byte{0x00, 0x81, frame[2], 0, 0, 0, 0}
		if w.auto && w.got >= w.total {
			w.notes <- []byte{0x00, 0x82}
			w.notes <- []byte{0x00, 0x73}
		}
	case 0x82:
		w.notes <- []byte{0x00, 0x82}
		w.notes <- []byte{0x00, 0x73}
	default:
		return w.fakeDisplay.Write(frame, resp)
	}
	return nil
}

// tapShell gives a shell on a new wireTap of panel p with these transfer modes.
func tapShell(t *testing.T, p panel, modes, partial uint8) (*shell, *wireTap) {
	t.Helper()
	cfg := p.config()
	cfg.Displays[0].TransmissionModes, cfg.Displays[0].PartialUpdateSupport = modes, partial
	fd, err := fakeDisplayWith(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tap := &wireTap{fakeDisplay: fd}
	dev, err := opendisplay.Open(tap, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
	if _, err := l.config(); err != nil {
		t.Fatal(err)
	}
	s := &shell{base: context.Background(), l: l}
	s.open = func(context.Context) (*link, error) {
		s.stop = func() bool { return true }
		return l, nil
	}
	return s, tap
}

// pixels gives the size and the RGBA values of img.
func pixels(img image.Image) []color.RGBA {
	b := img.Bounds()
	out := []color.RGBA{{R: uint8(b.Dx()), G: uint8(b.Dy())}}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out = append(out, color.RGBAModel.Convert(img.At(x, y)).(color.RGBA))
		}
	}
	return out
}

// upright gives the stored image src turned as the EXIF orientation o says.
func upright(src image.Image, o int) *image.Gray {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	dst := image.NewGray(image.Rect(0, 0, ow, oh))
	for y := range oh {
		for x := range ow {
			from := [8]image.Point{{x, y}, {w - 1 - x, y}, {w - 1 - x, h - 1 - y}, {x, h - 1 - y},
				{y, x}, {y, h - 1 - x}, {w - 1 - y, h - 1 - x}, {w - 1 - y, x}}[o-1]
			dst.Set(x, y, src.At(from.X, from.Y))
		}
	}
	return dst
}

// writeImage encodes img to a new file name, as PNG, and gives its path.
func writeImage(t *testing.T, name string, img image.Image) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// FuzzPreviewUploadSameFrame states that preview and upload give equal pixels
// and equal upload frames, for each panel, EXIF orientation, -rotate and -fit.
func FuzzPreviewUploadSameFrame(f *testing.F) {
	f.Add(uint8(56), uint8(24), uint8(0), uint8(0x1a), uint8(1), uint8(6), uint8(0), uint8(0))
	f.Add(uint8(24), uint8(40), uint8(3), uint8(0x02), uint8(0), uint8(5), uint8(1), uint8(1))
	f.Fuzz(func(t *testing.T, w, h, scheme, modes, partial, orient, rot, fit uint8) {
		// Step 1: Make the panel, the flags and the source images.
		p := panel{int(scheme) % 8, 8 + int(w)%73, 8 + int(h)%73}
		caps, err := p.config().Capabilities()
		if err != nil {
			return
		}
		src := image.NewGray(image.Rect(0, 0, 16, 8))
		for i := range src.Pix {
			src.Pix[i] = uint8(i%16*13 + i/16*9)
		}
		if _, _, err := opendisplay.Prepare(src, opendisplay.TargetFor(caps), opendisplay.PrepareOptions{Dither: dither.DefaultOptions()}); err != nil {
			return
		}
		partial %= 3
		o, r, fi := 1+int(orient)%8, int(rot)%4, int(fit)%4
		flags := "-rotate " + strconv.Itoa(r*90) + " -fit " + []string{"contain", "cover", "stretch", "crop"}[fi] + " "
		var j bytes.Buffer
		if err := jpeg.Encode(&j, src, nil); err != nil {
			t.Fatal(err)
		}
		stored, err := jpeg.Decode(bytes.NewReader(j.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		head, err := os.ReadFile(jpegWithOrientation(t, uint16(o), binary.LittleEndian))
		if err != nil {
			t.Fatal(err)
		}
		jpg := filepath.Join(t.TempDir(), "o.jpg")
		if err := os.WriteFile(jpg, append(head[:4+int(binary.BigEndian.Uint16(head[4:]))], j.Bytes()[2:]...), 0o600); err != nil {
			t.Fatal(err)
		}
		up := upright(stored, o)
		bw, inv := image.NewGray(up.Rect), image.NewGray(up.Rect)
		for i, v := range up.Pix {
			bw.Pix[i] = v >> 7 * 255
			inv.Pix[i] = 255 - bw.Pix[i]
		}
		gray := writeImage(t, "g.png", up)
		imgs := []string{writeImage(t, "a.png", bw), writeImage(t, "b.png", inv)}

		oldOut, oldErr, oldTTY := stdout, stderr, st.tty
		var errOut bytes.Buffer
		stdout, stderr, st.tty = &errOut, &errOut, false
		defer func() { stdout, stderr, st.tty = oldOut, oldErr, oldTTY }()
		upload := func(s *shell, args string) {
			if _, err := s.exec("upload "+flags+args, nil); err != nil {
				t.Fatalf("upload %s%s: %v\n%s", flags, args, err, &errOut)
			}
		}
		// Step 2: An EXIF upload equals the upload of the upright image.
		var shown [2][]color.RGBA
		var sent [2][]byte
		for i, args := range []string{"-exif " + jpg, gray} {
			s, tap := tapShell(t, p, modes, partial)
			out := filepath.Join(t.TempDir(), "p.png")
			upload(s, "-preview "+out+" "+args)
			img, err := decodeImage(out)
			if err != nil {
				t.Fatal(err)
			}
			shown[i], sent[i] = pixels(img), tap.log
		}
		if !slices.Equal(shown[0], shown[1]) {
			t.Fatalf("panel %v, orientation %d, %s: the -preview PNG of -exif is not the upright image", p, o, flags)
		}
		if !bytes.Equal(sent[0], sent[1]) {
			t.Fatalf("panel %v, orientation %d, %s: the -exif frame is not the upright frame", p, o, flags)
		}
		// Step 3: The preview shows the pixels of the upload -preview PNG.
		us, utap := tapShell(t, p, modes, partial)
		ps, ptap := tapShell(t, p, modes, partial)
		old := previewShell
		previewShell = func(context.Context, *devFlags) (*shell, error) { return ps, nil }
		defer func() { previewShell = old }()
		m := newPreview(context.Background(), "a.png", nil, false, false)
		m.after = func(time.Duration, tea.Msg) tea.Cmd { return nil }
		m.post = func(tea.Msg) {}
		m.ctrl("fit").i, m.ctrl("rotate").i = fi, r
		show := func(file string) {
			if m.src, err = decodeImage(file); err != nil {
				t.Fatal(err)
			}
			drive(m, settleMsg{m.gen})
			if m.cur == nil || !m.busy.IsZero() {
				t.Fatalf("no preview frame: %s", m.status)
			}
		}
		drive(m, connectPreview(context.Background(), &devFlags{}))
		show(gray)
		if !slices.Equal(pixels(m.cur.view), shown[1]) {
			t.Fatalf("panel %v, %s: the preview view is not the upload -preview PNG", p, flags)
		}
		// Step 4: Seven changed frames in a row give equal upload frames.
		state := filepath.Join(t.TempDir(), "s.bin")
		for n := range 7 {
			utap.log, ptap.log = nil, nil
			upload(us, "-state "+state+" "+imgs[n%2])
			show(imgs[n%2])
			drive(m, press("s"))
			if m.sending || m.bad {
				t.Fatalf("preview send %d: %s", n+1, m.status)
			}
			if !bytes.Equal(utap.log, ptap.log) {
				t.Fatalf("panel %v, modes %#x, partial %d, %s, send %d: preview sends\n% .48x\nupload sends\n% .48x", p, modes, partial, flags, n+1, ptap.log, utap.log)
			}
		}
	})
}
