package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"os"
	"strings"
	"sync"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/benchcase"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

type e2eLine struct {
	Impl     string   `json:"impl"`
	Kind     string   `json:"kind"`
	Version  string   `json:"version,omitempty"`
	Run      int      `json:"run"`
	Start    string   `json:"start"`
	Find     *float64 `json:"find,omitempty"`
	Open     *float64 `json:"open,omitempty"`
	Prepare  *float64 `json:"prepare,omitempty"`
	Upload   *float64 `json:"upload,omitempty"`
	Refresh  *float64 `json:"refresh,omitempty"`
	Close    *float64 `json:"close,omitempty"`
	Total    float64  `json:"total"`
	FailedIn string   `json:"failed_in,omitempty"`
	Error    string   `json:"error,omitempty"`
}

type e2eRun struct {
	mu          sync.Mutex
	line        e2eLine
	begin, last time.Time
	phase       string
	found       ble.Found
}

// done ends the current phase at t, stores its time in *p and starts next.
func (r *e2eRun) done(p **float64, t time.Time, next string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := ms(t.Sub(r.last))
	*p, r.last, r.phase = &d, t, next
}

// mask gives the text of err with no address, name or home path.
func (r *e2eRun) mask(err error) string {
	s := ble.Redact(err, r.found).Error()
	if home, e := os.UserHomeDir(); e == nil && home != "" {
		s = strings.ReplaceAll(s, home, "~")
	}
	return s
}

// print writes the line of the run. It keeps mu, so only one line comes out.
func (r *e2eRun) print(err error) {
	r.mu.Lock()
	r.line.Total = ms(time.Since(r.begin))
	if err != nil {
		r.line.FailedIn, r.line.Error = r.phase, r.mask(err)
	}
	_ = json.NewEncoder(os.Stdout).Encode(r.line)
}

// runE2E times one upload and prints one JSON line, also when it fails or
// does not end in the time limit.
func runE2E(args []string) error {
	// Step 1: read the flags and the image.
	fs := flag.NewFlagSet("e2e", flag.ExitOnError)
	path := fs.String("image", benchcase.Photo, "source image")
	run := fs.Int("run", 1, "run number for the output")
	version := fs.String("version", "", "version label for the output")
	limit := fs.Duration("timeout", 3*time.Minute, "time limit of the run")
	_ = fs.Parse(args)
	target := os.Getenv("OPENDISPLAY_DEVICE")
	if target == "" {
		return errors.New("set OPENDISPLAY_DEVICE")
	}
	src, err := benchcase.Load(*path)
	if err != nil {
		return err
	}
	// Step 2: start the clock and the time limit.
	now := time.Now()
	r := &e2eRun{begin: now, last: now, phase: "find", found: ble.Found{Address: target, Name: target},
		line: e2eLine{Impl: "go", Kind: "e2e", Version: *version, Run: *run, Start: now.UTC().Format(time.RFC3339Nano)}}
	time.AfterFunc(*limit, func() {
		r.print(fmt.Errorf("timeout after %s", *limit))
		os.Exit(1)
	})
	// Step 3: run the upload and print the line.
	err = r.upload(target, src)
	r.print(err)
	if err != nil {
		return errors.New(r.mask(err))
	}
	return nil
}

// upload does the phases of one upload and records the time of each.
func (r *e2eRun) upload(target string, src image.Image) error {
	// Step 1: find the display.
	ctx := context.Background()
	found, err := ble.FindTarget(ctx, target)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.found = found
	r.mu.Unlock()
	r.done(&r.line.Find, time.Now(), "open")
	// Step 2: open it and read the config.
	o, err := ble.OpenWith(ctx, found, ble.OpenOptions{Target: target, KeyPath: os.Getenv("OPENDISPLAY_KEY_FILE")})
	if err != nil {
		return err
	}
	dev := o.Device
	defer func() { _ = dev.Close() }()
	cfg, err := dev.Config()
	if err != nil {
		return err
	}
	caps, err := cfg.Capabilities()
	if err != nil {
		return err
	}
	r.done(&r.line.Open, time.Now(), "prepare")
	// Step 3: prepare and compress the image.
	data, _, err := opendisplay.Prepare(src, opendisplay.TargetFor(caps), opendisplay.PrepareOptions{Fit: imaging.FitCover, Dither: dither.DefaultOptions()})
	if err != nil {
		return err
	}
	disp := cfg.Displays[0]
	f := opendisplay.Frame{Data: data, Refresh: protocol.RefreshFull}
	if disp.SupportsZip() || disp.SupportsStreamingDecompression() {
		f.Compressed = imaging.Compress(data)
	}
	r.done(&r.line.Prepare, time.Now(), "upload")
	// Step 4: send the frame. The data is out at the last progress call.
	var out time.Time
	err = dev.Send(f, opendisplay.UploadOptions{Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression(),
		Progress: func(int, int) { out = time.Now() }})
	if !out.IsZero() {
		r.done(&r.line.Upload, out, "refresh")
	}
	if err != nil {
		return err
	}
	r.done(&r.line.Refresh, time.Now(), "close")
	// Step 5: close.
	if err := dev.Close(); err != nil {
		return err
	}
	r.done(&r.line.Close, time.Now(), "")
	return nil
}
