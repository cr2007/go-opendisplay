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
	noVersion := code != 0 || !strings.HasPrefix(out, "opendisplay ") || len(strings.Fields(out)) != 4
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

func TestVersionFlag(t *testing.T) {
	_, want, _ := runCLI(t, "version")
	for _, flag := range []string{"-version", "--version"} {
		code, out, errOut := runCLI(t, flag)
		sameAsVersion := code == 0 && out == want && errOut == ""
		if !sameAsVersion {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want the output of version", flag, code, out, errOut)
		}
	}
}
