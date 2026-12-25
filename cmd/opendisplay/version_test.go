package main

import (
	"runtime"
	"strings"
	"testing"
)

func TestVersionFromLdflags(t *testing.T) {
	old := version
	version = "v0.0.9"
	t.Cleanup(func() { version = old })
	code, out, _ := runCLI(t, "version")
	if code != 0 || out != "opendisplay v0.0.9 "+runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH+"\n" {
		t.Fatalf("exit %d, output %q", code, out)
	}
}

func TestVersionFromBuildInfo(t *testing.T) {
	code, out, _ := runCLI(t, "version")
	noVersion := code != 0 || !strings.HasPrefix(out, "opendisplay ") || strings.Fields(out)[1] == ""
	if noVersion {
		t.Fatalf("exit %d, output %q", code, out)
	}
}

func TestVersionShort(t *testing.T) {
	old := version
	version = "v0.0.9"
	t.Cleanup(func() { version = old })
	if code, out, _ := runCLI(t, "version", "-short"); code != 0 || out != "v0.0.9\n" {
		t.Fatalf("exit %d, output %q", code, out)
	}
}
