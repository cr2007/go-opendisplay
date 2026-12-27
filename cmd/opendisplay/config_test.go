package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/protocol"
)

var exportedAt = regexp.MustCompile(`"exported_at": "[^"]*"`)

// TestLostLastReplySaysWhatCanBe drops the link at the last frame of each
// command that changes the display: the text says what can be true, and the hint
// says to run the command again.
func TestLostLastReplySaysWhatCanBe(t *testing.T) {
	const saved, shows = "it can hold the new config", "it can show the new image"
	p := panel{0, 400, 300}
	img := stripes(t, p, "a.png")
	for _, c := range []struct {
		name string
		drop uint16
		run  func(*shell, *fakeDisplay) error
		want string
	}{
		{"upload", protocol.CmdDirectWriteEnd, func(s *shell, _ *fakeDisplay) error { _, err := s.exec("upload "+img, nil); return err }, shows},
		{"volume -set", protocol.CmdConfigWrite, func(s *shell, _ *fakeDisplay) error { _, err := s.exec("volume -set 10", nil); return err }, saved},
		{"write-config", protocol.CmdConfigWrite, func(_ *shell, fd *fakeDisplay) error {
			dev, err := opendisplay.Open(fd, nil)
			if err != nil {
				return err
			}
			return writeConfig(dev, fakeConfig(), false, true)
		}, saved},
	} {
		s, fd, _ := uploadShell(t, p)
		cfg := p.config()
		cfg.Buzzers = fakeConfig().Buzzers
		raw, err := config.Serialize(cfg)
		if err != nil {
			t.Fatal(err)
		}
		fd.cfg, fd.drop = raw, c.drop
		err = c.run(s, fd)
		wrongText := !errors.Is(err, opendisplay.ErrDisconnected) || !strings.Contains(err.Error(), c.want) || !strings.Contains(hint(err), "run the command again")
		if wrongText {
			t.Errorf("%s: error %v, hint %q; want %q and to run it again", c.name, err, hint(err), c.want)
		}
	}
}

