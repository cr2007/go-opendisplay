package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/fwsim"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func TestSplitLine(t *testing.T) {
	for in, want := range map[string][]string{
		"":                                 nil,
		"  \t ":                            nil,
		"buzz":                             {"buzz"},
		"  upload  -fit cover\ta.png ":     {"upload", "-fit", "cover", "a.png"},
		`buzz -melody "C6/8 E6/8 R/16"`:    {"buzz", "-melody", "C6/8 E6/8 R/16"},
		`buzz -melody 'C6/8 E6/8'`:         {"buzz", "-melody", "C6/8 E6/8"},
		`upload "my photo.png"`:            {"upload", "my photo.png"},
		`raw -cmd ""`:                      {"raw", "-cmd", ""},
		`x "it's" 'say "hi"'`:              {"x", "it's", `say "hi"`},
		`upload -preview=out" "file.png a`: {"upload", "-preview=out file.png", "a"},
		`play a\ b`:                        {"play", "a b"},
		`x it\'s "a \"b\""`:                {"x", "it's", `a "b"`},
		`upload C:\pics\a.png \\srv\x a\`:  {"upload", `C:\pics\a.png`, `\\srv\x`, `a\`},
		`x 'a\ b'`:                         {"x", `a\ b`},
	} {
		got, err := splitLine(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("splitLine(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{`buzz -melody "C6/8`, `upload 'a.png`} {
		if _, err := splitLine(in); err == nil {
			t.Errorf("splitLine(%q): open quote accepted", in)
		}
	}
}

type fakeDisplay struct {
	notes       chan []byte
	cfg         []byte
	configReads int
	buzzes      int
	steps       []int
	written     []byte
	cfgW        fwsim.ConfigWrite
	reboots     int
	image       []byte
	out         string
	onStart     func()
	msd         []byte
	msdReads    int
	onClose     func()
	direct      bool
	hold, drop  uint16
	refuse      uint16
	major       byte
	dropData    int
	gone        chan struct{}
	end         func()
}

func newFakeDisplay(t *testing.T) *fakeDisplay {
	t.Helper()
	f, err := fakeDisplayWith(fakeConfig())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func fakeConfig() *config.Config {
	return &config.Config{
		System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{},
		Power:   &config.PowerOption{PowerMode: 1},
		Buzzers: []config.PassiveBuzzer{{DrivePin: 5, EnablePin: 0xFF}},
	}
}

func fakeDisplayWith(c *config.Config) (*fakeDisplay, error) {
	raw, err := config.Serialize(c)
	if err != nil {
		return nil, err
	}
	gone := make(chan struct{})
	return &fakeDisplay{notes: make(chan []byte, 16), cfg: raw, msd: fwsim.MSD(), gone: gone, end: sync.OnceFunc(func() { close(gone) })}, nil
}

// Write answers frame as the firmware does, and records what it changes. A write of f.hold
// waits for Close and then fails. With f.drop set, the display takes frames until f.drop.
func (f *fakeDisplay) Write(frame []byte, _ bool) error {
	op := protocol.Code(frame)
	if op == f.hold {
		<-f.gone
		if f.drop == 0 {
			close(f.notes)
			return errors.New("link closed")
		}
	}
	switch op {
	case f.drop:
		close(f.notes)
	case f.refuse:
		f.notes <- []byte{0xFF, byte(f.refuse), 0x01, 0x00}
	case protocol.CmdConfigRead:
		f.configReads++
		for _, c := range fwsim.ConfigRead(f.cfg) {
			f.notes <- c
		}
	case protocol.CmdFirmwareVersion:
		f.notes <- fwsim.FirmwareVersion(cmp.Or(f.major, 2), 27, 1)
	case protocol.CmdConfigWrite, protocol.CmdConfigChunk:
		reply, cfg, saved := f.cfgW.Add(protocol.Code(frame), frame[2:])
		if saved {
			f.cfg, f.written = cfg, cfg
		}
		f.notes <- reply
	case protocol.CmdConfigClear:
		f.cfg = nil
		f.notes <- fwsim.ACK(protocol.CmdConfigClear)
	case protocol.CmdReadMSD:
		f.msdReads++
		f.notes <- append([]byte{0x00, 0x44}, f.msd...)
	case protocol.CmdReboot:
		f.reboots++
	case protocol.CmdBuzzer:
		f.buzzes++
		f.steps = append(f.steps, int(frame[5]))
		f.notes <- fwsim.ACK(protocol.CmdBuzzer)
	case protocol.CmdDirectWriteStart:
		if f.onStart != nil {
			f.onStart()
		}
		f.image, f.direct = f.image[:0], true
		f.notes <- []byte{0x00, 0x70}
	case protocol.CmdDirectWriteData:
		f.image = append(f.image, frame[2:]...)
		if f.dropData--; f.dropData == 0 {
			close(f.notes)
			return errors.New("link closed")
		}
		f.notes <- []byte{0x00, 0x71}
	case protocol.CmdDirectWriteEnd:
		if !f.direct {
			return nil
		}
		f.direct = false
		if f.out != "" {
			if err := os.WriteFile(f.out, f.image, 0o600); err != nil {
				return err
			}
		}
		f.notes <- []byte{0x00, 0x72}
		f.notes <- []byte{0x00, 0x73}
	}
	return nil
}

func (f *fakeDisplay) Notifications() <-chan []byte { return f.notes }
func (f *fakeDisplay) MaxFrame() int                { return protocol.DefaultMaxFrame }

func (f *fakeDisplay) Close() error {
	if f.onClose != nil {
		f.onClose()
	}
	f.end()
	return nil
}

func fakeShell(t *testing.T) (*shell, *fakeDisplay, *int, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	fd := newFakeDisplay(t)
	dev, err := opendisplay.Open(fd, nil)
	if err != nil {
		t.Fatal(err)
	}
	l := &link{dev: dev, f: ble.Found{Name: "OD000000", Address: "AA:BB:CC:DD:EE:FF"}}
	opens := 0
	s := &shell{base: context.Background(), open: func(context.Context) (*link, error) { opens++; return l, nil }}
	var o, e bytes.Buffer
	stdout, stderr, st.tty = &o, &e, false
	t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })
	return s, fd, &opens, &o, &e
}

