package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image/png"
	"os"

	"github.com/cr2007/go-opendisplay/screen"
)

var renderDemoCmd = &command{
	name: "render-demo", args: "[flags] FILE.png", nargs: 1,
	summary: "Write the demo status board as a 1-bit PNG.",
	details: `The board is 800x480, painted by the rules of the TRMNL framework 3.4.7
with no browser. Send it unchanged with "upload -exact".`,
	examples: []string{"opendisplay render-demo board.png", "opendisplay render-demo -dark board.png"},
	exts:     []string{"png"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		dark := fs.Bool("dark", false, "paint in dark mode (white on black)")
		return func(_ context.Context, args []string, _ opener) error {
			var b bytes.Buffer
			if err := png.Encode(&b, screen.Demo(*dark).Paletted); err != nil {
				return err
			}
			if err := os.WriteFile(args[0], b.Bytes(), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Wrote %s.\n", args[0])
			return nil
		}
	},
}

func init() { commands = append(commands, renderDemoCmd) }
