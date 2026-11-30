package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	opendisplay "github.com/cr2007/go-opendisplay"
)

// The key commands of firmware 3.x displays. They change the key file, so
// they do not run through serve or the shell: each opens its own link.

var claimCmd = &command{
	name: "claim", args: "[flags]",
	summary: "Claim a firmware 3.x display in claim mode and save its new key.",
	details: "The display shows a 6-digit code. Type it when claim asks. A code that differs aborts the claim.\n" +
		"The new key goes to the key file of the display. Never share it.",
	examples: []string{"opendisplay claim", "opendisplay claim -d AA:BB:CC:DD:EE:FF", "opendisplay claim -code -key-file display.key"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		d := deviceFlags(fs)
		code := fs.Bool("code", false, "read the code from stdin without a question, also when stdin is not a terminal")
		return func(ctx context.Context, _ []string, _ opener) error {
			if !*code && !isTerminal(os.Stdin) {
				return usagef("stdin is not a terminal, so claim cannot ask for the code; pass -code")
			}
			l, path, err := d.openKeyed(ctx)
			if err != nil {
				return err
			}
			defer l.dev.Close()
			st.stage("Claiming")
			c, err := l.dev.BeginClaim()
			if err != nil {
				return err
			}
			q := "Type the 6-digit code that the display shows:"
			if *code {
				q = ""
			}
			typed, err := ask(ctx, q)
			if err != nil {
				return err
			}
			key, err := c.Confirm(typed)
			if err != nil {
				return err
			}
			if err := opendisplay.SaveKey(path, key); err != nil {
				return fmt.Errorf("the display is claimed, but its key was not saved (factory-reset it to claim it again): %w", err)
			}
			st.stage("")
			fmt.Fprintln(stdout, "Claimed. The new key is in the key file of the display.")
			return nil
		}
	},
}

var rotateCmd = &command{
	name: "rotate-key", args: "[flags]",
	summary:  "Replace the key of a claimed firmware 3.x display with a new one.",
	details:  "The display makes the new key. The old key file stays as FILE.old until the new key opens a session.",
	examples: []string{"opendisplay rotate-key", "opendisplay rotate-key -d AA:BB:CC:DD:EE:FF"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		d := deviceFlags(fs)
		return func(ctx context.Context, _ []string, _ opener) error {
			l, path, err := d.openKeyed(ctx)
			if err != nil {
				return err
			}
			defer l.dev.Close()
			st.stage("Rotating the key")
			if err := l.dev.RotateKey(rotateSave(path)); err != nil {
				return err
			}
			_ = os.Remove(path + ".old") // the new key works: the old one is of no use
			st.stage("")
			fmt.Fprintln(stdout, "Key rotated. The new key is in the key file of the display.")
			return nil
		}
	},
}

var unclaimCmd = &command{
	name: "unclaim", args: "[flags]",
	summary:  "Remove the key of a claimed firmware 3.x display.",
	details:  "The display is then open to all, and its key file is removed. On a terminal it asks first.",
	examples: []string{"opendisplay unclaim", "opendisplay unclaim -y -d AA:BB:CC:DD:EE:FF"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		d := deviceFlags(fs)
		yes := fs.Bool("y", false, "unclaim without a question")
		return func(ctx context.Context, _ []string, _ opener) error {
			if !*yes && !isTerminal(os.Stdin) {
				return usagef("stdin is not a terminal, so unclaim cannot ask; pass -y")
			}
			l, path, err := d.openKeyed(ctx)
			if err != nil {
				return err
			}
			defer l.dev.Close()
			if !*yes {
				ok, err := confirm(ctx, fmt.Sprintf("Unclaim %s? It is then open to all.", l.f.Name))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("not confirmed, the display keeps its key")
				}
			}
			st.stage("Unclaiming")
			if err := l.dev.Unclaim(); err != nil {
				return err
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return errors.New("the display is unclaimed, but its key file was not removed")
			}
			st.stage("")
			fmt.Fprintln(stdout, "Unclaimed. The display is open to all.")
			return nil
		}
	},
}

func init() { commands = append(commands, claimCmd, rotateCmd, unclaimCmd) }

// openKeyed opens the display on a link of its own and returns its key file.
func (d *devFlags) openKeyed(ctx context.Context) (*link, string, error) {
	if serving() { // a second session on the link breaks the session of serve
		return nil, "", usagef("serve runs: stop it first")
	}
	f, err := d.find(ctx)
	if err != nil {
		return nil, "", err
	}
	path := cmp.Or(d.keyFile, os.Getenv("OPENDISPLAY_KEY_FILE"), opendisplay.KeyPath(f.Address))
	if path == "" {
		return nil, "", errors.New("no key file: the home directory is unknown; pass -key-file")
	}
	l, err := d.open(ctx, f)
	return l, path, err
}

// rotateSave keeps the old key file as path.old, then writes the new key to path.
func rotateSave(path string) func([]byte) error {
	return func(key []byte) error {
		if err := os.Rename(path, path+".old"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot keep the old key file")
		}
		return opendisplay.SaveKey(path, key)
	}
}
