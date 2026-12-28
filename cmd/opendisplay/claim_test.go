package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
)

func TestClaimNeedsTerminal(t *testing.T) {
	code, _, errOut := runCLI(t, "claim")
	if code != 2 || !strings.Contains(errOut, "-code") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
}

func TestRotateStageAndPromote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	oldKey, newKey := bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{2}, 16)
	if err := opendisplay.SaveKey(path, oldKey); err != nil {
		t.Fatal(err)
	}
	if err := stageKey(path)(newKey); err != nil {
		t.Fatal(err)
	}
	if got, _ := opendisplay.LoadKey(path, ""); !bytes.Equal(got, oldKey) {
		t.Fatal("staging changed the key file")
	}
	if err := opendisplay.PromoteKey(path); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string][]byte{path: newKey, path + ".old": oldKey} {
		if got, err := opendisplay.LoadKey(p, ""); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: %x, %v", filepath.Base(p), got, err)
		}
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Fatalf("the .new file is still there: %v", err)
	}
}

func TestPromoteFailKeepsKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	key := bytes.Repeat([]byte{1}, 16)
	if err := opendisplay.SaveKey(path, key); err != nil {
		t.Fatal(err)
	}
	if err := opendisplay.PromoteKey(path); err == nil {
		t.Fatal("promote with no staged key: no error")
	}
	if got, err := opendisplay.LoadKey(path, ""); err != nil || !bytes.Equal(got, key) {
		t.Fatalf("key file after a failed promote: %x, %v", got, err)
	}
}

func TestOpenKeyedFailsWhileServeRuns(t *testing.T) {
	fakeServe(t)
	var ue *usageError
	if _, _, err := (&devFlags{}).openKeyed(t.Context(), t.Context()); !errors.As(err, &ue) || !strings.Contains(err.Error(), "serve runs") {
		t.Fatalf("got %v, want the usage error \"serve runs\"", err)
	}
}

func TestClaimLostConfirmNamesTheKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AABBCCDDEEFF.key")
	var e bytes.Buffer
	stderr = &e
	t.Cleanup(func() { stderr = os.Stderr })
	code := report((&devFlags{}).claimError(fmt.Errorf("%w: %w", opendisplay.ErrClaimUnknown, opendisplay.ErrTimeout), path))
	out := e.String()
	noNextStep := code != 1 || !strings.Contains(out, "not known") || !strings.Contains(out, path) || !strings.Contains(out, "opendisplay info") || strings.Contains(out, "move closer")
	if noNextStep {
		t.Fatalf("exit %d, stderr %q; want 1, an unknown result, the key file and opendisplay info", code, out)
	}
}
