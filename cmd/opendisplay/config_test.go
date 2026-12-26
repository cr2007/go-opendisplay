package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/cr2007/go-opendisplay/config"
)

var exportedAt = regexp.MustCompile(`"exported_at": "[^"]*"`)

func TestWriteNew(t *testing.T) {
	file := filepath.Join(t.TempDir(), "backup.json")
	if err := writeNew(file, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(file, []byte("two")); err == nil {
		t.Fatal("a second backup replaced the first one")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "one" {
		t.Fatalf("the file holds %q, %v; want the first backup", got, err)
	}
}

func TestShellBackupConfig(t *testing.T) {
	s, fd, opens, out, _ := fakeShell(t)
	file := filepath.Join(t.TempDir(), "backup.json")
	if _, err := s.exec("backup-config "+file, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "holds the key") {
		t.Errorf("the output does not say that the file holds the key: %s", out)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(fd.cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	want, err := config.ExportJSON(c)
	if err != nil {
		t.Fatal(err)
	}
	if got, w := exportedAt.ReplaceAll(raw, nil), exportedAt.ReplaceAll(want, nil); !bytes.Equal(got, w) {
		t.Fatalf("the backup holds\n%s\nwant the export of the config\n%s", got, w)
	}
	before := *opens
	if _, err := s.exec("backup-config "+file, nil); err == nil || !strings.Contains(err.Error(), "never replaces") {
		t.Fatalf("second backup to the same file: %v", err)
	}
	if *opens != before {
		t.Error("the second backup opened the link before it looked for the file")
	}
}