func TestKeepPackets(t *testing.T) {
	on := func() *config.Config {
		return &config.Config{LengthPrefixed: []config.LengthPrefixedPacket{{Type: 0xAE, Body: []byte{1}}}, FindMyRaw: []byte{2}, UnparsedTail: []byte{3}}
	}
	for _, c := range []struct {
		name string
		file *config.Config
		want []string
	}{
		{"the file has all", on(), nil},
		{"the file has none", &config.Config{}, []string{"0xae", "Find My", "unknown"}},
		{"the file has no Find My", &config.Config{LengthPrefixed: on().LengthPrefixed, UnparsedTail: []byte{3}}, []string{"Find My"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := strings.Join(keepPackets(on(), c.file), ", ")
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("lost packets %q, want %q in it", got, w)
				}
			}
			if len(c.want) == 0 && got != "" {
				t.Errorf("lost packets %q, want none", got)
			}
			if again := keepPackets(on(), c.file); len(again) != 0 {
				t.Errorf("%q still lost after the copy", again)
			}
		})
	}
	if lost := keepPackets(&config.Config{}, &config.Config{}); len(lost) != 0 {
		t.Errorf("a display with no such packets: %q", lost)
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

func TestFailedExportSavesNothing(t *testing.T) {
	dir := t.TempDir()
	for name, refuse := range map[string]uint16{"none/a.json": 0, "b.json": protocol.CmdConfigRead} {
		s, fd, _, out, _ := fakeShell(t)
		fd.refuse = refuse
		file := filepath.Join(dir, name)
		if _, err := s.exec("export-config "+file, nil); err == nil || strings.Contains(out.String(), "Saved") {
			t.Errorf("%s: error %v, output %q; want an error and no success message", name, err, out)
		}
		if _, err := os.Stat(file); err == nil {
			t.Errorf("%s: a file with no config is there", name)
		}
	}
}

func TestWriteConfigKeepsPackets(t *testing.T) {
	onDisplay := fakeConfig()
	onDisplay.LengthPrefixed = []config.LengthPrefixedPacket{{Type: 0xAE, Body: []byte{1, 2}}}
	for _, c := range []struct {
		name          string
		keep, discard bool
		packets       int
		written       bool
	}{
		{"no flag", false, false, 0, false},
		{"-keep", true, false, 1, true},
		{"-discard", false, true, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, _, _ = fakeShell(t)
			fd, err := fakeDisplayWith(onDisplay)
			if err != nil {
				t.Fatal(err)
			}
			dev, err := opendisplay.Open(fd, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = writeConfig(dev, fakeConfig(), c.keep, c.discard)
			if !c.written {
				refused := err != nil && fd.written == nil && strings.Contains(err.Error(), "0xae")
				if !refused {
					t.Fatalf("error %v, %d bytes written; want a refusal that names the packet", err, len(fd.written))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := config.Parse(fd.written, false)
			if err != nil || len(got.LengthPrefixed) != c.packets {
				t.Fatalf("written config: %v, want %d packets of the display", err, c.packets)
			}
		})
	}
}

func TestWriteConfigOnADisplayWithoutAUsableConfig(t *testing.T) {
	for name, cfg := range map[string][]byte{"no config": nil, "a config that does not parse": {1, 2, 3}} {
		t.Run(name, func(t *testing.T) {
			_, _, _, out, errOut := fakeShell(t)
			fd := newFakeDisplay(t)
			fd.cfg = cfg
			dev, err := opendisplay.Open(fd, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeConfig(dev, fakeConfig(), false, false); err != nil {
				t.Fatal(err)
			}
			if _, err := config.Parse(fd.written, false); err != nil || !strings.Contains(out.String(), "Config written.") {
				t.Errorf("written config: %v, output %q", err, out)
			}
			if warned := strings.Contains(errOut.String(), "can change the encryption"); warned != (cfg != nil) {
				t.Errorf("a key warning: %v; want one only when the display can hold a key", warned)
			}
		})
	}
}

func TestKeyWarningStandsOnItsOwnLine(t *testing.T) {
	_, _, _, _, errOut := fakeShell(t)
	old := st
	st = &status{tty: true}
	t.Cleanup(func() { st = old })
	st.stage("Reading config")
	c := fakeConfig()
	c.Security = &config.SecurityConfig{EncryptionEnabled: 1, EncryptionKey: config.EncryptionKey{1}}
	dev, err := opendisplay.Open(newFakeDisplay(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	warnKey(dev, fakeConfig(), c)
	if got := errOut.String(); !strings.Contains(got, "\rwarning: ") {
		t.Errorf("the warning joins the status text: %q", got)
	}
}

func TestWriteConfigDiscardNeedsNoRead(t *testing.T) {
	for _, discard := range []bool{false, true} {
		_, _, _, _, _ = fakeShell(t)
		fd := newFakeDisplay(t)
		fd.refuse = protocol.CmdConfigRead
		dev, err := opendisplay.Open(fd, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = writeConfig(dev, fakeConfig(), false, discard)
		if (err == nil) != discard || (fd.written != nil) != discard {
			t.Errorf("discard %v: error %v, %d bytes written", discard, err, len(fd.written))
		}
	}
}

func TestWriteConfigReportsALostLink(t *testing.T) {
	_, _, _, out, _ := fakeShell(t)
	fd := newFakeDisplay(t)
	fd.drop = protocol.CmdConfigWrite
	dev, err := opendisplay.Open(fd, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeConfig(dev, fakeConfig(), false, false); err == nil || out.Len() != 0 {
		t.Errorf("error %v, output %q; want an error and no success message", err, out)
	}
}

func TestWriteConfigWarnsAboutTheKey(t *testing.T) {
	withKey := func(b byte) *config.Config {
		c := fakeConfig()
		c.Security = &config.SecurityConfig{EncryptionEnabled: 1, EncryptionKey: config.EncryptionKey{b}}
		return c
	}
	keyOff := withKey(1)
	keyOff.Security.EncryptionEnabled = 0
	for _, c := range []struct {
		name          string
		major         byte
		display, file *config.Config
		want          string
		discard       bool
		damaged       bool
		refuse, drop  uint16
	}{
		{name: "another key", major: 2, display: withKey(1), file: withKey(2), want: "the key file must hold"},
		{name: "encryption on", major: 2, display: fakeConfig(), file: withKey(2), want: "the key file must hold"},
		{name: "encryption off", major: 2, display: withKey(1), file: fakeConfig(), want: "delete the key file"},
		{name: "the same key", major: 2, display: withKey(1), file: withKey(1)},
		{name: "firmware 3 keeps its key", major: 3, display: withKey(1), file: fakeConfig()},
		{name: "a key that is off", major: 2, display: keyOff, file: fakeConfig()},
		{name: "another key with -discard", major: 2, display: withKey(1), file: withKey(2), want: "the key file must hold", discard: true},
		{name: "a damaged config that can hold a key", major: 2, display: withKey(1), file: fakeConfig(), want: "delete the key file", damaged: true},
		{name: "a read that fails with -discard", major: 2, display: withKey(1), file: withKey(2), want: "the key file must hold", discard: true, refuse: protocol.CmdConfigRead},
		{name: "no version", major: 2, display: withKey(1), file: withKey(2), want: "the key file must hold", refuse: protocol.CmdFirmwareVersion},
		{name: "a link that drops at the write", major: 2, display: withKey(1), file: withKey(2), want: "the key file must hold", drop: protocol.CmdConfigWrite},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, _, errOut := fakeShell(t)
			fd, err := fakeDisplayWith(c.display)
			if err != nil {
				t.Fatal(err)
			}
			fd.major, fd.refuse, fd.drop = c.major, c.refuse, c.drop
			if c.damaged {
				fd.cfg = fd.cfg[:len(fd.cfg)-3]
			}
			dev, err := opendisplay.Open(fd, nil)
			if err != nil {
				t.Fatal(err)
			}
			err = writeConfig(dev, c.file, false, c.discard)
			if written := c.drop == 0; (err == nil) != written || (fd.written != nil) != written {
				t.Errorf("error %v, %d bytes written; want a write: %v", err, len(fd.written), written)
			}
			got := errOut.String()
			warns := strings.Contains(got, "warning")
			if warns != (c.want != "") || !strings.Contains(got, c.want) {
				t.Errorf("stderr %q, want %q", got, c.want)
			}
		})
	}
}

func TestReadConfigFileWarnsAboutUnknownNames(t *testing.T) {
	js, err := os.ReadFile("../../config/testdata/full.export.json")
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _, errOut := fakeShell(t)
	file := filepath.Join(t.TempDir(), "new.json")
	for text, want := range map[string]string{string(js): "", strings.Replace(string(js), `"cs_pin_2"`, `"frame_shape"`, 1): "display.frame_shape"} {
		errOut.Reset()
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readConfigFile(t.Context(), file); err != nil {
			t.Fatal(err)
		}
		if got := errOut.String(); !strings.Contains(got, want) || (want == "") != (got == "") {
			t.Errorf("warning %q, want %q in it", got, want)
		}
	}
}
