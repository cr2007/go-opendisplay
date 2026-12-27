package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"strings"
	"time"
)

var rebootCmd = &command{
	name: "reboot", args: "[flags]",
	summary:  "Restart the device.",
	link:     true,
	examples: []string{"opendisplay reboot", "opendisplay reboot -d AA:BB:CC:DD:EE:FF"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		return func(ctx context.Context, _ []string, open opener) error {
			l, err := open(ctx)
			if err != nil {
				return err
			}
			dev := l.dev
			if err := dev.Reboot(); err != nil {
				return err
			}
			l.closing = true
			st.stage("")
			fmt.Fprintln(stdout, "Reboot sent.")
			return nil
		}
	},
}

var sleepCmd = &command{
	name: "sleep", args: "[flags]",
	summary:  "Put the device in deep sleep.",
	link:     true,
	details:  "A sleeping display does not answer. Press its button to wake it.",
	examples: []string{"opendisplay sleep", "opendisplay sleep -s 600", "opendisplay sleep -d OD123456 -s 3600"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		secs := fs.Int("s", 0, "wake after `SECONDS`, 0 to 65535 (0: use the timer in the config)")
		return func(ctx context.Context, _ []string, open opener) error {
			if *secs < 0 || *secs > 0xFFFF {
				return usagef("-s must be 0 to 65535, got %d", *secs)
			}
			if *secs > 0 && *secs < 60 {
				st.println("note: firmware 2.x raises a timer below 60 s to 60 s")
			}
			l, err := open(ctx)
			if err != nil {
				return err
			}
			dev := l.dev
			if err := dev.DeepSleep(*secs); err != nil {
				return err
			}
			l.closing = true
			st.stage("")
			fmt.Fprintln(stdout, "Deep sleep sent.")
			return nil
		}
	},
}

var rawCmd = &command{
	name: "raw", args: "[flags] -cmd HEX",
	summary: "Send one raw command frame and print the reply.",
	link:    true,
	details: "HEX is the frame, opcode first. A session seals the frame. The reply is hex on stdout.\n" +
		"With no reply or a lost link, the display may have run the frame. Check that before you send it again.",
	examples: []string{"opendisplay raw -cmd 0043", "opendisplay raw -d AA:BB:CC:DD:EE:FF -cmd 0044 -wait 2s"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		cmd := fs.String("cmd", "", "the frame as `HEX`, opcode first (required)")
		wait := fs.Duration("wait", 5*time.Second, "wait `DURATION` for the reply, 0 for no reply")
		return func(ctx context.Context, _ []string, open opener) error {
			frame, err := hex.DecodeString(strings.ReplaceAll(*cmd, " ", ""))
			if err != nil || len(frame) < 2 {
				return usagef("-cmd needs at least 2 bytes of hex, got %q", *cmd)
			}
			l, err := open(ctx)
			if err != nil {
				return err
			}
			dev := l.dev
			st.stage("Waiting for the reply")
			l.cfg = nil
			resp, err := dev.Raw(frame, *wait)
			if err != nil {
				return err
			}
			st.stage("")
			fmt.Fprintln(stdout, hex.EncodeToString(resp))
			return nil
		}
	},
}
