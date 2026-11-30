package main

import (
	"cmp"
	"context"
	"flag"
	"fmt"
	"runtime"
	"runtime/debug"
)

// version is set by release builds: -ldflags "-X main.version=vX.Y.Z".
var version string

var versionCmd = &command{
	name: "version", args: "[flags]",
	summary:  "Print the version of this program.",
	examples: []string{"opendisplay version", "opendisplay version -short"},
	flags: func(fs *flag.FlagSet) func(context.Context, []string, opener) error {
		short := fs.Bool("short", false, "print only the version")
		return func(context.Context, []string, opener) error {
			if *short {
				_, err := fmt.Fprintln(stdout, clientVersion())
				return err
			}
			_, err := fmt.Fprintln(stdout, "opendisplay", clientVersion(), runtime.Version(), runtime.GOOS+"/"+runtime.GOARCH)
			return err
		}
	},
}

func init() { commands = append(commands, versionCmd) }

// clientVersion is the release version, else the module version from the
// build info ("go install ...@vX.Y.Z" sets it; a local build gives (devel)).
func clientVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		return cmp.Or(bi.Main.Version, "(devel)")
	}
	return "(devel)"
}
