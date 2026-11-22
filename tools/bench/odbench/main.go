// Command odbench is the Go side of the Go vs Python benchmark. Each
// subcommand prints one JSON object per line on stdout.
//
//	odbench prepare [-case NAME|all] [-n 15] [-warmup 2] [-image PATH]
//	odbench device  [-image PATH] [-run N]
//
// device takes the display from $OPENDISPLAY_DEVICE and the key from
// $OPENDISPLAY_KEY_FILE or the default key path. It draws on the panel.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/benchcase"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: odbench prepare|device [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "prepare":
		err = runPrepare(os.Args[2:])
	case "device":
		err = runDevice(os.Args[2:])
	default:
		err = fmt.Errorf("unknown subcommand %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "odbench:", err)
		os.Exit(1)
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func sha(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

type prepareResult struct {
	Impl       string    `json:"impl"`
	Kind       string    `json:"kind"`
	Case       string    `json:"case"`
	N          int       `json:"n"`
	Warmup     int       `json:"warmup"`
	MS         []float64 `json:"ms"`
	DataBytes  int       `json:"data_bytes"`
	DataSHA256 string    `json:"data_sha256"`
}

func runPrepare(args []string) error {
	fs := flag.NewFlagSet("prepare", flag.ExitOnError)
	name := fs.String("case", "all", "case name, or all")
	n := fs.Int("n", 15, "timed runs per case (DBS cases: 3)")
	warmup := fs.Int("warmup", 2, "untimed runs per case (DBS cases: 1)")
	path := fs.String("image", benchcase.Photo, "source image")
	_ = fs.Parse(args)
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if *n < 1 || *warmup < 0 {
		return errors.New("-n must be >= 1 and -warmup >= 0")
	}
	src, err := benchcase.Load(*path)
	if err != nil {
		return err
	}
	enc, matched := json.NewEncoder(os.Stdout), false
	for _, c := range benchcase.Cases {
		if *name != "all" && c.Name != *name {
			continue
		}
		matched = true
		cn, cw := *n, *warmup
		if c.DBS && !set["n"] {
			cn = 3
		}
		if c.DBS && !set["warmup"] {
			cw = 1
		}
		t, o := c.Target(), c.Options()
		r := prepareResult{Impl: "go", Kind: "prepare", Case: c.Name, N: cn, Warmup: cw}
		var data []byte
		for i := range cw + cn {
			start := time.Now()
			data, _, err = opendisplay.Prepare(src, t, o)
			el := time.Since(start)
			if err != nil {
				return fmt.Errorf("%s: %w", c.Name, err)
			}
			if i >= cw {
				r.MS = append(r.MS, ms(el))
			}
		}
		r.DataBytes, r.DataSHA256 = len(data), sha(data)
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	if !matched {
		return fmt.Errorf("unknown case %q", *name)
	}
	return nil
}

// event is one timestamped frame on the link.
type event struct {
	start, end time.Time // a notification has start == end (arrival)
	op         uint16    // first two bytes; sealed frames keep the opcode in clear
	n          int
}

// counter wraps a ble.Conn and timestamps every write and notification.
type counter struct {
	*ble.Conn
	out    chan []byte
	mu     sync.Mutex
	writes []event
	notes  []event
}

func newCounter(c *ble.Conn) *counter {
	ct := &counter{Conn: c, out: make(chan []byte, 1024)}
	go func() {
		for b := range c.Notifications() {
			now := time.Now()
			ct.mu.Lock()
			ct.notes = append(ct.notes, event{now, now, protocol.Code(b), len(b)})
			ct.mu.Unlock()
			ct.out <- b
		}
		close(ct.out)
	}()
	return ct
}

func (c *counter) Write(frame []byte, withResponse bool) error {
	start := time.Now()
	err := c.Conn.Write(frame, withResponse)
	end := time.Now()
	c.mu.Lock()
	c.writes = append(c.writes, event{start, end, protocol.Code(frame), len(frame)})
	c.mu.Unlock()
	return err
}

func (c *counter) Notifications() <-chan []byte { return c.out }

type deviceResult struct {
	Impl            string  `json:"impl"`
	Kind            string  `json:"kind"`
	Run             int     `json:"run"`
	Path            string  `json:"path"`
	Scan            float64 `json:"scan"`
	Connect         float64 `json:"connect"`
	Auth            float64 `json:"auth"`
	FWVersion       float64 `json:"fw_version"`
	ConfigRead      float64 `json:"config_read"`
	Prepare         float64 `json:"prepare"`
	Compress        float64 `json:"compress"`
	Transfer        float64 `json:"transfer"`
	RefreshWait     float64 `json:"refresh_wait"`
	Disconnect      float64 `json:"disconnect"`
	Total           float64 `json:"total"`
	LinkOn          float64 `json:"link_on"`
	Writes          int     `json:"writes"`
	WriteBytes      int     `json:"write_bytes"`
	Notifies        int     `json:"notifies"`
	NotifyBytes     int     `json:"notify_bytes"`
	DataBytes       int     `json:"data_bytes"`
	CompressedBytes int     `json:"compressed_bytes"`
	DataSHA256      string  `json:"data_sha256"`
}

func runDevice(args []string) error {
	fs := flag.NewFlagSet("device", flag.ExitOnError)
	path := fs.String("image", benchcase.Photo, "source image")
	run := fs.Int("run", 1, "run number for the output")
	_ = fs.Parse(args)
	target := os.Getenv("OPENDISPLAY_DEVICE")
	if target == "" {
		return errors.New("set OPENDISPLAY_DEVICE")
	}
	src, err := benchcase.Load(*path)
	if err != nil {
		return err
	}
	r := deviceResult{Impl: "go", Kind: "device", Run: *run}

	tScan := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	found, err := ble.Find(ctx, target)
	if err != nil {
		return err
	}
	tFound := time.Now()
	key, err := loadKey(found.Address)
	if err != nil {
		return err
	}
	tConn := time.Now()
	conn, err := ble.Connect(found)
	if err != nil {
		return err
	}
	defer conn.Close() // error paths only; a second Close is a no-op
	tAuth := time.Now()
	ct := newCounter(conn)
	dev, err := opendisplay.Open(ct, key)
	if err != nil {
		return err
	}
	tFW := time.Now()
	if _, err := dev.FirmwareVersion(); err != nil {
		return err
	}
	tCfg := time.Now()
	raw, err := dev.ReadConfig()
	if err != nil {
		return err
	}
	cfg, err := config.Parse(raw, true)
	if err != nil {
		return err
	}
	tCfgEnd := time.Now()
	caps, err := cfg.Capabilities()
	if err != nil {
		return err
	}
	t := opendisplay.Target{Width: int(caps.Width), Height: int(caps.Height), ColorScheme: int(caps.ColorScheme),
		Rotation: caps.Rotation, PanelIC: int(caps.PanelICType)}
	if c := caps.BWRYCodes; c != nil {
		t.BWRYCodes = &[4]int{int(c[0]), int(c[1]), int(c[2]), int(c[3])}
	}
	opts := opendisplay.PrepareOptions{Fit: imaging.FitCover, Dither: dither.DefaultOptions()} // Burkes

	tPrep := time.Now()
	data, _, err := opendisplay.Prepare(src, t, opts)
	if err != nil {
		return err
	}
	tComp := time.Now()
	disp := cfg.Displays[0]
	f := opendisplay.Frame{Data: data, Refresh: protocol.RefreshFull}
	if disp.SupportsZip() || disp.SupportsStreamingDecompression() { // same rule as the CLI
		f.Compressed = imaging.Compress(data)
	}
	tUp := time.Now()
	ct.mu.Lock()
	mark := len(ct.writes)
	ct.mu.Unlock()
	err = dev.Send(f, opendisplay.UploadOptions{Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression()})
	tSent := time.Now()
	if err != nil {
		return err
	}
	tDisc := time.Now()
	if err := dev.Close(); err != nil {
		return err
	}
	tEnd := time.Now()

	ct.mu.Lock()
	defer ct.mu.Unlock()
	ws := ct.writes[mark:]
	if len(ws) == 0 {
		return errors.New("upload made no writes")
	}
	for _, w := range ws {
		r.Writes, r.WriteBytes = r.Writes+1, r.WriteBytes+w.n
		switch w.op { // the last START wins, so a pipe-to-direct fallback reports direct
		case protocol.CmdPipeWriteStart:
			r.Path = "pipe"
		case protocol.CmdDirectWriteStart:
			r.Path = "direct"
		}
	}
	first, last := ws[0].start, ws[len(ws)-1].end
	var refreshed time.Time
	for _, nt := range ct.notes {
		if nt.start.Before(tUp) || nt.start.After(tSent) {
			continue
		}
		r.Notifies, r.NotifyBytes = r.Notifies+1, r.NotifyBytes+nt.n
		if refreshed.IsZero() && nt.op == protocol.RespRefreshSuccess && !nt.start.Before(first) {
			refreshed = nt.start
		}
	}
	if refreshed.IsZero() {
		return errors.New("no refresh notification (00 73) seen")
	}
	r.Scan, r.Connect, r.Auth = ms(tFound.Sub(tScan)), ms(tAuth.Sub(tConn)), ms(tFW.Sub(tAuth))
	r.FWVersion, r.ConfigRead = ms(tCfg.Sub(tFW)), ms(tCfgEnd.Sub(tCfg))
	r.Prepare, r.Compress = ms(tComp.Sub(tPrep)), ms(tUp.Sub(tComp))
	r.Transfer, r.RefreshWait = ms(last.Sub(first)), ms(refreshed.Sub(last))
	r.Disconnect, r.Total, r.LinkOn = ms(tEnd.Sub(tDisc)), ms(tEnd.Sub(tScan)), ms(tEnd.Sub(tConn))
	r.DataBytes, r.CompressedBytes, r.DataSHA256 = len(data), len(f.Compressed), sha(data)
	return json.NewEncoder(os.Stdout).Encode(r)
}

// loadKey reads the key from $OPENDISPLAY_KEY_FILE or the default path. A
// missing default file means an open device. Errors never name the file.
func loadKey(mac string) ([]byte, error) {
	path := os.Getenv("OPENDISPLAY_KEY_FILE")
	explicit := path != ""
	if !explicit {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(home, ".config", "go-opendisplay", "keys", strings.ToUpper(strings.ReplaceAll(mac, ":", ""))+".key")
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("cannot read the key file")
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 16 {
		return nil, errors.New("the key file must hold 32 hex characters")
	}
	return key, nil
}
