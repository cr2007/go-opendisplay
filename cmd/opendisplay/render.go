package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
)

//go:embed demo/light.png
var demoLight []byte

//go:embed demo/dark.png
var demoDark []byte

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
			board := demoLight
			if *dark {
				board = demoDark
			}
			if err := writeOutput(args[0], board); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Wrote %s.\n", args[0])
			return nil
		}
	},
}

func init() { commands = append(commands, renderDemoCmd) }
