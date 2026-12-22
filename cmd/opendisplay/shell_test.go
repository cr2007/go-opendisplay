package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"slices"
	"strings"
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
	wantWrite   int
	reboots     int
	image       []byte
	out         string
	onStart     func()
	msd         []byte
	onClose     func()
	direct      bool
}

// newFakeDisplay gives a fake display with the config of fakeConfig.
func newFakeDisplay(t *testing.T) *fakeDisplay {
	t.Helper()
	f, err := fakeDisplayWith(fakeConfig())
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// fakeConfig gives a config with one buzzer and no display.
func fakeConfig() *config.Config {
	return &config.Config{
		System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{},
		Power:   &config.PowerOption{PowerMode: 1},
		Buzzers: []config.PassiveBuzzer{{DrivePin: 5, EnablePin: 0xFF}},
	}
}

// fakeDisplayWith gives a fake display with the config c.
func fakeDisplayWith(c *config.Config) (*fakeDisplay, error) {
	raw, err := config.Serialize(c)
	if err != nil {
		return nil, err
	}
	return &fakeDisplay{notes: make(chan []byte, 16), cfg: raw}, nil
}

// Write answers frame as the firmware does, and records what it changes.
func (f *fakeDisplay) Write(frame []byte, _ bool) error {
	switch protocol.Code(frame) {
	case protocol.CmdConfigRead:
		f.configReads++
		for _, c := range fwsim.ConfigRead(f.cfg) {
			f.notes <- c
		}
	case protocol.CmdFirmwareVersion:
		f.notes <- fwsim.FirmwareVersion(2, 27, 1)
	case protocol.CmdConfigWrite:
		p := frame[2:]
		if n := int(binary.LittleEndian.Uint16(p)); len(p) >= 2 && n > len(p)-2 {
			f.wantWrite, f.written = n, append([]byte(nil), p[2:]...)
		} else {
			f.wantWrite, f.written = len(p), append([]byte(nil), p...)
		}
		f.notes <- fwsim.ACK(protocol.CmdConfigWrite)
	case protocol.CmdConfigChunk:
		f.written = append(f.written, frame[2:]...)
		f.notes <- fwsim.ACK(protocol.CmdConfigChunk)
	case protocol.CmdReadMSD:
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

// Close calls f.onClose when it is set.
func (f *fakeDisplay) Close() error {
	if f.onClose != nil {
		f.onClose()
	}
	return nil
}

// fakeShell gives a shell on a fake display, the count of its opens, and the
// buffers of stdout and stderr.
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
	if *opens != 0 {
		t.Fatalf("%d opens, want 0: no line needed the display", *opens)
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
	if len(waits) != 2 || waits[0] < 11800*time.Millisecond || waits[0] > 11900*time.Millisecond {
		t.Errorf("waits %v, want 2 of about 11.9 s", waits)
	}
}

func TestShellVolume(t *testing.T) {
	s, fd, _, out, errOut := fakeShell(t)
	if err := s.run(strings.NewReader("volume\nvolume -set 10\n")); err != nil {
		t.Fatalf("run: %v\n%s", err, errOut)
	}
	if !strings.Contains(out.String(), "50%") || !strings.Contains(out.String(), "10%") {
		t.Errorf("output %q, want the old 50%% and the new 10%%", out)
	}
	c, err := config.Parse(fd.written, false)
	if err != nil || len(fd.written) != fd.wantWrite {
		t.Fatalf("written config: %v (%d of %d bytes)", err, len(fd.written), fd.wantWrite)
	}
	if d := c.Buzzers[0].DutyPercent; d != 10 || c.Buzzers[0].DrivePin != 5 || fd.reboots != 1 {
		t.Errorf("duty %d, drive pin %d, %d reboots; want 10, 5 and 1", d, c.Buzzers[0].DrivePin, fd.reboots)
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
		if want := line != "buzz"; l.closing != want {
			t.Errorf("%s: closing %v, want %v", line, l.closing, want)
		}
	}
}

func TestFakeDisplayACKsHaveFourBytes(t *testing.T) {
	fd := newFakeDisplay(t)
	for _, op := range []uint16{protocol.CmdConfigWrite, protocol.CmdConfigChunk, protocol.CmdBuzzer} {
		if err := fd.Write(protocol.Frame(op, []byte{0, 0, 0, 0, 0, 1}), true); err != nil {
			t.Fatal(err)
		}
		if got, want := <-fd.notes, []byte{0x00, byte(op), 0x00, 0x00}; !bytes.Equal(got, want) {
			t.Errorf("reply to 0x%04x is % x, want % x", op, got, want)
		}
	}
}

func TestFakeDisplayConfigReadFramesHaveAtMost100Bytes(t *testing.T) {
	c := fakeConfig()
	c.Displays = []config.DisplayConfig{{PixelWidth: 800, PixelHeight: 480}}
	fd, err := fakeDisplayWith(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := fd.Write(protocol.Frame(protocol.CmdConfigRead), true); err != nil {
		t.Fatal(err)
	}
	if n := len(fd.notes); n < 2 || len(<-fd.notes) > 100 {
		t.Fatalf("%d frames, want 2 or more of at most 100 bytes", n)
	}
}

func TestShellCtrlCStopsTheMelody(t *testing.T) {
	s, fd, _, _, _ := fakeShell(t)
	wait = func(context.Context, time.Duration) error { return context.Canceled }
	t.Cleanup(func() { wait = sleepCtx })
	in := "buzz -melody '" + strings.Repeat("A5:100 C6:100 ", 125) + "'\n"
	_ = s.run(strings.NewReader(in))
	if !slices.Equal(fd.steps, []int{119, 0}) {
		t.Errorf("frames of %v steps, want [119 0]: a stop frame after Ctrl-C (spec/tla BuzzStop.cfg)", fd.steps)
	}
}
