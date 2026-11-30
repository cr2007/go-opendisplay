package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"slices"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/icc"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
)

var uploadCmd = &command{
	name: "upload", args: "[flags] IMAGE", nargs: 1,
	summary: "Send an image to the display.",
	details: "IMAGE is a PNG, JPEG or GIF file, or - for stdin.\nThe command converts an embedded ICC profile to sRGB when it can.\nCtrl-C closes the link and stops the upload.",
	examples: []string{
		"opendisplay upload photo.jpg",
		"opendisplay upload -d AA:BB:CC:DD:EE:FF -fit cover -dither floyd_steinberg photo.jpg",
		"opendisplay upload -dry-run -preview preview.png photo.jpg",
	},
	link:  true,
	exts:  []string{"png", "jpg", "jpeg", "gif", "PNG", "JPG", "JPEG", "GIF"}, // cameras often write uppercase
	flags: uploadFlags,
}

// The values of -fit and -refresh. Completion offers them too.
var (
	fitModes     = map[string]imaging.FitMode{"contain": imaging.FitContain, "cover": imaging.FitCover, "stretch": imaging.FitStretch, "crop": imaging.FitCrop}
	refreshModes = []string{"full", "fast"}
)

func uploadFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	fitName := fs.String("fit", "contain", "fit `MODE`: contain, cover, stretch or crop")
	rotate := fs.Int("rotate", 0, "rotate the image clockwise by `DEGREES`: 0, 90, 180 or 270")
	ditherName := fs.String("dither", "burkes", "dither `MODE`: burkes, floyd_steinberg, atkinson, stucki, sierra,\nsierra_lite, jarvis_judice_ninke, ordered, none or dizzy")
	refresh := fs.String("refresh", "full", "refresh `MODE`: full or fast")
	tone := fs.Float64("tone", 0, "lift the black point by `AMOUNT`, 0 to 1")
	gamut := fs.Float64("gamut", 0, "compress the gamut by `AMOUNT`, 0 to 1")
	ideal := fs.Bool("ideal", false, "use the ideal palettes, not the measured ones")
	noCompress := fs.Bool("no-compress", false, "send raw panel bytes")
	preview := fs.String("preview", "", "write the dithered image to `FILE.png`")
	dryRun := fs.Bool("dry-run", false, "connect, read the config and prepare, but send nothing")
	exact := fs.Bool("exact", false, "send the pixels as they are: the image must be pure black and white at the\npanel size; no fit, resize or dither")
	fullAfter := fs.Int("full-after", 5, "with -state, send a full frame after `N` partial refreshes in a row; 0 never does.\nPartial refreshes fade the black and leave a ghost")
	exif := fs.Bool("exif", false, "turn a JPEG upright as its EXIF orientation tag says (py-opendisplay does not)")
	stateFile := fs.String("state", "", "keep the shown frame in `FILE`; then the next upload sends only the change\n(partial refresh, no flash) when the display allows it. Delete FILE after an\nupload without it")
	return func(ctx context.Context, args []string, open opener) error {
		start := time.Now()
		fit, ok := fitModes[*fitName]
		if !ok {
			return usagef("unknown -fit mode %q", *fitName)
		}
		if *rotate%90 != 0 {
			return usagef("-rotate must be a multiple of 90")
		}
		r := *rotate
		if *exif && args[0] != "-" {
			r += exifRotation(args[0])
		}
		o := opendisplay.PrepareOptions{Fit: fit, Rotate: ((r % 360) + 360) % 360, Dither: dither.DefaultOptions(), Ideal: *ideal}
		var err error
		if o.Dither.Mode, err = dither.ParseMode(*ditherName); err != nil {
			return usagef("%v", err)
		}
		o.Dither.Tone, o.Dither.Gamut = *tone, *gamut
		if !slices.Contains(refreshModes, *refresh) {
			return usagef("-refresh must be full or fast")
		}
		if *fullAfter < 0 {
			return usagef("-full-after must be 0 or more")
		}
		if *stateFile != "" && *noCompress {
			return usagef("-state cannot go with -no-compress: a raw frame ends without its etag")
		}
		var state imaging.PartialState
		if *stateFile != "" {
			if state, err = loadState(*stateFile); err != nil {
				return err
			}
		}
		src, err := decodeImage(args[0])
		if err != nil {
			return err
		}
		l, err := open(ctx)
		if err != nil {
			return err
		}
		dev := l.dev
		c, err := l.config()
		if err != nil {
			return err
		}
		caps, err := c.Capabilities()
		if err != nil {
			return err
		}
		connected := time.Now()
		st.stage("Preparing")
		target := opendisplay.TargetFor(caps)
		if *exact {
			if err := checkExact(src, target, o.Rotate); err != nil {
				return err
			}
			o = exactOptions(o.Rotate, o.Ideal)
		}
		data, idx, err := opendisplay.Prepare(src, target, o)
		if err != nil {
			return err
		}
		f := opendisplay.Frame{Data: data}
		if *refresh == "fast" {
			f.Refresh = protocol.RefreshFast
		}
		disp := c.Displays[0]
		if !*noCompress && (disp.SupportsZip() || disp.SupportsStreamingDecompression()) {
			f.Compressed = imaging.Compress(data)
		}
		if *preview != "" {
			if err := writePreview(*preview, idx, target, o.Rotate); err != nil {
				return err
			}
		}
		prepared := time.Now()
		if *dryRun {
			st.stage("")
			size := kb(len(data))
			if f.Compressed != nil {
				size += ", " + kb(len(f.Compressed)) + " compressed"
			}
			fmt.Fprintf(stderr, "Dry run: frame %s, prepare %s. Nothing sent.\n", size, secs(prepared.Sub(connected)))
			return nil
		}
		var sent time.Time
		uo := opendisplay.UploadOptions{
			Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression(),
			Partial: imaging.PartialUpdateSupport(disp.PartialUpdateSupport), Scheme: imaging.ColorScheme(target.ColorScheme),
			FullAfter: *fullAfter, Rebooted: l.rebooted,
			Progress: func(n, total int) {
				st.stage(sendingText(n, total))
				if n >= total && sent.IsZero() {
					sent = time.Now()
					st.stage("Refreshing panel")
				}
			},
		}
		if *stateFile == "" {
			err = dev.Send(f, uo)
		} else {
			// Empty the file first: a process that stops during the send then
			// leaves no state, not a stale one (spec/tla/State.tla).
			if err := saveState(*stateFile, imaging.PartialState{}); err != nil {
				return err
			}
			var res opendisplay.UpdateResult
			res, err = dev.Update(idx, f, &state, uo)
			if err == nil {
				l.rebooted = false // this link has shown a frame since the boot
			}
			if werr := saveState(*stateFile, state); err == nil { // also after an error: the state is then empty
				err = werr
			}
			switch {
			case err != nil:
			case res == opendisplay.Unchanged:
				st.stage("")
				fmt.Fprintln(stderr, "No pixel changed. Nothing sent.")
				return nil
			case res == opendisplay.UpdatedPartial:
				st.stage("")
				fmt.Fprintf(stderr, "Partial refresh in %s.\n", secs(time.Since(start)))
				return nil
			}
		}
		if err != nil {
			return err
		}
		end := time.Now()
		if sent.IsZero() {
			sent = end
		}
		st.stage("")
		fmt.Fprintln(stderr, doneText(end.Sub(start), connected.Sub(start), prepared.Sub(connected), sent.Sub(prepared), end.Sub(sent)))
		return nil
	}
}

