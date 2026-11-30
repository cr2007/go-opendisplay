package main

import (
	"runtime"
	"strings"
	"testing"
)

// A release build sets version with -ldflags "-X main.version=vX.Y.Z".
func TestVersionFromLdflags(t *testing.T) {
	old := version
	version = "v0.0.9"
	t.Cleanup(func() { version = old })
	code, out, _ := runCLI(t, "version")
	if code != 0 || out != "opendisplay v0.0.9 "+runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH+"\n" {
		t.Fatalf("exit %d, output %q", code, out)
	}
}

// Without -ldflags, the version comes from the build info: the module
// version after "go install ...@vX.Y.Z", or (devel) in a test binary.
func TestVersionFromBuildInfo(t *testing.T) {
	code, out, _ := runCLI(t, "version")
	if code != 0 || !strings.HasPrefix(out, "opendisplay ") || strings.Fields(out)[1] == "" {
		t.Fatalf("exit %d, output %q", code, out)
	}
}

// -short prints the version alone, for scripts.
func TestVersionShort(t *testing.T) {
	old := version
	version = "v0.0.9"
	t.Cleanup(func() { version = old })
	if code, out, _ := runCLI(t, "version", "-short"); code != 0 || out != "v0.0.9\n" {
		t.Fatalf("exit %d, output %q", code, out)
	}
}