func TestShellPiped(t *testing.T) {
	s, fd, opens, out, errOut := fakeShell(t)
	in := "buzz\n\ninfo -json\nbuzz -melody 'C6/8 E6/8'\nexit\nbuzz\n"
	if err := s.run(strings.NewReader(in)); err != nil {
		t.Fatalf("run: %v\n%s", err, errOut)
	}
	if fd.buzzes != 2 || *opens != 3 {
		t.Fatalf("%d buzzes and %d opens, want 2 and 3 (exit stops the input)", fd.buzzes, *opens)
	}
	if fd.configReads != 1 {
		t.Fatalf("%d config reads, want 1", fd.configReads)
	}
	for _, want := range []string{"Buzzer 0 plays 880 Hz", `"firmware": "2.27.1"`, "Buzzer 0 plays 2 notes"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout has no %q:\n%s", want, out)
		}
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr is not empty with no terminal:\n%s", errOut)
	}
}

func TestShellPipedStopsAtError(t *testing.T) {
	s, fd, _, _, _ := fakeShell(t)
	err := s.run(strings.NewReader("buzz -tone 50\nbuzz\n"))
	if _, ok := errors.AsType[*usageError](err); !ok {
		t.Fatalf("run: %v, want a usage error", err)
	}
	if fd.buzzes != 0 {
		t.Fatalf("%d buzzes after the error, want 0", fd.buzzes)
	}
}

func TestShellPipedLineTooLong(t *testing.T) {
	s, fd, _, _, _ := fakeShell(t)
	err := s.run(strings.NewReader("buzz\n" + strings.Repeat("x", 1<<17) + "\nbuzz\n"))
	if err == nil {
		t.Fatal("run: no error for a 128 KiB line")
	}
	if fd.buzzes != 1 {
		t.Fatalf("%d buzzes, want 1 (the line before the long one)", fd.buzzes)
	}
}

