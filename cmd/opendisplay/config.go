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

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/termtext"
	"github.com/cr2007/go-opendisplay/transport/ble"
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
	details: "On a terminal it asks before it writes. Reboot the display to apply the config.\n" +
		"It refuses a FILE without packets that the display holds and that the CLI only copies, such as the drive data of the panel.",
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

// writeFlags adds the flags of write-config to fs and gives its body.
func writeFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	d := deviceFlags(fs)
	yes := fs.Bool("y", false, "write without a question")
	keep := fs.Bool("keep", false, "copy the drive data, Find My data and unknown data from the display when FILE has none")
	discard := fs.Bool("discard", false, "delete the drive data, Find My data and unknown data when FILE has none")
	return func(ctx context.Context, args []string, _ opener) error {
		// Step 1: check the input before any link
		if !*yes && !isTerminal(os.Stdin) {
			return usagef("stdin is not a terminal, so write-config cannot ask; pass -y")
		}
		if *keep && *discard {
			return usagef("use -keep or -discard, not both")
		}
		if serving() {
			return usagef("serve runs: stop it before write-config")
		}
		cfg, err := readConfigFile(args[0])
		if err != nil {
			return err
		}
		// Step 2: find the display and ask
		f, err := d.find(ctx)
		if err != nil {
			return err
		}
		if !*yes {
			if err := confirmWrite(ctx, f); err != nil {
				return err
			}
		}
		// Step 3: compare with the display and write the config
		l, err := d.open(ctx, ctx, f)
		if err != nil {
			return err
		}
		defer l.dev.Close()
		return writeConfig(l.dev, cfg, *keep, *discard)
	}
}

// confirmWrite asks before a config write to f. Any answer but yes is an error.
func confirmWrite(ctx context.Context, f ble.Found) error {
	ok, err := confirm(ctx, fmt.Sprintf("Write config to %s (%s)?", f.Name, f.Address))
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("not confirmed, nothing written")
	}
	return nil
}

// writeConfig writes c to the display after checkPackets, but not with discard, and
// warnKey. A config on the display that does not parse does not stop it. With discard,
// only [opendisplay.ErrAuthRequired] does: c can hold the key.
func writeConfig(dev *opendisplay.Device, c *config.Config, keep, discard bool) error {
	// Step 1: compare c with the config of the display, nil when it is not known
	st.stage("Reading config")
	on, err := dev.Config()
	canGoOn := discard || errors.Is(err, config.ErrParse)
	switch {
	case errors.Is(err, opendisplay.ErrAuthRequired):
		return err
	case errors.Is(err, opendisplay.ErrNoConfig):
		on = &config.Config{}
	case err != nil && canGoOn:
		on = nil
	case err != nil:
		return err
	}
	if on != nil && !discard {
		if err := checkPackets(on, c, keep); err != nil {
			return err
		}
	}
	warnKey(dev, on, c)
	// Step 2: write c
	raw, err := config.Serialize(c)
	if err != nil {
		return err
	}
	st.stage("Writing config")
	if err := dev.WriteConfig(raw); err != nil {
		return err
	}
	st.stage("")
	fmt.Fprintln(stdout, "Config written. Reboot the display to apply it.")
	return nil
}

// warnKey says before the write of c that a firmware 2.x display then needs another key, or
// none, also when its config or version is not known. Firmware 3.x takes no key from a config.
// An open session proves the version, a version reply does not.
func warnKey(dev *opendisplay.Device, on, c *config.Config) {
	next, changes := activeKey(c), "can change"
	if on != nil {
		if next == activeKey(on) {
			return
		}
		changes = "changes"
	}
	keepsKey := dev.SEC2()
	if !dev.Encrypted() {
		v, err := dev.FirmwareVersion()
		keepsKey = err == nil && v.Major >= 3
	}
	if keepsKey {
		return
	}
	step := "the key file must hold the encryption_key of the config file"
	if next == (config.EncryptionKey{}) {
		step = "delete the key file"
	}
	st.println("warning: this write " + changes + " the encryption of the display at once, also when the link drops before the reply. " +
		"After it, " + step + ", or no command opens the display")
}

// activeKey gives the key that c turns on, or the zero key without encryption.
func activeKey(c *config.Config) config.EncryptionKey {
	if c.Security == nil || c.Security.EncryptionEnabled == 0 {
		return config.EncryptionKey{}
	}
	return c.Security.EncryptionKey
}

// checkPackets refuses to write c when that deletes packets of on, the config of
// the display, that the CLI only copies. With keep it copies them into c.
func checkPackets(on, c *config.Config, keep bool) error {
	lost := keepPackets(on, c)
	if len(lost) == 0 || keep {
		return nil
	}
	return usagef("nothing written: the display holds packets that the file does not have (%s), and the write deletes them. "+
		"A panel can stay blank without its drive data. Pass -keep to copy them from the display, or -discard to delete them", strings.Join(lost, ", "))
}

// keepPackets copies the packets into c that on has, that c has none of, and
// that the CLI does not read. It gives their names.
func keepPackets(on, c *config.Config) (lost []string) {
	if len(c.LengthPrefixed) == 0 {
		for _, p := range on.LengthPrefixed {
			lost = append(lost, fmt.Sprintf("0x%02x", p.Type))
		}
		c.LengthPrefixed = on.LengthPrefixed
	}
	if len(c.FindMyRaw) == 0 && len(on.FindMyRaw) > 0 {
		lost, c.FindMyRaw = append(lost, "Find My"), on.FindMyRaw
	}
	if len(c.UnparsedTail) == 0 && len(on.UnparsedTail) > 0 {
		lost, c.UnparsedTail = append(lost, "unknown packets"), on.UnparsedTail
	}
	return lost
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

// readConfigFile gives the config of a JSON file, and warns about settings that
// the CLI does not know. It refuses a config that is not valid, or that turns
// encryption on with an all-zero key.
func readConfigFile(file string) (*config.Config, error) {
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
	if unknown := config.UnknownFields(js); len(unknown) > 0 {
		fmt.Fprintf(stderr, "warning: this version does not know these settings of %s and does not write them: %s\n", file, termtext.Clean(strings.Join(unknown, ", ")))
	}
	return c, nil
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
