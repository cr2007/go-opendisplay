package main

import (
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

func TestServeRefusesAnotherDisplayByName(t *testing.T) {
	if testing.Short() {
		t.Skip("scans for 5 s")
	}
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	cli := cliOn(t, s)
	serve, out := cli("serve", "-d", bluezsim.Address), &lockedBuffer{}
	serve.Stdout, serve.Stderr = out, out
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = serve.Process.Kill(); _ = serve.Wait() }()
	waitFor(t, out, "Serving")
	code, got := output(t, cli("buzz", "-d", "other"))
	want := "serve holds " + bluezsim.Name + "; stop it to reach another display"
	if code != 1 || !strings.Contains(got, want) {
		t.Fatalf("exit %d\n%s\nwant exit 1 and %q", code, got, want)
	}
}