func kb(n int) string { return fmt.Sprintf("%.1f kB", float64(n)/1000) }

func secs(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%d ms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

func sendingText(sent, total int) string {
	return fmt.Sprintf("Sending %d%% (%.1f of %s)", sent*100/max(total, 1), float64(sent)/1000, kb(total))
}

func doneText(total, connect, prepare, send, refresh time.Duration) string {
	return fmt.Sprintf("Done in %s (connect %s, prepare %s, send %s, refresh %s)", secs(total), secs(connect), secs(prepare), secs(send), secs(refresh))
}

// writePreview writes the dithered image in the palette preview colors,
// rotated back to the source orientation.
func writePreview(file string, idx *image.Paletted, t opendisplay.Target, rotate int) error {
	img, err := opendisplay.Preview(idx, t, rotate)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		return err
	}
	return os.WriteFile(file, b.Bytes(), 0o644)
}

// Input caps: a small file can declare a huge image, and stdin has no size.
const (
	maxImagePixels = 64 << 20
	maxImageBytes  = 256 << 20
)

// profileHeadBytes is how much of a file the ICC profile reader gets. PNG and
// JPEG keep the profile before the pixel data, so a large file is not held in
// memory for it.
var profileHeadBytes = 32 << 20

// decodeImage decodes a PNG, JPEG or GIF file, or stdin for "-". It converts
// the pixels to sRGB when the file embeds an ICC profile.
func decodeImage(file string) (image.Image, error) {
	if file != "-" {
		f, err := os.Open(file)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
			if fi.Size() > maxImageBytes {
				return nil, fmt.Errorf("%s holds more than the %d MiB limit", file, maxImageBytes>>20)
			}
			head := make([]byte, min(fi.Size(), int64(profileHeadBytes)))
			if _, err := io.ReadFull(f, head); err != nil {
				return nil, err
			}
			return decodeFrom(f, head, file)
		}
		return readAndDecode(f, file) // a pipe or a device: it reads once only
	}
	return readAndDecode(os.Stdin, "stdin")
}

