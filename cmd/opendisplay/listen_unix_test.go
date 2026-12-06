//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOwnSocketRefusesOtherOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns the test file too")
	}
	mine := filepath.Join(t.TempDir(), "mine.sock")
	if err := os.WriteFile(mine, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !ownSocket(mine) {
		t.Error("own file refused")
	}
	if ownSocket("/") || ownSocket(filepath.Join(t.TempDir(), "none.sock")) {
		t.Error("a root-owned or missing path accepted")
	}
}
