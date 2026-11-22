// Command opendisplay is the CLI for OpenDisplay BLE e-paper displays.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/signal"
	"sort"
	"strings"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/dither"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

const usage = `opendisplay: talk to OpenDisplay e-paper displays over BLE

Usage:
  opendisplay scan [-t 10s]
  opendisplay info    -d DEVICE
  opendisplay reboot  -d DEVICE
  opendisplay sleep   -d DEVICE [-s SECONDS]
  opendisplay raw     -d DEVICE -cmd HEX [-wait 5s]
  opendisplay upload  -d DEVICE [options] IMAGE (PNG, JPEG or GIF)
      -fit contain|cover|stretch|crop  -rotate 0|90|180|270
      -dither burkes|floyd_steinberg|atkinson|stucki|sierra|sierra_lite|
              jarvis_judice_ninke|ordered|none|dizzy
      -refresh full|fast  -tone 0..1  -gamut 0..1  -ideal  -no-compress
  opendisplay export-config -d DEVICE FILE.json
  opendisplay write-config  -d DEVICE FILE.json

DEVICE is a MAC address (AA:BB:CC:DD:EE:FF) or an advertised name.
The encryption key is read from --key-file, $OPENDISPLAY_KEY_FILE, or
~/.config/go-opendisplay/keys/<MAC without colons>.key (32 hex characters).
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "scan":
		err = runScan(ctx, args)
	case "info", "reboot", "sleep", "raw", "export-config", "write-config", "upload":
		err = runDevice(ctx, cmd, args)
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		err = fmt.Errorf("unknown command %q", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runScan(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	dur := fs.Duration("t", 10*time.Second, "scan time")
	_ = fs.Parse(args)
	ctx, cancel := context.WithTimeout(ctx, *dur)
	defer cancel()
	seen := map[string]ble.Found{}
	err := ble.Scan(ctx, func(f ble.Found) {
		if _, ok := seen[f.Address]; !ok {
			fmt.Fprintf(os.Stderr, "found %s %s\n", f.Name, f.Address)
		}
		seen[f.Address] = f
	})
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Printf("%-10s %-17s %5s  %s\n", "NAME", "ADDRESS", "RSSI", "STATUS")
	for _, k := range keys {
		f := seen[k]
		status := "-"
		if a, err := advert.Parse(f.MSD); err == nil {
			status = summarize(a)
		}
		fmt.Printf("%-10s %-17s %5d  %s\n", f.Name, f.Address, f.RSSI, status)
	}
	return nil
}

func summarize(a advert.Advertisement) string {
	var parts []string
	if a.BatteryMV > 0 {
		parts = append(parts, fmt.Sprintf("%d mV", a.BatteryMV))
	}
	parts = append(parts, fmt.Sprintf("%.1f C", a.TemperatureC))
	return strings.Join(parts, ", ")
}

func runDevice(ctx context.Context, cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	target := fs.String("d", "", "device MAC or name")
	fs.StringVar(target, "device", "", "device MAC or name (same as -d)")
	keyFile := fs.String("key-file", os.Getenv("OPENDISPLAY_KEY_FILE"), "file with the 32-hex-char key")
	secs := fs.Int("s", 0, "sleep: one-shot wake timer in seconds")
	rawCmd := fs.String("cmd", "", "raw: frame as hex, opcode first")
	wait := fs.Duration("wait", 5*time.Second, "raw: reply timeout, 0 for none")
	fitName := fs.String("fit", "contain", "upload: fit mode")
	rotate := fs.Int("rotate", 0, "upload: clockwise source rotation")
	ditherName := fs.String("dither", "burkes", "upload: dither mode")
	refresh := fs.String("refresh", "full", "upload: full or fast")
	tone := fs.Float64("tone", 0, "upload: black point lift 0..1")
	gamut := fs.Float64("gamut", 0, "upload: gamut compression 0..1")
	ideal := fs.Bool("ideal", false, "upload: use idealised palettes")
	noCompress := fs.Bool("no-compress", false, "upload: send raw panel bytes")
	_ = fs.Parse(args)
	if *target == "" {
		return errors.New("-d DEVICE is required")
	}
	file := fs.Arg(0)
	if (cmd == "export-config" || cmd == "write-config" || cmd == "upload") && file == "" {
		return fmt.Errorf("%s needs a FILE.json argument", cmd)
	}
	var newCfg []byte
	var src image.Image
	var popts opendisplay.PrepareOptions
	if cmd == "upload" { // decode and check options before connecting
		var err error
		if src, err = decodeImage(file); err != nil {
			return err
		}
		fit, ok := map[string]imaging.FitMode{"contain": imaging.FitContain, "cover": imaging.FitCover, "stretch": imaging.FitStretch, "crop": imaging.FitCrop}[*fitName]
		if !ok {
			return fmt.Errorf("unknown fit mode %q", *fitName)
		}
		if *rotate%90 != 0 {
			return fmt.Errorf("rotate must be a multiple of 90")
		}
		popts = opendisplay.PrepareOptions{Fit: fit, Rotate: ((*rotate % 360) + 360) % 360, Dither: dither.DefaultOptions(), Ideal: *ideal}
		if popts.Dither.Mode, err = dither.ParseMode(*ditherName); err != nil {
			return err
		}
		popts.Dither.Tone, popts.Dither.Gamut = *tone, *gamut
		if *refresh != "full" && *refresh != "fast" {
			return fmt.Errorf("refresh must be full or fast")
		}
	}
	if cmd == "write-config" { // validate before connecting
		var err error
		if newCfg, err = readConfigFile(file); err != nil {
			return err
		}
	}
	findCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	found, err := ble.Find(findCtx, *target)
	if err != nil {
		return err
	}
	key, err := opendisplay.LoadKey(*keyFile, found.Address)
	if err != nil {
		return err
	}
	conn, err := ble.Connect(found)
	if err != nil {
		return err
	}
	dev, err := opendisplay.Open(conn, key)
	if err != nil {
		conn.Close()
		return err
	}
	defer dev.Close()

	switch cmd {
	case "info":
		return info(dev, found)
	case "reboot":
		return dev.Reboot()
	case "sleep":
		return dev.DeepSleep(*secs)
	case "upload":
		return upload(dev, src, popts, *refresh == "fast", !*noCompress)
	case "export-config":
		raw, err := dev.ReadConfig()
		if err != nil {
			return err
		}
		c, err := config.Parse(raw, true)
		if err != nil {
			return err
		}
		js, err := config.ExportJSON(c)
		if err != nil {
			return err
		}
		if err := writePrivate(file, js); err != nil {
			return err
		}
		fmt.Printf("exported config to %s\n", file)
	case "write-config":
		if err := dev.WriteConfig(newCfg); err != nil {
			return err
		}
		fmt.Println("config written; reboot the device to apply it")
	case "raw":
		frame, err := hex.DecodeString(strings.ReplaceAll(*rawCmd, " ", ""))
		if err != nil || len(frame) < 2 {
			return fmt.Errorf("-cmd needs at least 2 hex bytes: %v", err)
		}
		resp, err := dev.Raw(frame, *wait)
		if err != nil {
			return err
		}
		fmt.Println(hex.EncodeToString(resp))
	}
	return nil
}

func info(dev *opendisplay.Device, f ble.Found) error {
	v, err := dev.FirmwareVersion()
	if err != nil {
		return err
	}
	cfg, err := dev.ReadConfig()
	if err != nil {
		return err
	}
	fmt.Printf("%s (%s)\n  firmware   %d.%d.%d (%s)\n  encrypted  %v\n  config     %d bytes\n",
		f.Name, f.Address, v.Major, v.Minor, v.Patch, v.SHA, dev.Encrypted(), len(cfg))
	return nil
}

// maxImagePixels caps the decoded image: a small file can declare a huge size.
const maxImagePixels = 64 << 20

func decodeImage(file string) (image.Image, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", file, err)
	}
	if cfg.Width*cfg.Height > maxImagePixels {
		return nil, fmt.Errorf("image %s is %dx%d, above the %d pixel limit", file, cfg.Width, cfg.Height, maxImagePixels)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", file, err)
	}
	return img, nil
}

// readConfigFile imports, checks and serializes a config JSON file.
func readConfigFile(file string) ([]byte, error) {
	js, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	c, err := config.ImportJSON(js)
	if err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	// ImportJSON turns a bad hex key into zeros, as Python does. Refuse that here.
	if s := c.Security; s != nil && s.EncryptionEnabled != 0 && s.EncryptionKey == (config.EncryptionKey{}) {
		return nil, errors.New("config enables encryption with an all-zero key; check encryption_key")
	}
	return config.Serialize(c)
}

// writePrivate writes a file that holds the encryption key with mode 0600.
// os.WriteFile keeps the mode of an existing file, so chmod it first.
func writePrivate(file string, b []byte) error {
	if fi, err := os.Stat(file); err == nil && fi.Mode().IsRegular() {
		if err := os.Chmod(file, 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(file, b, 0o600)
}

func upload(dev *opendisplay.Device, src image.Image, o opendisplay.PrepareOptions, fast, compress bool) error {
	raw, err := dev.ReadConfig()
	if err != nil {
		return err
	}
	c, err := config.Parse(raw, true)
	if err != nil {
		return err
	}
	caps, err := c.Capabilities()
	if err != nil {
		return err
	}
	if c.Security != nil {
		dev.SetSessionTimeout(time.Duration(c.Security.SessionTimeoutSeconds) * time.Second)
	}
	start := time.Now()
	data, _, err := opendisplay.Prepare(src, opendisplay.TargetFor(caps), o)
	if err != nil {
		return err
	}
	f := opendisplay.Frame{Data: data}
	if fast {
		f.Refresh = protocol.RefreshFast
	}
	disp := c.Displays[0]
	if compress && (disp.SupportsZip() || disp.SupportsStreamingDecompression()) {
		f.Compressed = imaging.Compress(data)
	}
	prepared := time.Since(start)
	err = dev.Send(f, opendisplay.UploadOptions{
		Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression(),
		Progress: func(sent, total int) { fmt.Fprintf(os.Stderr, "\rsending %3d%%", sent*100/max(total, 1)) },
	})
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return err
	}
	fmt.Printf("prepared in %s, sent and refreshed in %s (%d bytes, %d compressed)\n",
		prepared.Round(time.Millisecond), (time.Since(start) - prepared).Round(time.Millisecond), len(data), len(f.Compressed))
	return nil
}
