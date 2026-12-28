package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

// runCLI runs the CLI with args and no serve, and gives the exit status, stdout and stderr.
func runCLI(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	stdout, stderr, st.tty = &o, &e, false
	t.Cleanup(func() { stdout, stderr = os.Stdout, os.Stderr })
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	code = run(context.Background(), args)
	return code, o.String(), e.String()
}

// isASCII reports whether s holds only printable ASCII, newlines and tabs.
func isASCII(s string) bool {
	for _, r := range s {
		control := r < 0x20 && r != '\n' && r != '\t'
		if r > 0x7e || control {
			return false
		}
	}
	return true
}

func TestStoppingLine(t *testing.T) {
	const line = "stopping (press Ctrl-C again to quit at once)\n"
	if got := stoppingLine(false, "press Ctrl-C"); got != line {
		t.Errorf("no terminal: %q, want %q", got, line)
	}
	if got := stoppingLine(true, "press Ctrl-C"); got != "\n"+line {
		t.Errorf("terminal: %q, want the line below the echoed ^C", got)
	}
}

func TestMainHelp(t *testing.T) {
	for _, args := range [][]string{nil, {"help"}, {"-h"}, {"--help"}} {
		code, out, _ := runCLI(t, args...)
		if code != 0 {
			t.Fatalf("%q: exit %d, want 0", args, code)
		}
		for _, c := range commands {
			if !strings.Contains(out, c.name) || !strings.Contains(out, c.summary) {
				t.Errorf("%q: help does not list %s", args, c.name)
			}
		}
		if !isASCII(out) {
			t.Errorf("%q: help has non-ASCII text", args)
		}
	}
}

func TestHelpEveryCommand(t *testing.T) {
	for _, c := range commands {
		code, out, _ := runCLI(t, "help", c.name)
		if code != 0 {
			t.Fatalf("help %s: exit %d", c.name, code)
		}
		for _, want := range []string{"Usage: opendisplay " + c.name, c.summary, "Flags:", "Examples:"} {
			if !strings.Contains(out, want) {
				t.Errorf("help %s: no %q in\n%s", c.name, want, out)
			}
		}
		if n := len(c.examples); n < 2 || n > 3 {
			t.Errorf("%s has %d examples, want 2 or 3", c.name, n)
		}
		if !isASCII(out) {
			t.Errorf("help %s has non-ASCII text", c.name)
		}
		if _, _, dash := runCLI(t, c.name, "-h"); dash != "" {
			t.Errorf("%s -h wrote to stderr: %s", c.name, dash)
		}
		if code, same, _ := runCLI(t, c.name, "-h"); code != 0 || same != out {
			t.Errorf("%s -h differs from help %s", c.name, c.name)
		}
		for _, ex := range c.examples {
			args, _ := splitLine(ex)
			badExample := len(args) < 2 || args[0] != "opendisplay" || args[1] != c.name
			if badExample {
				t.Errorf("example %q does not start with opendisplay %s", ex, c.name)
				continue
			}
			if run, err := c.parse(args[2:], nil); err != nil || run == nil {
				t.Errorf("example %q does not parse: %v", ex, err)
			}
		}
	}
}

func TestHelpFlagAfterAnArgument(t *testing.T) {
	for _, args := range [][]string{
		{"upload", "photo.png", "-h"},
		{"upload", "photo.png", "-help"},
		{"upload", "photo.png", "--help"},
		{"upload", "-", "-h"},
		{"upload", "photo.png", "-fit", "cover", "-h"},
		{"upload", "photo.png", "other.png", "-h"},
		{"info", "extra", "-h"},
		{"serve", "extra", "-h"},
		{"shell", "extra", "-h"},
		{"write-config", "config.json", "-h"},
		{"completion", "bash", "-h"},
	} {
		_, want, _ := runCLI(t, "help", args[0])
		code, out, errOut := runCLI(t, args...)
		onlyHelp := code == 0 && out == want && errOut == ""
		if !onlyHelp {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want the help of %s", args, code, out, errOut, args[0])
		}
	}
	for _, args := range [][]string{
		{"upload", "photo.png", "--", "-h"},
		{"upload", "--", "photo.png", "-h"},
		{"upload", "photo.png", "-d", "-h"},
		{"upload", "photo.png", "-nosuch", "-h"},
	} {
		code, out, errOut := runCLI(t, args...)
		onlyUsageError := code == 2 && out == "" && strings.Contains(errOut, "upload takes 1 argument")
		if !onlyUsageError {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want a usage error", args, code, out, errOut)
		}
	}
	if run, err := uploadCmd.parse([]string{"-d", "-h", "photo.png"}, nil); err != nil || run == nil {
		t.Errorf("-d -h: %v; want -h as the value of -d", err)
	}
}