// readAndDecode reads all of in, up to the byte cap, then decodes it.
func readAndDecode(in io.Reader, name string) (image.Image, error) {
	data, err := io.ReadAll(io.LimitReader(in, maxImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImageBytes {
		return nil, fmt.Errorf("%s holds more than the %d MiB limit", name, maxImageBytes>>20)
	}
	return decodeFrom(bytes.NewReader(data), data, name)
}

// decodeFrom checks the size, then decodes r from its start. head is the start
// of the file, for the ICC profile.
func decodeFrom(r io.ReadSeeker, head []byte, name string) (image.Image, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	if cfg.Width*cfg.Height > maxImagePixels {
		return nil, fmt.Errorf("image %s is %dx%d, above the %d pixel limit", name, cfg.Width, cfg.Height, maxImagePixels)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	return applyProfile(img, head, name), nil
}

// applyProfile converts img to sRGB when the file embeds an ICC profile, as
// py-opendisplay does: it flattens transparency on white, then converts. A
// profile never fails an upload. When the package icc does not support it, the
// pixels stay as they are and one warning line goes to stderr.
func applyProfile(img image.Image, file []byte, name string) image.Image {
	switch img.(type) {
	case *image.Gray, *image.Gray16: // py-opendisplay ignores a profile that is not RGB here
		return img
	}
	raw, err := icc.Extract(file)
	if err == nil && raw == nil {
		return img
	}
	var p *icc.Profile
	if err == nil {
		p, err = icc.Parse(raw)
	}
	if err != nil {
		fmt.Fprintf(stderr, "warning: %s: ignoring the colour profile: %v\n", name, err)
		return img
	}
	if p.IsSRGB() {
		return img
	}
	rgba := imaging.Normalize(img) // can be img itself: img is not used again, so the conversion may write to it
	p.ToSRGB(rgba)
	return rgba
}

// checkExact refuses an image for -exact unless each pixel is opaque pure
// black or white and the image fills the panel after the rotation.
func checkExact(img image.Image, t opendisplay.Target, rotate int) error {
	w, h := t.Width, t.Height
	if (t.Rotation+rotate)%180 != 0 {
		w, h = h, w
	}
	b := img.Bounds()
	if b.Dx() != w || b.Dy() != h {
		return fmt.Errorf("-exact: image is %dx%d, the panel needs %dx%d", b.Dx(), b.Dy(), w, h)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := img.At(x, y).RGBA()
			if a != 0xffff || r != g || g != bl || r != 0 && r != 0xffff {
				return fmt.Errorf("-exact: pixel (%d,%d) is not pure black or white", x-b.Min.X, y-b.Min.Y)
			}
		}
	}
	return nil
}

// exactOptions prepares a checked -exact image: no dither, and Snap gives
// each pure black or white pixel its ink. The size already fits.
func exactOptions(rotate int, ideal bool) opendisplay.PrepareOptions {
	o := opendisplay.PrepareOptions{Rotate: rotate, Dither: dither.DefaultOptions(), Ideal: ideal}
	o.Dither.Mode = dither.None
	return o
}

// loadState reads the state file of -state. A missing file is no state. A
// damaged file is no state too, with a warning: the next upload then sends a
// full frame, and the file is good again after it.
func loadState(file string) (imaging.PartialState, error) {
	var s imaging.PartialState
	b, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := s.UnmarshalBinary(b); err != nil {
		fmt.Fprintf(stderr, "State file %s is damaged (%v); this upload sends a full frame.\n", file, err)
		return imaging.PartialState{}, nil
	}
	return s, nil
}

// saveState writes the state file in one step: a temp file, then a rename, so
// a stop in the middle never leaves a file cut short.
func saveState(file string, s imaging.PartialState) error {
	b, err := s.MarshalBinary()
	if err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}
