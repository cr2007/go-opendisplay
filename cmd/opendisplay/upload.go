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
	"github.com/cr2007/go-opendisplay/config"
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
	exts:  []string{"png", "jpg", "jpeg", "gif", "PNG", "JPG", "JPEG", "GIF"},
	flags: uploadFlags,
}

var (
	fitModes     = map[string]imaging.FitMode{"contain": imaging.FitContain, "cover": imaging.FitCover, "stretch": imaging.FitStretch, "crop": imaging.FitCrop}
	refreshModes = []string{"full", "fast"}
)

type uploadArgs struct {
	fitName, ditherName, refresh, preview, stateFile string
	rotate, fullAfter                                int
	tone, gamut                                      float64
	ideal, noCompress, dryRun, exact, exif           bool
	fullAfterSet                                     bool
}

func uploadFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	a := &uploadArgs{}
	fs.StringVar(&a.fitName, "fit", "contain", "fit `MODE`: contain, cover, stretch or crop")
	fs.IntVar(&a.rotate, "rotate", 0, "rotate the image clockwise by `DEGREES`: 0, 90, 180 or 270")
	fs.StringVar(&a.ditherName, "dither", "burkes", "dither `MODE`: burkes, floyd_steinberg, atkinson, stucki, sierra,\nsierra_lite, jarvis_judice_ninke, ordered, none or dizzy")
	fs.StringVar(&a.refresh, "refresh", "full", "refresh `MODE`: full or fast")
	fs.Float64Var(&a.tone, "tone", 0, "lift the black point by `AMOUNT`, 0 to 1")
	fs.Float64Var(&a.gamut, "gamut", 0, "compress the gamut by `AMOUNT`, 0 to 1")
	fs.BoolVar(&a.ideal, "ideal", false, "use the ideal palettes, not the measured ones")
	fs.BoolVar(&a.noCompress, "no-compress", false, "send raw panel bytes")
	fs.StringVar(&a.preview, "preview", "", "write the dithered image to `FILE.png`")
	fs.BoolVar(&a.dryRun, "dry-run", false, "connect, read the config and prepare, but send nothing")
	fs.BoolVar(&a.exact, "exact", false, "send the pixels as they are: the image must be pure black and white at the\npanel size; no fit, resize or dither")
	fs.IntVar(&a.fullAfter, "full-after", 5, "with -state, send a full frame after `N` partial refreshes in a row; 0 never does.\nPartial refreshes fade the black and leave a ghost")
	fs.BoolVar(&a.exif, "exif", false, "turn a JPEG upright as its EXIF orientation tag says (py-opendisplay does not)")
	fs.StringVar(&a.stateFile, "state", "", "keep the shown frame in `FILE`; then the next upload sends only the change\n(partial refresh, no flash) when the display allows it. Delete FILE after an\nupload without it")
	return func(ctx context.Context, args []string, open opener) error {
		fs.Visit(func(f *flag.Flag) { a.fullAfterSet = a.fullAfterSet || f.Name == "full-after" })
		return a.run(ctx, args, open)
	}
}

func (a *uploadArgs) run(ctx context.Context, args []string, open opener) error {
	start := time.Now()
	o, mirrored, err := a.options(args[0])
	if err != nil {
		return err
	}
	var state imaging.PartialState
	if a.stateFile != "" {
		if state, err = loadState(a.stateFile); err != nil {
			return err
		}
	}
	src, err := decodeImage(args[0])
	if err != nil {
		return err
	}
	if mirrored {
		src = mirror(src)
	}
	l, err := open(ctx)
	if err != nil {
		return err
	}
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
	disp := c.Displays[0]
	f, idx, err := a.frame(src, target, o, disp)
	if err != nil {
		return err
	}
	prepared := time.Now()
	if a.dryRun {
		st.stage("")
		size := kb(len(f.Data))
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
		FullAfter: a.fullAfter, Rebooted: l.rebooted,
		Progress: func(n, total int) {
			st.stage(sendingText(n, total))
			if n >= total && sent.IsZero() {
				sent = time.Now()
				st.stage("Refreshing panel")
			}
		},
	}
	res, err := a.send(l, f, idx, &state, uo)
	if err != nil {
		return err
	}
	end := time.Now()
	st.stage("")
	switch res {
	case opendisplay.Unchanged:
		fmt.Fprintln(stderr, "No pixel changed. Nothing sent.")
		return nil
	case opendisplay.UpdatedPartial:
		fmt.Fprintf(stderr, "Partial refresh in %s.\n", secs(time.Since(start)))
		return nil
	}
	if sent.IsZero() {
		sent = end
	}
	fmt.Fprintln(stderr, doneText(end.Sub(start), connected.Sub(start), prepared.Sub(connected), sent.Sub(prepared), end.Sub(sent)))
	return nil
}