func TestShellExec(t *testing.T) {
	s, _, opens, out, _ := fakeShell(t)
	for _, line := range []string{"exit", "quit", "  quit  "} {
		if done, err := s.exec(line, nil); !done || err != nil {
			t.Errorf("%q: done %v, err %v", line, done, err)
		}
	}
	if done, err := s.exec("help", nil); done || err != nil {
		t.Fatalf("help: %v %v", done, err)
	}
	for _, c := range commands {
		if got := strings.Contains(out.String(), "  "+c.name+" "); got != c.link {
			t.Errorf("help lists %s: %v, want %v", c.name, got, c.link)
		}
	}
	out.Reset()
	if _, err := s.exec("help upload", nil); err != nil || !strings.Contains(out.String(), "Usage: opendisplay upload") {
		t.Fatalf("help upload: %v\n%s", err, out)
	}
	if strings.Contains(out.String(), "-key-file") {
		t.Error("help upload in the shell shows the device flags")
	}
	if _, err := s.exec("upload -", nil); err == nil {
		t.Error("upload from stdin accepted")
	}
	if _, err := s.exec("upload", nil); err == nil {
		t.Error("upload with no image accepted")
	}
	if _, err := s.exec("info -", nil); err == nil || strings.Contains(err.Error(), "stdin") {
		t.Errorf("info -: %v; want the error of info, not the stdin refusal of upload", err)
	}
	if *opens != 0 {
		t.Fatalf("%d opens, want 0: no line needed the display", *opens)
	}
}

func TestShellHelpFlagAfterAnArgument(t *testing.T) {
	s, _, opens, out, _ := fakeShell(t)
	for _, line := range []string{"upload photo.png -h", "upload - --help", "buzz extra -help"} {
		out.Reset()
		if _, err := s.exec(line, nil); err != nil || !strings.HasPrefix(out.String(), "Usage: opendisplay ") {
			t.Errorf("%q: error %v, stdout %q; want the help", line, err, out.String())
		}
	}
	if *opens != 0 {
		t.Errorf("%d opens, want 0: the help needs no display", *opens)
	}
}

func TestShellUnknownCommand(t *testing.T) {
	s, _, _, _, _ := fakeShell(t)
	for line, hint := range map[string]string{
		"uplaod":       "did you mean upload?",
		"exti":         "did you mean exit?",
		"scan":         `type "help" to list the commands`,
		"write-config": `type "help" to list the commands`,
		"help bzz":     "did you mean buzz?",
	} {
		_, err := s.exec(line, nil)
		ue, ok := errors.AsType[*usageError](err)
		if !ok || ue.hint != hint {
			t.Errorf("%q: %v, want hint %q", line, err, hint)
		}
	}
}

func TestShellLongMelody(t *testing.T) {
	s, fd, _, _, errOut := fakeShell(t)
	var waits []time.Duration
	wait = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	t.Cleanup(func() { wait = sleepCtx })
	in := "buzz -melody '" + strings.Repeat("A5:100 C6:100 ", 125) + "'\n"
	if err := s.run(strings.NewReader(in)); err != nil {
		t.Fatalf("run: %v\n%s", err, errOut)
	}
	if !slices.Equal(fd.steps, []int{119, 119, 12}) {
		t.Errorf("frames of %v steps, want [119 119 12]", fd.steps)
	}
	wrongWaits := len(waits) != 2 || waits[0] < 11800*time.Millisecond || waits[0] > 11900*time.Millisecond
	if wrongWaits {
		t.Errorf("waits %v, want 2 of about 11.9 s", waits)
	}
}

func TestRefusedMelodyPartHasItsNumber(t *testing.T) {
	const reason = "buzzer command refused: it is too short"
	for _, c := range []struct {
		notes int
		want  string
	}{{1, reason}, {250, "part 2 of 3 of the melody: " + reason}} {
		s, fd, _, _, errOut := fakeShell(t)
		wait = func(context.Context, time.Duration) error { fd.refuse = protocol.CmdBuzzer; return nil }
		t.Cleanup(func() { wait = sleepCtx })
		if c.notes == 1 {
			fd.refuse = protocol.CmdBuzzer
		}
		err := s.run(strings.NewReader("buzz -melody '" + strings.Repeat("A5:100 ", c.notes) + "'\n"))
		text := fmt.Sprint(err, errOut)
		wrongText := err == nil || !strings.Contains(text, c.want) || strings.Contains(text, "part 1")
		if wrongText {
			t.Errorf("%d notes: %v\n%s, want %q", c.notes, err, errOut, c.want)
		}
	}
}

