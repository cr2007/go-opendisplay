//go:build hardware

// End-to-end tests against a real display. Run with:
//
//	OPENDISPLAY_DEVICE=AA:BB:CC:DD:EE:FF go test -tags hardware -run Hardware -v .
//
// The key comes from OPENDISPLAY_KEY_FILE or the default key path. These
// tests draw on the panel.
package opendisplay_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"getsteep.dev/steep"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/protocol"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

func hwKey(t *testing.T, mac string) []byte {
	k, err := opendisplay.LoadKey(os.Getenv("OPENDISPLAY_KEY_FILE"), mac)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func hwTarget(t *testing.T) string {
	target := os.Getenv("OPENDISPLAY_DEVICE")
	if target == "" {
		t.Skip("set OPENDISPLAY_DEVICE")
	}
	return target
}

// hwDial finds, connects and authenticates. Cleanup closes the link. It
// tries 3 times, because BlueZ scans and service discovery fail at times.
func hwDial(t *testing.T) (*opendisplay.Device, *ble.Conn) {
	target := hwTarget(t)
	var err error
	for try := 1; try <= 3; try++ {
		var d *opendisplay.Device
		var conn *ble.Conn
		if d, conn, err = dialOnce(t, target); err == nil {
			t.Cleanup(func() { d.Close() })
			return d, conn
		}
		t.Logf("dial %d: %v", try, err)
	}
	t.Fatal(err)
	return nil, nil
}

func dialOnce(t *testing.T, target string) (*opendisplay.Device, *ble.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f, err := ble.Find(ctx, target)
	if err != nil {
		return nil, nil, err
	}
	conn, err := ble.Connect(f)
	if err != nil {
		return nil, nil, err
	}
	d, err := opendisplay.Open(conn, hwKey(t, f.Address))
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return d, conn, nil
}

func hwOpen(t *testing.T) (*opendisplay.Device, *config.Config) {
	d, _ := hwDial(t)
	raw, err := d.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	// Serialize may reorder packets, so compare the parsed configs, not bytes.
	back, err := config.Serialize(c)
	if err != nil {
		t.Fatal(err)
	}
	if !sameConfig(t, raw, back) {
		t.Fatalf("config changed in a parse/serialize round trip (%d raw bytes, %d serialized)", len(raw), len(back))
	}
	return d, c
}

// pattern draws 8 vertical bands that alternate black and white, with a
// checkerboard in the top quarter, as 1bpp MSB-first rows.
func pattern(w, h int) []byte {
	stride := (w + 7) / 8
	b := make([]byte, stride*h)
	for y := range h {
		for x := range w {
			black := (x*8/w)%2 == 0
			if y < h/4 {
				black = (x/16+y/16)%2 == 0
			}
			if !black {
				b[y*stride+x/8] |= 0x80 >> (x % 8)
			}
		}
	}
	return b
}

func TestHardwareUploadPipeCompressed(t *testing.T) {
	d, c := hwOpen(t)
	caps, err := c.Capabilities()
	if err != nil {
		t.Fatal(err)
	}
	if caps.ColorScheme != 0 {
		t.Skipf("pattern is 1bpp; device scheme is %v", caps.ColorScheme)
	}
	disp := c.Displays[0]
	data := pattern(int(caps.Width), int(caps.Height))
	start := time.Now()
	err = d.Send(opendisplay.Frame{Data: data, Compressed: imaging.Compress(data), Refresh: protocol.RefreshFull},
		opendisplay.UploadOptions{Pipe: disp.SupportsPipeWrite(), StreamingDecompress: disp.SupportsStreamingDecompression()})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("uploaded %d bytes (%d compressed) and refreshed in %s", len(data), len(imaging.Compress(data)), time.Since(start).Round(time.Millisecond))
}

// cli builds the opendisplay command into a temp dir.
func cli(t *testing.T) string {
	bin := filepath.Join(t.TempDir(), "opendisplay")
	if out, err := exec.Command("go", "build", "-o", bin, "./cmd/opendisplay").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// advertAfter scans until the display advertises, up to t0+limit, and ok
// says if an advert matches. It returns the time since t0, or false if none
// came. Close the link first: a scan reports a connected device at once.
func advertAfter(t *testing.T, t0 time.Time, limit time.Duration, ok func(ble.Found) bool) (time.Duration, bool) {
	target := hwTarget(t)
	ctx, cancel := context.WithDeadline(context.Background(), t0.Add(limit))
	defer cancel()
	var at time.Duration
	err := ble.Scan(ctx, func(f ble.Found) {
		if at == 0 && (strings.EqualFold(f.Address, target) || f.Name == target) && ok(f) {
			at = time.Since(t0)
			cancel()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return at, at != 0
}

// Ctrl-C during the send must exit 130 and print "interrupted". The next
// upload must succeed, so the firmware recovers from the dropped link.
func TestHardwareUploadInterrupt(t *testing.T) {
	target, bin := hwTarget(t), cli(t)
	upload := func() *steep.Harness {
		return steep.NewExecHarness(t, exec.Command(bin, "upload", "-d", target, "testdata/bench/photo.png"), steep.WithTimeout(3*time.Minute))
	}
	h := upload()
	h.Wait("Sending").KeyCtrlC()
	t0 := time.Now()
	if s := h.ExitStatus(); s != 130 {
		t.Fatalf("exit status %d, want 130\n%s", s, h.View())
	}
	h.Assert("interrupted").AssertNot("Done in")
	t.Logf("exited %s after Ctrl-C", time.Since(t0).Round(time.Millisecond))

	h = upload()
	if s := h.ExitStatus(); s != 0 {
		t.Fatalf("upload after the interrupt: exit status %d\n%s", s, h.View())
	}
	h.Assert("Done in")
	t.Logf("second upload: %s", strings.TrimSpace(h.View()))
}

// The firmware saves the bytes as they are, reloads them and clears the
// session (communication.cpp:555-603, 204-213; config_parser.cpp:151-200).
// So identical bytes give the same config, and the next command must
// authenticate again.
func TestHardwareWriteConfig(t *testing.T) {
	target := hwTarget(t)
	d, _ := hwDial(t)
	raw, err := d.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.WriteConfig(raw); err != nil {
		t.Fatal(err)
	}
	d.Close()
	readBack := func() []byte {
		d, _ := hwDial(t)
		defer d.Close()
		b, err := d.ReadConfig()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if got := readBack(); !bytes.Equal(got, raw) {
		t.Fatalf("config changed after a write of identical bytes (%d bytes, now %d)", len(raw), len(got))
	}

	// The CLI reads the JSON from a pipe, so the key never reaches the disk.
	c, err := config.Parse(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	js, err := config.ExportJSON(c)
	if err != nil {
		t.Fatal(err)
	}
	bin := cli(t)
	writeConfig := func(args ...string) *steep.Harness {
		if runtime.GOOS == "windows" { // no /dev/fd and no ExtraFiles: a file in the test folder, which Go removes
			f := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(f, js, 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bin, append(append([]string{"write-config", "-d", target}, args...), f)...)
			return steep.NewExecHarness(t, cmd, steep.WithTimeout(time.Minute))
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		go func() { w.Write(js); w.Close() }()
		cmd := exec.Command(bin, append(append([]string{"write-config", "-d", target}, args...), "/dev/fd/3")...)
		cmd.ExtraFiles = []*os.File{r}
		h := steep.NewExecHarness(t, cmd, steep.WithTimeout(time.Minute))
		r.Close()
		return h
	}
	t.Log("identical bytes: ok")
	h := writeConfig()
	h.Wait("[y/N]").Type("n").Key("enter")
	if s := h.ExitStatus(); s != 1 {
		t.Fatalf("answer n: exit status %d, want 1\n%s", s, h.View())
	}
	h.Assert("not confirmed, nothing written")
	t.Log("prompt, answer n: ok")

	// -y writes what readConfigFile makes of the JSON: the same packets, but
	// Serialize zeroes the length field and sorts the packets. The firmware
	// skips bytes 0-1 and takes packets in any order (config_parser.cpp:367-376),
	// so require the same parsed config, then put back the exact device bytes.
	imp, err := config.ImportJSON(js)
	if err != nil {
		t.Fatal(err)
	}
	back, err := config.Serialize(imp)
	if err != nil {
		t.Fatal(err)
	}
	if !sameConfig(t, raw, back) {
		t.Fatal("the JSON round trip changes the config, so -y is not tested")
	}
	h = writeConfig("-y")
	if s := h.ExitStatus(); s != 0 {
		t.Fatalf("-y: exit status %d\n%s", s, h.View())
	}
	h.AssertNot("[y/N]").Assert("Config written")
	t.Log("-y: written without a prompt")
	if got := readBack(); !bytes.Equal(got, back) {
		t.Fatalf("write-config -y stored %d bytes, want the %d bytes it sent", len(got), len(back))
	}
	d, _ = hwDial(t)
	if err := d.WriteConfig(raw); err != nil {
		t.Fatalf("restore the device bytes: %v", err)
	}
	d.Close()
	if got := readBack(); !bytes.Equal(got, raw) {
		t.Fatalf("restore: config is %d bytes, want the original %d", len(got), len(raw))
	}
}

// sameConfig reports whether two raw configs parse to the same JSON.
func sameConfig(t *testing.T, a, b []byte) bool {
	stamp := regexp.MustCompile(`"exported_at": "[^"]*"`)
	var js [2][]byte
	for i, raw := range [][]byte{a, b} {
		c, err := config.Parse(raw, true)
		if err != nil {
			t.Fatal(err)
		}
		if js[i], err = config.ExportJSON(c); err != nil {
			t.Fatal(err)
		}
	}
	return bytes.Equal(stamp.ReplaceAll(js[0], nil), stamp.ReplaceAll(js[1], nil))
}

// Reboot resets the device (communication.cpp:835-838). A reset sets the
// advertised reboot flag (main.cpp:264), and a connect clears it
// (main.cpp:614), so an advert with the flag comes from after the reset.
func TestHardwareReboot(t *testing.T) {
	d, _ := hwDial(t)
	t0 := time.Now()
	if err := d.Reboot(); err != nil {
		t.Fatal(err)
	}
	d.Close()
	t.Logf("link closed %s after Reboot", time.Since(t0).Round(time.Millisecond))
	at, ok := advertAfter(t, t0, time.Minute, func(f ble.Found) bool {
		a, err := advert.Parse(f.MSD)
		return err == nil && a.RebootFlag
	})
	if !ok {
		t.Fatal("no advert with the reboot flag within 60 s of Reboot")
	}
	t.Logf("advertises again, with the reboot flag, %s after Reboot", at.Round(time.Millisecond))
}

// The display ends the link on a Reboot. The BlueZ watch in package ble
// closes the Conn, so a read returns ErrDisconnected at once, not after the
// 5 s reply timeout. A Reboot on the dropped link now fails, because nothing
// is sent.
func TestHardwareDropDetected(t *testing.T) {
	d, conn := hwDial(t)
	if err := d.Reboot(); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	var err error
	for err == nil && time.Since(t0) < 3*time.Second {
		_, err = d.FirmwareVersion() // it can answer before the reset
	}
	took := time.Since(t0)
	if !errors.Is(err, opendisplay.ErrDisconnected) || took > 3*time.Second {
		t.Fatalf("read after Reboot: %v after %s, want ErrDisconnected within 3 s", err, took.Round(time.Millisecond))
	}
	if !conn.Closed() {
		t.Fatal("the Conn is not closed")
	}
	t.Logf("read returned ErrDisconnected %s after Reboot", took.Round(time.Millisecond))
	if err := d.Reboot(); !errors.Is(err, opendisplay.ErrDisconnected) {
		t.Fatalf("Reboot on the dropped link: %v, want ErrDisconnected", err)
	}
}

// One shell runs several commands on one link. The raw reboot ends the link
// without the shell knowing, so the next command reconnects with one line.
// A planned reboot reconnects with no line. The log gives each line's time.
func TestHardwareShell(t *testing.T) {
	target, bin := hwTarget(t), cli(t)
	cmd := exec.Command(bin, "shell", "-d", target)
	inW, err := cmd.StdinPipe() // Wait does not wait for a copy goroutine
	if err != nil {
		t.Fatal(err)
	}
	uploaded := make(chan struct{})
	go func() {
		io.WriteString(inW, "buzz\ninfo\nupload testdata/bench/photo.png\n")
		<-uploaded // the shell reads ahead, so the raw reboot waits for the upload
		io.WriteString(inW, "raw -cmd 000f -wait 0\n")
		time.Sleep(3 * time.Second) // let the drop land before the next command
		io.WriteString(inW, "buzz\nreboot\nbuzz\n")
		inW.Close()
	}()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = w, w
	t0 := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	var out strings.Builder
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		t.Logf("%6.2f s  %s", time.Since(t0).Seconds(), sc.Text())
		out.WriteString(sc.Text() + "\n")
		if strings.HasPrefix(sc.Text(), "Done in") {
			close(uploaded)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("shell: %v", err)
	}
	if n := strings.Count(out.String(), "Link lost. Reconnecting."); n != 1 {
		t.Fatalf("%d reconnect lines, want 1 (after the raw reboot only)", n)
	}
	for _, want := range []string{"Buzzer 0 plays", "Firmware", "Done in", "Reboot sent."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output has no %q", want)
		}
	}
	if n := strings.Count(out.String(), "Buzzer 0 plays"); n != 3 {
		t.Errorf("%d buzzes, want 3", n)
	}
}

// On a terminal: Ctrl-C at the prompt drops the typed text, Ctrl-C during an
// upload stops it and returns to the prompt, the next command reconnects
// with no "Link lost" line, and Ctrl-D exits 0.
func TestHardwareShellTerminal(t *testing.T) {
	target, bin := hwTarget(t), cli(t)
	h := steep.NewExecHarness(t, exec.Command(bin, "shell", "-d", target), steep.WithTimeout(3*time.Minute))
	h.Wait("> ").Type("buz").KeyCtrlC()
	// A person types after the new prompt. Text typed in the same millisecond
	// as Ctrl-C can reach the shell before the signal does.
	for end := time.Now().Add(5 * time.Second); strings.Count(h.View(), "> ") < 2; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("no new prompt after Ctrl-C\n%s", h.View())
		}
	}
	h.Type("buzz").Key("enter").Wait("Buzzer 0 plays")
	h.AssertNot("unknown command")
	h.Type("upload testdata/bench/photo.png").Key("enter").Wait("Sending").KeyCtrlC().Wait("interrupted")
	h.Type("info").Key("enter").Wait("Firmware").AssertNot("Link lost").AssertNot("Done in")
	h.KeyCtrlD()
	if s := h.ExitStatus(); s != 0 {
		t.Fatalf("exit status %d after Ctrl-D\n%s", s, h.View())
	}
}

// DeepSleep(60): the firmware floor for a host override is 60 s
// (device_control.cpp:1005-1009). It refuses when power_mode is not battery
// or deep_sleep_time_seconds is 0 (device_control.cpp:1010-1021). It stops
// advertising and sleeps for the override (main.cpp:1243-1250).
func TestHardwareDeepSleep(t *testing.T) {
	d, _ := hwDial(t)
	raw, err := d.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Parse(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Power
	t0 := time.Now()
	err = d.DeepSleep(60)
	if p.PowerMode != 1 || p.DeepSleepTimeSeconds == 0 {
		want := "deep sleep is disabled in the config"
		if p.PowerMode != 1 {
			want = "device is mains powered and refuses to sleep"
		}
		if err == nil || err.Error() != want {
			t.Fatalf("DeepSleep: err %v, want %q", err, want)
		}
		t.Logf("refused (power_mode %d, deep_sleep_time_seconds %d): %v", p.PowerMode, p.DeepSleepTimeSeconds, err)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	t.Logf("link closed %s after DeepSleep(60)", time.Since(t0).Round(time.Millisecond))
	at, ok := advertAfter(t, t0, 120*time.Second, func(ble.Found) bool { return true })
	if !ok {
		t.Fatal("the display did not advertise within 120 s")
	}
	if at < 55*time.Second {
		t.Fatalf("the display advertised %s after DeepSleep(60), want at least 55 s", at.Round(time.Millisecond))
	}
	t.Logf("silent, then advertises again %s after DeepSleep(60)", at.Round(time.Millisecond))
}
