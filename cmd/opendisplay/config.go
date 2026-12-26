package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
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

var backupCmd = &command{
	name: "backup-config", args: "[flags] FILE.json", nargs: 1,
	summary: "Save the device config to a new file, never over an old one.",
	details: "As export-config, but it refuses a FILE that exists. The file holds the encryption key: keep it private.\nwrite-config writes it back.",
	examples: []string{
		"opendisplay backup-config before-update.json",
		"opendisplay backup-config -d AA:BB:CC:DD:EE:FF before-update.json",
	},
	link:  true,
	flags: backupFlags,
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

// exportFlags gives the body of export-config: it saves the config as JSON.
func exportFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	return func(ctx context.Context, args []string, open opener) error {
		return saveConfig(ctx, args[0], open, writePrivate)
	}
}

// backupFlags gives the body of backup-config: it saves the config to a new file.
func backupFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	return func(ctx context.Context, args []string, open opener) error {
		if _, err := os.Lstat(args[0]); err == nil {
			return usagef("%s exists and a backup never replaces a file; choose another name", args[0])
		}
		return saveConfig(ctx, args[0], open, writeNew)
	}
}

// saveConfig reads the config of the display and gives its JSON to write.
func saveConfig(ctx context.Context, file string, open opener, write func(string, []byte) error) error {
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
	if err := write(file, js); err != nil {
		return err
	}
	st.stage("")
	fmt.Fprintf(stdout, "Saved the config to %s (mode 0600, it holds the key).\n", file)
	return nil
}

// writeFlags adds -y to fs and gives the body of write-config.
func writeFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	yes := fs.Bool("y", false, "write without a question")
	return func(ctx context.Context, args []string, _ opener) error {
		// Step 1: check the input before any link
		if !*yes && !isTerminal(os.Stdin) {
			return usagef("stdin is not a terminal, so write-config cannot ask; pass -y")
		}
		cfg, err := readConfigFile(args[0])
		if err != nil {
			return err
		}
		if serving() {
			return usagef("serve runs: stop it before write-config")
		}
		// Step 2: find the display and ask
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
		// Step 3: write the config
		l, err := d.open(ctx, ctx, f)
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

// confirm asks q on the terminal. Only "y" or "yes" is true.
func confirm(ctx context.Context, q string) (bool, error) {
	s, err := ask(ctx, q+" [y/N]")
	s = strings.ToLower(s)
	return s == "y" || s == "yes", err
}

// ask prints q, when it is set, and gives one line of stdin. The end of ctx stops it.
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

// readConfigFile gives the raw config of a JSON file. It refuses a config that
// is not valid, or that turns encryption on with an all-zero key.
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
	s := c.Security
	zeroKey := s != nil && s.EncryptionEnabled != 0 && s.EncryptionKey == (config.EncryptionKey{})
	if zeroKey {
		return nil, errors.New("config enables encryption with an all-zero key; check encryption_key")
	}
	return config.Serialize(c)
}

// writeNew writes b to a new file with mode 0600. It fails when file exists.
func writeNew(file string, b []byte) error {
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(file)
	}
	return err
}

// writePrivate writes b to file with mode 0600. It writes a temporary file
// and renames it, so a failed write keeps the old file.
func writePrivate(file string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(file), ".export-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), file)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}