func (a *uploadArgs) options(file string) (o opendisplay.PrepareOptions, mirrored bool, err error) {
	fit, ok := fitModes[a.fitName]
	mode, derr := dither.ParseMode(a.ditherName)
	switch {
	case !ok:
		err = usagef("unknown -fit mode %q", a.fitName)
	case a.rotate%90 != 0:
		err = usagef("-rotate must be a multiple of 90")
	case derr != nil:
		err = usagef("%v", derr)
	case !slices.Contains(refreshModes, a.refresh):
		err = usagef("-refresh must be full or fast")
	case a.fullAfter < 0:
		err = usagef("-full-after must be 0 or more")
	case a.fullAfterSet && a.stateFile == "":
		err = usagef("-full-after works only with -state")
	case a.exif && file == "-":
		err = usagef("-exif cannot read the orientation from stdin; pass a file")
	case a.stateFile != "" && a.noCompress:
		err = usagef("-state cannot go with -no-compress: a raw frame ends without its etag")
	}
	if err != nil {
		return o, false, err
	}
	r := a.rotate
	if a.exif {
		var er int
		er, mirrored = exifRotation(file)
		r += er
	}
	o = opendisplay.PrepareOptions{Fit: fit, Rotate: ((r % 360) + 360) % 360, Dither: dither.DefaultOptions(), Ideal: a.ideal}
	o.Dither.Mode, o.Dither.Tone, o.Dither.Gamut = mode, a.tone, a.gamut
	return o, mirrored, nil
}

func (a *uploadArgs) frame(src image.Image, target opendisplay.Target, o opendisplay.PrepareOptions, disp config.DisplayConfig) (opendisplay.Frame, *image.Paletted, error) {
	if a.exact {
		if err := checkExact(src, target, o.Rotate); err != nil {
			return opendisplay.Frame{}, nil, err
		}
		o = exactOptions(o.Rotate, o.Ideal)
	}
	data, idx, err := opendisplay.Prepare(src, target, o)
	if err != nil {
		return opendisplay.Frame{}, nil, err
	}
	f := opendisplay.Frame{Data: data}
	if a.refresh == "fast" {
		f.Refresh = protocol.RefreshFast
	}
	if !a.noCompress && (disp.SupportsZip() || disp.SupportsStreamingDecompression()) {
		f.Compressed = imaging.Compress(data)
	}
	if a.preview != "" {
		if err := writePreview(a.preview, idx, target, a.rotate); err != nil {
			return opendisplay.Frame{}, nil, err
		}
	}
	return f, idx, nil
}

func (a *uploadArgs) send(l *link, f opendisplay.Frame, idx *image.Paletted, state *imaging.PartialState, uo opendisplay.UploadOptions) (opendisplay.UpdateResult, error) {
	if a.stateFile == "" {
		return opendisplay.UpdatedFull, l.dev.Send(f, uo)
	}
	if err := saveState(a.stateFile, imaging.PartialState{}); err != nil {
		return 0, err
	}
	res, err := l.dev.Update(idx, f, state, uo)
	if err == nil {
		l.rebooted = false
	}
	if werr := saveState(a.stateFile, *state); err == nil {
		err = werr
	}
	return res, err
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

const (
	maxImagePixels = 64 << 20
	maxImageBytes  = 256 << 20
)

var profileHeadBytes = 32 << 20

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
		return readAndDecode(f, file)
	}
	return readAndDecode(os.Stdin, "stdin")
}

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

func decodeFrom(r io.ReadSeeker, head []byte, name string) (image.Image, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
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

func applyProfile(img image.Image, file []byte, name string) image.Image {
	switch img.(type) {
	case *image.Gray, *image.Gray16:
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
	rgba := imaging.Normalize(img)
	p.ToSRGB(rgba)
	return rgba
}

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

func exactOptions(rotate int, ideal bool) opendisplay.PrepareOptions {
	o := opendisplay.PrepareOptions{Rotate: rotate, Dither: dither.DefaultOptions(), Ideal: ideal}
	o.Dither.Mode = dither.None
	return o
}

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