func TestShellVolume(t *testing.T) {
	s, fd, _, out, errOut := fakeShell(t)
	if err := s.run(strings.NewReader("volume\nvolume -set 10\n")); err != nil {
		t.Fatalf("run: %v\n%s", err, errOut)
	}
	if !strings.Contains(out.String(), "50%") || !strings.HasSuffix(out.String(), "Volume set to 10%.\n") {
		t.Errorf("output %q, want the old 50%% and the new 10%%", out)
	}
	c, err := config.Parse(fd.written, false)
	if err != nil {
		t.Fatalf("written config: %v (%d bytes)", err, len(fd.written))
	}
	d := c.Buzzers[0].DutyPercent
	wrongWrite := d != 10 || c.Buzzers[0].DrivePin != 5 || fd.reboots != 0
	if wrongWrite {
		t.Errorf("duty %d, drive pin %d, %d reboots; want 10, 5 and 0", d, c.Buzzers[0].DrivePin, fd.reboots)
	}
}

// TestShellVolumeAfterARawConfigWrite checks that volume -set keeps a config
// that raw wrote on the same link.
func TestShellVolumeAfterARawConfigWrite(t *testing.T) {
	s, fd, _, _, errOut := fakeShell(t)
	next := fakeConfig()
	next.Buzzers[0].DrivePin = 9
	raw, err := config.Serialize(next)
	if err != nil {
		t.Fatal(err)
	}
	frame, rest := protocol.ConfigWrite(raw)
	if len(rest) != 0 {
		t.Fatalf("the config needs %d chunks, want one frame", len(rest))
	}
	for _, line := range []string{"volume", fmt.Sprintf("raw -cmd %x", frame), "volume -set 10"} {
		if _, err := s.exec(line, nil); err != nil {
			t.Fatalf("%s: %v\n%s", line, err, errOut)
		}
		if fd.written != nil {
			fd.cfg = fd.written
		}
	}
	got, err := config.Parse(fd.written, false)
	if err != nil || got.Buzzers[0].DrivePin != 9 {
		t.Fatalf("the display holds drive pin %d, %v; want 9, the value that raw wrote", got.Buzzers[0].DrivePin, err)
	}
}

// TestShellReadsTheConfigAgainAfterAnUnansweredWrite checks that volume shows
// the value of the display after a config write whose reply did not come.
func TestShellReadsTheConfigAgainAfterAnUnansweredWrite(t *testing.T) {
	s, fd, _, out, _ := fakeShell(t)
	next := fakeConfig()
	next.Buzzers[0].DutyPercent = 10
	raw, err := config.Serialize(next)
	if err != nil {
		t.Fatal(err)
	}
	fd.refuse = protocol.CmdConfigWrite
	if _, err := s.exec("volume -set 10", nil); err == nil {
		t.Fatal("no error for a write with a wrong reply")
	}
	fd.refuse, fd.cfg = 0, raw
	out.Reset()
	if _, err := s.exec("volume", nil); err != nil || !strings.Contains(out.String(), "volume: 10%") {
		t.Fatalf("output %q, %v; want the 10%% of the display", out, err)
	}
}

func TestShellVolumeRange(t *testing.T) {
	for _, v := range []string{"0", "51", "x"} {
		s, fd, _, _, _ := fakeShell(t)
		if err := s.run(strings.NewReader("volume -set " + v + "\n")); err == nil || fd.written != nil {
			t.Errorf("volume %s: err %v, wrote %d bytes", v, err, len(fd.written))
		}
	}
}

func TestShellRestartMarksLink(t *testing.T) {
	for _, line := range []string{"reboot", "sleep", "volume -set 10", "buzz"} {
		s, _, _, _, errOut := fakeShell(t)
		if err := s.run(strings.NewReader(line + "\n")); err != nil {
			t.Fatalf("%s: %v\n%s", line, err, errOut)
		}
		l, err := s.open(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if want := line == "reboot" || line == "sleep"; l.closing != want {
			t.Errorf("%s: closing %v, want %v", line, l.closing, want)
		}
	}
}

func TestFakeDisplayRepliesHaveFourBytes(t *testing.T) {
	fd := newFakeDisplay(t)
	for op, status := range map[uint16]byte{protocol.CmdConfigWrite: 0x00, protocol.CmdConfigChunk: 0xFF, protocol.CmdBuzzer: 0x00} {
		if err := fd.Write(protocol.Frame(op, []byte{0, 0, 0, 0, 0, 1}), true); err != nil {
			t.Fatal(err)
		}
		if got, want := <-fd.notes, []byte{status, byte(op), 0x00, 0x00}; !bytes.Equal(got, want) {
			t.Errorf("reply to 0x%04x is % x, want % x", op, got, want)
		}
	}
}
