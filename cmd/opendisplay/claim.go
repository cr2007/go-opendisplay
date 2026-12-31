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

var claimCmd = &command{
	name: "claim", args: "[flags]",
	summary: "Claim a firmware 3.x display in claim mode and save its new key.",
	details: "The display shows a 6-digit code. Type it when claim asks. A code that differs aborts the claim.\n" +
		"The new key goes to the key file of the display. Never share it.\n" +
		"With -key-file, name a file that does not exist yet: use one key file for each display.",
	examples: []string{"opendisplay claim", "opendisplay claim -d AA:BB:CC:DD:EE:FF", "opendisplay claim -code -key-file display.key"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		d := strictFlags(fs)
		code := fs.Bool("code", false, "read the code from stdin without a question, also when stdin is not a terminal")
		return func(ctx context.Context, _ []string, _ opener) error {
			if !*code && !isTerminal(os.Stdin) {
				return usagef("stdin is not a terminal, so claim cannot ask for the code; pass -code")
			}
			if err := d.checkNewKeyFile(); err != nil {
				return err
			}
			// Step 1: open a link that the end of ctx closes, until Confirm
			life, closeLink := context.WithCancel(context.WithoutCancel(ctx))
			defer closeLink()
			keepLink := context.AfterFunc(ctx, closeLink)
			l, path, err := d.openKeyed(ctx, life)
			if err != nil {
				return err
			}
			defer l.dev.Close()
			// Step 2: begin the claim and read the code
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
			c.OnAcceptPending = func() { fmt.Fprintln(stdout, "Hold the button on the display for about 5 seconds.") }
			// Step 3: confirm; the link stays open so that a Ctrl-C can send ABORT
			keepLink()
			saved := false
			_, err = c.ConfirmContext(ctx, typed, func(key []byte) error {
				if err := d.checkNewKeyFile(); err != nil {
					return err
				}
				err := opendisplay.SaveClaimedKey(path, key)
				saved = err == nil
				return err
			})
			if saved && err != nil {
				return d.claimError(err, path)
			}
			if err != nil {
				return err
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
	details:  "The display makes the new key. It is kept as FILE.new until it opens a session; then it replaces FILE, and the old key stays as FILE.old.",
	examples: []string{"opendisplay rotate-key", "opendisplay rotate-key -d AA:BB:CC:DD:EE:FF"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		d := strictFlags(fs)
		return func(ctx context.Context, _ []string, _ opener) error {
			l, path, err := d.openKeyed(ctx, ctx)
			if err != nil {
				return err
			}
			defer l.dev.Close()
			st.stage("Rotating the key")
			if err := l.dev.RotateKey(stageKey(path)); err != nil {
				if _, serr := os.Stat(path + ".new"); serr == nil {
					return mustTell{fmt.Errorf("%w (the new key is kept as the key file with .new added; the next connect tries it)", err)}
				}
				return err
			}
			if err := opendisplay.PromoteKey(path); err != nil {
				return mustTell{fmt.Errorf("the display has the new key, kept as the key file with .new added: %w", err)}
			}
			st.stage("")
			fmt.Fprintln(stdout, "Key rotated. The new key is in the key file of the display.")
			return nil
		}
	},
}

var unclaimCmd = &command{
	name: "unclaim", args: "[flags]",
	summary:  "Remove the key of a claimed firmware 3.x display.",
	details:  "The display is then open to all, and its default key file is removed. A file that you named stays. On a terminal it asks first.",
	examples: []string{"opendisplay unclaim", "opendisplay unclaim -y -d AA:BB:CC:DD:EE:FF"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		d := strictFlags(fs)
		yes := fs.Bool("y", false, "unclaim without a question")
		return func(ctx context.Context, _ []string, _ opener) error {
			if !*yes && !isTerminal(os.Stdin) {
				return usagef("stdin is not a terminal, so unclaim cannot ask; pass -y")
			}
			l, path, err := d.openKeyed(ctx, ctx)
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
				return unclaimError(err, path)
			}
			note, err := d.forgetKey(path)
			if err != nil {
				return err
			}
			st.stage("")
			fmt.Fprintln(stdout, "Unclaimed. The display is open to all."+note)
			return nil
		}
	},
}

func init() { commands = append(commands, claimCmd, rotateCmd, unclaimCmd) }

// openKeyed finds and opens the display, also when it is not claimed, and
// gives its key file; the end of life closes the link. It fails while serve
// runs or when no key file is known.
func (d *devFlags) openKeyed(ctx, life context.Context) (*link, string, error) {
	if serving() {
		return nil, "", usagef("serve runs: stop it first")
	}
	f, err := d.find(ctx)
	if err != nil {
		return nil, "", err
	}
	path := cmp.Or(d.userKeyFile(), opendisplay.KeyPath(f.Address))
	if path == "" {
		return nil, "", errors.New("no key file: the home directory is unknown; pass -key-file")
	}
	d.claiming = true
	l, err := d.open(ctx, life, f)
	return l, path, err
}

// checkNewKeyFile refuses a key file of the user that exists: a claim writes a
// new key over it, and the file can hold the key of another display.
func (d *devFlags) checkNewKeyFile() error {
	path := d.userKeyFile()
	if path == "" {
		return nil
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return &usageError{"the key file " + path + " exists, and it can hold the key of another display",
		"pass -key-file with a new file name, or unset OPENDISPLAY_KEY_FILE to use the default file of this display"}
}

// forgetKey removes the key file path of an unclaimed display, with its .new and .old files. A
// file that the user named stays, because another display can use it; note then says so.
func (d *devFlags) forgetKey(path string) (note string, err error) {
	if d.userKeyFile() != "" {
		return " The key file stays: delete it when no other display uses it.", nil
	}
	return "", errors.Join(removeKeyFile(path+".new"), removeKeyFile(path+".old"), removeKeyFile(path))
}

// removeKeyFile deletes the key file of an unclaimed display. A missing file is no error.
func removeKeyFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return mustTell{fmt.Errorf("the display is unclaimed, but removing %s failed: %w", path, err)}
	}
	return nil
}

func stageKey(path string) func([]byte) error {
	return func(key []byte) error { return opendisplay.SaveKey(path+".new", key) }
}

// unclaimError gives the error of a failed Unclaim. For [opendisplay.ErrUnclaimed]
// it names the key file path, which stays. With no refusal the display can be unclaimed.
func unclaimError(err error, path string) error {
	if _, refused := errors.AsType[*opendisplay.Sec2Error](err); refused {
		return err
	}
	if !errors.Is(err, opendisplay.ErrUnclaimed) {
		return mustTell{fmt.Errorf("the display can be unclaimed now, and then it is open to all; run unclaim again to see: %w", err)}
	}
	return fmt.Errorf("the display already reports that it is unclaimed, so unclaim made no change. The key file %s stays, because a display that is not yours can also say this. Delete it to finish, but only when no display uses its key", path)
}

// claimError gives the error of a Confirm that failed after the save. It names the key file path,
// says that a new claim needs another file of the user, and after a clean stop that the key is not in use.
func (d *devFlags) claimError(err error, path string) error {
	again := ""
	if d.userKeyFile() != "" {
		again = ". To claim again, name a new key file"
	}
	if err == context.Canceled {
		again = cmp.Or(again, ". Run claim again to finish")
		return mustTell{fmt.Errorf("the claim stopped, and the display stays unclaimed. The key in %s is not in use%s", path, again)}
	}
	return mustTell{fmt.Errorf("%w. The key is saved in %s%s", err, path, again)}
}
