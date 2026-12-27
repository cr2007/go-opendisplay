package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/icc"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/safefile"
	"github.com/cr2007/go-opendisplay/protocol"
)

var uploadCmd = &command{
	name: "upload", args: "[flags] IMAGE", nargs: 1,
	summary: "Send an image to the display.",
	details: "IMAGE is a PNG, JPEG or GIF file, or - for stdin (not in the shell).\nThe command converts an embedded ICC profile to sRGB when it can.\nCtrl-C closes the link and stops the upload.",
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
	fullAfterSet, verify                             bool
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
	fs.IntVar(&a.fullAfter, "full-after", defaultFullAfter, "with -state, send a full frame after `N` partial refreshes in a row; 0 never does.\nPartial refreshes fade the black and leave a ghost")
	fs.BoolVar(&a.exif, "exif", false, "turn a JPEG upright as its EXIF orientation tag says (py-opendisplay does not)")
	fs.StringVar(&a.stateFile, "state", "", "keep the shown frame in `FILE`; then the next upload sends only the change\n(partial refresh, no flash) when the display allows it. Delete FILE after an\nupload without it")
	fs.BoolVar(&a.verify, "verify", false, "with -state, check on the display that an unchanged image still shows, and send\nit again if not. The check is a partial refresh, so it takes some seconds more")
	return func(ctx context.Context, args []string, open opener) error {
		fs.Visit(func(f *flag.Flag) { a.fullAfterSet = a.fullAfterSet || f.Name == "full-after" })
		return a.run(ctx, args, open)
	}
}

// run prepares the image args[0] for the display and sends it, or only
// prepares it for -dry-run. It prints the times on stderr.
func (a *uploadArgs) run(ctx context.Context, args []string, open opener) error {
	start := time.Now()
	o, mirrored, err := a.options(args[0])
	if err != nil {
		return err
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
	var state imaging.PartialState
	if a.stateFile != "" {
		if state, err = loadState(a.stateFile); err != nil {
			return err
		}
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
	uo := opendisplay.UploadOptionsFor(disp)
	uo.FullAfter, uo.Verify = a.fullAfter, a.verify
	uo.Rebooted = l.rebooted
	uo.Progress = func(n, total int) {
		st.stage(sendingText(n, total))
		if n >= total && sent.IsZero() {
			sent = time.Now()
			st.stage("Refreshing panel")
		}
	}
	st.stage("Sending")
	res, err := a.send(l, f, idx, &state, uo)
	if err != nil {
		return err
	}
	end := time.Now()
	st.stage("")
	switch res {
	case opendisplay.Unchanged:
		fmt.Fprintln(stderr, "No pixel changed since the last upload. Nothing sent.")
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

// options gives the prepare options of the flags, with the EXIF turn of file
// for -exif. It fails with a usage error for a wrong flag.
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
	case a.verify && a.stateFile == "":
		err = usagef("-verify works only with -state")
	case a.exif && file == "-":
		err = usagef("-exif cannot read the orientation from stdin; pass a file")
	case a.stateFile != "" && ownPath(a.stateFile):
		err = usagef("-state needs a normal file, not a pipe or a device")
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

// frame prepares src for target and gives the frame to send and its index
// image. It writes the -preview file. It fails for -exact on a wrong image.
func (a *uploadArgs) frame(src image.Image, target opendisplay.Target, o opendisplay.PrepareOptions, disp config.DisplayConfig) (opendisplay.Frame, *image.Paletted, error) {
	var data []byte
	var idx *image.Paletted
	var err error
	if a.exact {
		if data, idx, err = opendisplay.PrepareExact(src, target, o.Rotate); err != nil {
			err = fmt.Errorf("-exact: %w", err)
		}
	} else {
		data, idx, err = opendisplay.Prepare(src, target, o)
	}
	if err != nil {
		return opendisplay.Frame{}, nil, err
	}
	f := opendisplay.Frame{Data: data}
	if a.refresh == "fast" {
		f.Refresh = protocol.RefreshFast
	}
	if !a.noCompress && disp.SupportsZlib() {
		f.Compressed = imaging.Compress(data)
	}
	if a.preview != "" {
		if err := writePreview(a.preview, idx, target, a.rotate); err != nil {
			return opendisplay.Frame{}, nil, err
		}
	}
	return f, idx, nil
}

// send sends f on l. With -state it sends only the change when it can, and
// clears the state file before the send and writes it after.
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
	if werr := saveState(a.stateFile, *state); err == nil && werr != nil {
		err = fmt.Errorf("the display shows the image, but the state file is not saved, so the next upload sends the whole image: %w", werr)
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

// decodeImage decodes the image file, or stdin for "-", in sRGB. It fails
// above maxImageBytes or maxImagePixels.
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

// readAndDecode reads all of in and decodes it. It fails when in holds more
// than maxImageBytes.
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

// decodeFrom decodes the image in r and converts it to sRGB with the ICC
// profile in head. It fails above maxImagePixels.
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
	if cfg.Width > imaging.MaxSide || cfg.Height > imaging.MaxSide {
		return nil, fmt.Errorf("image %s is %dx%d, a side above the %d px limit", name, cfg.Width, cfg.Height, imaging.MaxSide)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, format, err := image.Decode(bufio.NewReader(r))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	if format == "gif" {
		img = onScreen(img, cfg.Width, cfg.Height)
	}
	return applyProfile(img, head, name), nil
}

// onScreen gives the first frame of a GIF on a white image of its screen size, as Pillow keeps that
// size. A frame that fills the screen comes back as it is.
func onScreen(frame image.Image, w, h int) image.Image {
	screen := image.Rect(0, 0, w, h)
	if frame.Bounds() == screen {
		return frame
	}
	out := image.NewRGBA(screen)
	draw.Draw(out, screen, image.White, image.Point{}, draw.Src)
	draw.Draw(out, frame.Bounds(), frame, frame.Bounds().Min, draw.Over)
	return out
}

// applyProfile converts img to sRGB with the ICC profile in file. It gives img
// for a grey image, no profile or an sRGB one, and warns for a bad profile.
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

const defaultFullAfter = 5

const maxStateBytes = opendisplay.MaxPanelPixels + 1<<20

// loadState reads the state file. A missing or damaged file gives an empty
// state, which sends a full frame. It refuses a file that is no state file.
func loadState(file string) (imaging.PartialState, error) {
	var s imaging.PartialState
	other := usagef("-state: %s is not a state file, and upload would replace it; choose another name", file)
	if fi, err := os.Stat(file); err == nil && fi.Size() > maxStateBytes {
		return s, other
	}
	b, err := safefile.Read(file)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !strings.HasPrefix("PDST", string(b[:min(len(b), 4)])) {
		return s, other
	}
	if err := s.UnmarshalBinary(b); err != nil {
		fmt.Fprintf(stderr, "State file %s is damaged (%v); this upload sends a full frame.\n", file, err)
		return imaging.PartialState{}, nil
	}
	return s, nil
}

// saveState writes s to the state file with mode 0600.
func saveState(file string, s imaging.PartialState) error {
	b, err := s.MarshalBinary()
	if err != nil {
		return err
	}
	return safefile.Write(file, b)
}
