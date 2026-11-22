// Command opendisplay is the CLI for OpenDisplay BLE e-paper displays.
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

const usage = `opendisplay: talk to OpenDisplay e-paper displays over BLE

Usage:
  opendisplay scan [-t 10s]
  opendisplay info    -d DEVICE
  opendisplay reboot  -d DEVICE
  opendisplay sleep   -d DEVICE [-s SECONDS]
  opendisplay raw     -d DEVICE -cmd HEX [-wait 5s]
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
	case "info", "reboot", "sleep", "raw", "export-config", "write-config":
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
	_ = fs.Parse(args)
	if *target == "" {
		return errors.New("-d DEVICE is required")
	}
	file := fs.Arg(0)
	if (cmd == "export-config" || cmd == "write-config") && file == "" {
		return fmt.Errorf("%s needs a FILE.json argument", cmd)
	}
	var newCfg []byte
	if cmd == "write-config" { // validate before connecting
		js, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		c, err := config.ImportJSON(js)
		if err != nil {
			return err
		}
		if err := c.Validate(); err != nil {
			return err
		}
		if newCfg, err = config.Serialize(c); err != nil {
			return err
		}
	}
	findCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	found, err := ble.Find(findCtx, *target)
	if err != nil {
		return err
	}
	key, err := loadKey(*keyFile, found.Address)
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
		// 0600: the file holds the encryption key.
		if err := os.WriteFile(file, js, 0o600); err != nil {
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

// loadKey reads the device key. A missing default file means no key.
func loadKey(path, mac string) ([]byte, error) {
	explicit := path != ""
	if !explicit {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, nil
		}
		path = filepath.Join(home, ".config", "go-opendisplay", "keys", strings.ToUpper(strings.ReplaceAll(mac, ":", ""))+".key")
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) && !explicit {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read key file: %w", err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(key) != 16 {
		return nil, fmt.Errorf("key file %s must hold 32 hex characters", path)
	}
	return key, nil
}