func TestWrongModeNamesTheValues(t *testing.T) {
	for _, tc := range []struct{ flag, value, msg, hint string }{
		{"-dither", "burke", `-dither must be burkes, none, `, "did you mean burkes?"},
		{"-dither", "zzzzzz", ` or dizzy, got "zzzzzz"`, `run "opendisplay help upload"`},
		{"-fit", "covr", `-fit must be contain, cover, crop or stretch, got "covr"`, "did you mean cover?"},
		{"-fit", "wrong", `-fit must be contain, cover, crop or stretch, got "wrong"`, `run "opendisplay help upload"`},
		{"-refresh", "fats", `-refresh must be full or fast, got "fats"`, "did you mean fast?"},
	} {
		code, _, errOut := runCLI(t, "upload", tc.flag, tc.value, "none.png")
		namesValues := code == 2 && strings.Contains(errOut, tc.msg) && strings.Contains(errOut, "hint: "+tc.hint+"\n")
		if !namesValues {
			t.Errorf("%s %s: exit %d, stderr %q; want %q and the hint %q", tc.flag, tc.value, code, errOut, tc.msg, tc.hint)
		}
	}
}

func TestSuggest(t *testing.T) {
	for in, want := range map[string]string{
		"uplod": "upload", "scna": "scan", "buz": "buzz", "inf": "info",
		"reboto": "reboot", "write-conifg": "write-config", "xyz": "", "": "",
	} {
		if got := suggest(in, cmdNames(false)); got != want {
			t.Errorf("suggest(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSuggestSkipsALongName(t *testing.T) {
	long := strings.Repeat("a", 1<<20)
	if n := testing.AllocsPerRun(1, func() { suggest(long, cmdNames(false)) }); n > 1000 {
		t.Errorf("%.0f allocations for a name of 1 MiB; want no distance for a name that is too long", n)
	}
}

func TestUnknownCommand(t *testing.T) {
	code, _, errOut := runCLI(t, "uplod")
	if code != 2 || !strings.Contains(errOut, "did you mean upload?") {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if code, _, errOut = runCLI(t, "help", "scna"); code != 2 || !strings.Contains(errOut, "did you mean scan?") {
		t.Fatalf("help scna: exit %d, stderr %q", code, errOut)
	}
	if code, _, errOut = runCLI(t, "zzzzzz"); code != 2 || strings.Contains(errOut, "did you mean") {
		t.Fatalf("zzzzzz: exit %d, stderr %q", code, errOut)
	}
}

func TestUsageErrorsExit2(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"scan", "-x"}, "flag provided but not defined"},
		{[]string{"upload"}, "takes 1 argument"},
		{[]string{"upload", "a.png", "-d", "AA:BB:CC:DD:EE:FF"}, "put the flags before"},
		{[]string{"upload", "-fit", "zoom", "a.png"}, "fit"},
		{[]string{"info", "extra"}, "takes no arguments"},
		{[]string{"preview", "-"}, "cannot read the image from stdin"},
		{[]string{"raw"}, "-cmd"},
		{[]string{"sleep", "-s", "70000"}, "65535"},
		{[]string{"upload", "-state", "s.bin", "-no-compress", "a.png"}, "-state cannot go with -no-compress"},
		{[]string{"upload", "-full-after", "-1", "a.png"}, "-full-after must be 0 or more"},
	} {
		code, _, errOut := runCLI(t, tc.args...)
		wrongUsageError := code != 2 || !strings.Contains(errOut, tc.want) || !strings.Contains(errOut, "hint:")
		if wrongUsageError {
			t.Errorf("%q: exit %d, stderr %q", tc.args, code, errOut)
		}
	}
}

func TestOnlyError(t *testing.T) {
	a := ble.Found{Name: "OD111111", Address: "AA:BB:CC:DD:EE:01", RSSI: -80}
	b := ble.Found{Name: "OD222222", Address: "AA:BB:CC:DD:EE:02", RSSI: -50}
	if err := onlyError(ble.ErrNotFound); !errors.Is(err, errNotFound) {
		t.Errorf("no display: %v", err)
	}
	err := onlyError(&ble.SeveralError{Found: []ble.Found{b, a}})
	var ue *usageError
	if !errors.As(err, &ue) || !strings.Contains(ue.hint, "-d") {
		t.Fatalf("several displays: %v", err)
	}
	i, j := strings.Index(err.Error(), b.Name), strings.Index(err.Error(), a.Name)
	outOfOrder := i < 0 || j < i || !strings.Contains(err.Error(), "-50")
	if outOfOrder {
		t.Errorf("several displays are not listed in order: %v", err)
	}
}

func TestStatusLine(t *testing.T) {
	for _, tc := range []struct {
		text string
		prev int
		want string
	}{
		{"Scanning", 0, "\rScanning"},
		{"Connecting", 8, "\rConnecting"},
		{"Sending", 10, "\rSending   "},
		{"", 7, "\r       \r"},
	} {
		if got := statusLine(tc.text, tc.prev); got != tc.want {
			t.Errorf("statusLine(%q, %d) = %q, want %q", tc.text, tc.prev, got, tc.want)
		}
	}
	if got := sendingText(21600, 48000); got != "Sending 45% (21.6 of 48.0 kB)" {
		t.Errorf("sendingText = %q", got)
	}
	if got := sendingText(0, 0); got != "Sending 0% (0.0 of 0.0 kB)" {
		t.Errorf("sendingText(0, 0) = %q", got)
	}
	ms := time.Millisecond
	if got := doneText(12400*ms, 4000*ms, 49*ms, 4100*ms, 4200*ms); got != "Done in 12.4 s (connect 4.0 s, prepare 49 ms, send 4.1 s, refresh 4.2 s)" {
		t.Errorf("doneText = %q", got)
	}
}

func TestInfoJSONHidesSecrets(t *testing.T) {
	raw, err := os.ReadFile("../../config/testdata/full.input.bin")
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	f := ble.Found{Name: "OD123456", Address: "AA:BB:CC:DD:EE:FF"}
	in := buildInfo(f, payload.FirmwareVersion{Major: 2, Minor: 27, Patch: 1, SHA: "abc"}, true, c)
	js, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	printInfo(&text, in)
	for _, out := range []string{string(js), text.String()} {
		for _, secret := range []string{"000102030405060708090a0b0c0d0e0f", "hunter22", "TestNet"} {
			if strings.Contains(out, secret) {
				t.Errorf("info output holds %q:\n%s", secret, out)
			}
		}
	}
	for _, want := range []string{"Device", "Display", "Power", "Hardware", "Buzzers"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("info text has no %q:\n%s", want, text.String())
		}
	}
}

