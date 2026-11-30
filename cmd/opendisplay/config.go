package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/cr2007/go-opendisplay/config"
)

var exportCmd = &command{
	name: "export-config", args: "[flags] FILE.json", nargs: 1,
	summary: "Save the device config to a JSON file.",
	details: "The file holds the encryption key, so it gets mode 0600.",
	examples: []string{
		"opendisplay export-config config.json",
		"opendisplay export-config -d AA:BB:CC:DD:EE:FF backup.json",
	},
	link:  true,
	flags: exportFlags,
}

var writeCmd = &command{
	name: "write-config", args: "[flags] FILE.json", nargs: 1,
	summary: "Write a JSON config file to the device.",
	details: "On a terminal it asks before it writes. Reboot the display to apply the config.",
	examples: []string{
		"opendisplay write-config config.json",
		"opendisplay write-config -y -d AA:BB:CC:DD:EE:FF config.json",
	},
	exts:  []string{"json"},
	flags: writeFlags,
}

func exportFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	return func(ctx context.Context, args []string, open opener) error {
		l, err := open(ctx)
		if err != nil {
			return err
		}
		c, err := l.config()
		if err != nil {
			return err
		}
		js, err := config.ExportJSON(c)
		if err != nil {
			return err
		}
		if err := writePrivate(args[0], js); err != nil {
			return err
		}
		st.stage("")
		fmt.Fprintf(stdout, "Saved the config to %s (mode 0600, it holds the key).\n", args[0])
		return nil
	}
}

func writeFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	yes := fs.Bool("y", false, "write without a question")
	return func(ctx context.Context, args []string, _ opener) error {
		if !*yes && !isTerminal(os.Stdin) {
			return usagef("stdin is not a terminal, so write-config cannot ask; pass -y")
		}
		cfg, err := readConfigFile(args[0]) // check the file before the scan
		if err != nil {
			return err
		}
		if serving() { // a second session on the link breaks the session of serve
			return usagef("serve runs: stop it before write-config")
		}
		f, err := d.find(ctx)
		if err != nil {
			return err
		}
		if !*yes {
			ok, err := confirm(ctx, fmt.Sprintf("Write config to %s (%s)?", f.Name, f.Address))
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("not confirmed, nothing written")
			}
		}
		l, err := d.open(ctx, f)
		if err != nil {
			return err
		}
		dev := l.dev
		defer dev.Close()
		st.stage("Writing config")
		if err := dev.WriteConfig(cfg); err != nil {
			return err
		}
		st.stage("")
		fmt.Fprintln(stdout, "Config written. Reboot the display to apply it.")
		return nil
	}
}

// confirm asks a yes or no question on stderr. Ctrl-C ends it.
func confirm(ctx context.Context, q string) (bool, error) {
	s, err := ask(ctx, q+" [y/N]")
	s = strings.ToLower(s)
	return s == "y" || s == "yes", err
}

// ask prints q on stderr, if not empty, and reads one line from stdin. Ctrl-C ends it.
func ask(ctx context.Context, q string) (string, error) {
	if q != "" {
		st.stage("")
		fmt.Fprintf(stderr, "%s ", q)
	}
	ans := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans <- s
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(stderr)
		return "", ctx.Err()
	case s := <-ans:
		return strings.TrimSpace(s), nil
	}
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