func TestReadConfigFileRefusesZeroKey(t *testing.T) {
	js, err := os.ReadFile("../../config/testdata/full.export.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	bad := filepath.Join(dir, "bad.json")
	zero := strings.Replace(string(js), "000102030405060708090a0b0c0d0e0f", "0x0102030405060708090a0b0c0d0e0f", 1)
	if zero == string(js) {
		t.Fatal("test key not found in the fixture")
	}
	if err := os.WriteFile(good, js, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte(zero), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfigFile(t.Context(), good); err != nil {
		t.Fatalf("good config: %v", err)
	}
	if _, err := readConfigFile(t.Context(), bad); err == nil {
		t.Fatal("config with a typo in the key accepted")
	} else if !strings.Contains(err.Error(), "encryption_key") {
		t.Fatalf("wrong error: %v", err)
	}
	empty := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(empty, []byte(strings.Replace(string(js), "000102030405060708090a0b0c0d0e0f", "", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readConfigFile(t.Context(), empty); err == nil || !strings.Contains(err.Error(), "all-zero key") {
		t.Fatalf("empty key with encryption on: got %v, want the all-zero key error", err)
	}
}

func TestDecodeImageRejectsHugeSize(t *testing.T) {
	gif := []byte{'G', 'I', 'F', '8', '9', 'a', 0xFF, 0xFF, 0xFF, 0xFF, 0, 0, 0}
	file := filepath.Join(t.TempDir(), "huge.gif")
	if err := os.WriteFile(file, gif, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := decodeImage(t.Context(), file); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("got %v, want the pixel limit error", err)
	}
}

func TestOtherCharDeviceIsNotATerminal(t *testing.T) {
	f, err := os.Open("/dev/zero")
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("/dev/zero counts as a terminal")
	}
}

func TestDevNullIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Skip(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Fatal("the null device counts as a terminal")
	}
}

func TestWarnOpenKey(t *testing.T) {
	var e bytes.Buffer
	stderr = &e
	t.Cleanup(func() { stderr = os.Stderr })
	f := filepath.Join(t.TempDir(), "k.key")
	for _, c := range []struct {
		mode os.FileMode
		warn bool
	}{{0o600, false}, {0o644, true}, {0o640, true}} {
		e.Reset()
		if err := os.WriteFile(f, []byte("x"), c.mode); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(f, c.mode); err != nil {
			t.Fatal(err)
		}
		warnOpenKey(f)
		want := c.warn && runtime.GOOS != "windows"
		if got := e.Len() > 0; got != want || strings.Contains(e.String(), f) {
			t.Errorf("mode %o: warning %q", c.mode, e.String())
		}
	}
}

func TestSharedLinkHint(t *testing.T) {
	t.Cleanup(func() { sharedLink = false })
	err := errors.New("decrypt response 0x0040: replayed or stale counter")
	if h := hint(err); h != "" {
		t.Errorf("own link: hint %q", h)
	}
	sharedLink = true
	if h := hint(err); !strings.Contains(h, "another program") {
		t.Errorf("shared link: hint %q", h)
	}
}

// TestSharedLinkHintNeedsALinkFault checks that a fault of another cause on a
// shared link does not blame another program.
func TestSharedLinkHintNeedsALinkFault(t *testing.T) {
	t.Cleanup(func() { sharedLink = false })
	sharedLink = true
	const other = "another program"
	_, noFolder := os.CreateTemp(filepath.Join(t.TempDir(), "none"), "x")
	for _, err := range []error{noFolder, opendisplay.ErrPanelBusy, opendisplay.ErrNoConfig, opendisplay.ErrUnclaimed, opendisplay.ErrRefreshTimeout,
		errors.New("this display has no buzzer"), errors.New("unexpected end of JSON input")} {
		if h := hint(err); strings.Contains(h, other) {
			t.Errorf("%v: hint %q blames another program", err, h)
		}
	}
	for _, err := range []error{opendisplay.ErrTimeout, opendisplay.ErrDisconnected, opendisplay.ErrSessionLost, opendisplay.ErrIntegrity,
		&protocol.AuthError{Status: protocol.AuthGeneric}, errors.New("waiting for refresh: unexpected reply 00 40"),
		errors.New("pipe END: unexpected frame 00 40"), errors.New("SEC2: fragment 00 55 02 01 out of order")} {
		if h := hint(fmt.Errorf("upload: %w", err)); !strings.Contains(h, other) {
			t.Errorf("%v: hint %q, want another program", err, h)
		}
	}
}

func TestSessionLostHint(t *testing.T) {
	err := fmt.Errorf("%w: the display asks for the key again", opendisplay.ErrSessionLost)
	if h := hint(err); strings.Contains(h, "key file") || !strings.Contains(h, "again") {
		t.Errorf("hint %q, want: run the command again", h)
	}
}

func TestAcceptTimeoutHint(t *testing.T) {
	err := fmt.Errorf("%w: SEC2 refused: the step came out of order or too late; start again", opendisplay.ErrAcceptTimeout)
	if h := hint(err); !strings.Contains(h, "claim") || !strings.Contains(h, "60 s") {
		t.Errorf("hint %q, want: run claim again and hold the button within 60 s", h)
	}
}

func TestHintNamesTheCause(t *testing.T) {
	t.Cleanup(func() { sharedLink = false })
	bt := func(text string) error { return fmt.Errorf("%w: %w", errBluetooth, errors.New(text)) }
	for _, c := range []struct {
		name   string
		shared bool
		err    error
		want   []string
	}{
		{"wrong key 2.x on a shared link", true, fmt.Errorf("open: %w", &protocol.AuthError{Status: protocol.AuthWrongKey}), []string{"key file"}},
		{"wrong key SEC2", false, &opendisplay.Sec2Error{Code: 0x07}, []string{"key file"}},
		{"wrong key SEC2 on a shared link", true, &opendisplay.Sec2Error{Code: 0x07}, []string{"key file"}},
		{"no key on a shared link", true, opendisplay.ErrAuthRequired, []string{"needs its key"}},
		{"stale counter on a shared link", true, errors.New("decrypt response 0x0040: replayed or stale counter 3 (last 4)"), []string{"another program"}},
		{"session lost on a shared link", true, fmt.Errorf("%w: the display asks for the key again", opendisplay.ErrSessionLost), []string{"another program"}},
		{"integrity on a shared link", true, fmt.Errorf("command 0x0040: %w", opendisplay.ErrIntegrity), []string{"another program"}},
		{"link dropped", false, fmt.Errorf("upload: %w", opendisplay.ErrDisconnected), []string{"move closer", "again"}},
		{"wrong device", false, bt("connect X: find the display service: the display does not offer it"), []string{`"opendisplay scan"`}},
		{"connect abort", false, bt("connect X: bluetooth: failed to connect: le-connection-abort-by-local"), []string{"move closer", "button"}},
		{"BlueZ silent", false, bt("connect X: no answer from BlueZ in 20s"), []string{"move closer", "button"}},
	} {
		sharedLink = c.shared
		h := hint(c.err)
		missing := slices.ContainsFunc(c.want, func(w string) bool { return !strings.Contains(h, w) })
		if missing || !plainHint(h) {
			t.Errorf("%s: hint %q, want one line with %q", c.name, h, c.want)
		}
	}
}

func TestBluetoothHintPerCause(t *testing.T) {
	off := []string{`"bluetoothctl power on"`, `"rfkill unblock bluetooth"`}
	service := []string{`"sudo systemctl enable --now bluetooth"`}
	busy := []string{"close other Bluetooth programs", `"sudo systemctl restart bluetooth"`}
	for _, c := range []struct {
		goos, text string
		want       []string
	}{
		{"linux", "scan: Resource Not Ready", off},
		{"linux", "scan: bluetooth adapter is powered off", off},
		{"linux", "connect X: bluetooth: adaptor is not powered", off},
		{"linux", "connect X: bluetooth: failed to connect: le-connection-adapter-not-powered", off},
		{"linux", "enable bluetooth adapter: bluetooth: adapter /org/bluez/hci0 does not exist", []string{`"bluetoothctl list"`}},
		{"linux", "enable bluetooth adapter: could not activate BlueZ adapter: The name org.bluez was not provided by any .service files", service},
		{"linux", "enable bluetooth adapter: could not activate BlueZ adapter: Unit dbus-org.bluez.service not found.", service},
		{"linux", "enable bluetooth adapter: could not activate BlueZ adapter: Could not activate remote peer: activation request failed: unknown unit.", service},
		{"linux", "scan: Operation already in progress", busy},
		{"linux", "scan: scan was stopped unexpectedly", busy},
		{"linux", "connect X: bluetooth: failed to connect: In Progress", busy},
		{"linux", "connect X: bluetooth: failed to connect: le-connection-abort-by-local", []string{"move closer", "button"}},
		{"linux", "subscribe to the display: Notify acquired", []string{"switch Bluetooth off and on"}},
		{"darwin", "enable bluetooth adapter: bluetooth is not authorized for this app", []string{"Privacy and Security"}},
		{"darwin", "scan: Resource Not Ready", []string{"Privacy and Security"}},
		{"darwin", "connect X: find the display service: the display does not offer it", []string{`"opendisplay scan"`}},
		{"windows", "enable bluetooth adapter: The Bluetooth radio was not available", []string{"airplane mode"}},
		{"windows", "connect X: timeout on Connect", []string{"move closer", "button"}},
	} {
		h := bluetoothHint(c.goos, c.text)
		missing := slices.ContainsFunc(c.want, func(w string) bool { return !strings.Contains(h, w) })
		if missing || !plainHint(h) {
			t.Errorf("%s %q: hint %q, want one line with %q", c.goos, c.text, h, c.want)
		}
	}
}

// plainHint is false for a hint of more than one line or with a word that blames the user.
func plainHint(h string) bool {
	return !strings.Contains(h, "\n") && !slices.ContainsFunc([]string{"invalid", "illegal", "incorrect"}, func(w string) bool {
		return strings.Contains(strings.ToLower(h), w)
	})
}

func msdWithBattery(mv int) []byte {
	v := mv / 10
	m := make([]byte, 16)
	m[0], m[1], m[14], m[15] = 0x46, 0x24, byte(v), byte(v>>8)
	return m
}

func TestInfoReadsFreshBattery(t *testing.T) {
	s, fd, _, out, _ := fakeShell(t)
	l, _ := s.open(t.Context())
	l.f.MSD = msdWithBattery(2900)
	fd.msd = msdWithBattery(3300)
	if err := s.run(strings.NewReader("info -json\n")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"battery_mv": 3300`) {
		t.Errorf("info has no fresh 3300 mV:\n%s", out)
	}
	out.Reset()
	fd.msd = nil
	if err := s.run(strings.NewReader("info -json\n")); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "battery_mv") {
		t.Errorf("info shows the old advert value after a failed read:\n%s", out)
	}
}

func TestConfirmAcceptsOnlyYes(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldIn, oldErr := os.Stdin, stderr
	os.Stdin, stderr = r, io.Discard
	t.Cleanup(func() { os.Stdin, stderr = oldIn, oldErr; _, _ = w.Close(), r.Close() })
	for in, want := range map[string]bool{"y\n": true, " YES \n": true, "n\n": false, "\n": false, "ye\n": false, "yes please\n": false} {
		if _, err := w.WriteString(in); err != nil {
			t.Fatal(err)
		}
		if got, err := confirm(t.Context(), "go"); got != want || err != nil {
			t.Errorf("answer %q: %v, %v; want %v", in, got, err, want)
		}
	}
	end := time.AfterFunc(slow*10*time.Second, func() { _, _ = w.WriteString("y\n") })
	defer end.Stop()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if ok, err := confirm(ctx, "go"); ok || !errors.Is(err, context.Canceled) {
			t.Errorf("with an ended context: %v, %v; want context.Canceled", ok, err)
		}
		_, _ = w.WriteString("\n")
	})
}

func TestRunAfterSIGTERMWaitsForTheStopLine(t *testing.T) {
	stdout, stderr = io.Discard, io.Discard
	waits := 0
	waitStopping = func() { waits++ }
	t.Cleanup(func() { stdout, stderr, waitStopping = os.Stdout, os.Stderr, func() {} })
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errTerminated)
	for _, args := range [][]string{{"help"}, nil} {
		if code := run(ctx, args); code != 143 {
			t.Errorf("run %q after SIGTERM: exit %d, want 143", args, code)
		}
	}
	if waits != 2 {
		t.Errorf("%d waits for the stop line, want 2", waits)
	}
}
