package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	opendisplay "github.com/cr2007/go-opendisplay"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/imaging"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// cliOn gives a function that makes a process of the real CLI on the fake
// BlueZ s, with an empty home and runtime folder.
func cliOn(t *testing.T, s *bluezsim.Sim) func(args ...string) *exec.Cmd {
	t.Helper()
	dir, err := os.MkdirTemp("", "od")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return func(args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], args...)
		cmd.Env = []string{"OD_CLI=1", "DBUS_SYSTEM_BUS_ADDRESS=" + s.Bus, "XDG_RUNTIME_DIR=" + dir, "HOME=" + dir,
			"PATH=" + os.Getenv("PATH"), "GOCOVERDIR=" + os.Getenv("GOCOVERDIR")}
		return cmd
	}
}

// begin starts cmd. The function it gives waits for the end, for 30 s at most
// or longer on a slow CPU, and gives the exit code and the output.
func begin(t *testing.T, cmd *exec.Cmd) func() (code int, out string) {
	t.Helper()
	var b bytes.Buffer
	cmd.Stdout, cmd.Stderr = &b, &b
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := time.AfterFunc(slow*30*time.Second, func() { _ = cmd.Process.Signal(syscall.SIGQUIT) })
	return func() (int, string) {
		defer stop.Stop()
		_ = cmd.Wait()
		return cmd.ProcessState.ExitCode(), b.String()
	}
}

func output(t *testing.T, cmd *exec.Cmd) (code int, out string) {
	t.Helper()
	return begin(t, cmd)()
}

func TestFindForgetsASharedLink(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Cleanup(func() { sharedLink = false; freeDeviceLock() })
	sharedLink = true
	if _, err := (&devFlags{}).find(t.Context()); err == nil || sharedLink {
		t.Errorf("error %v, shared link %v; want an error and no hint for the old link", err, sharedLink)
	}
}

func TestCLIOnBlueZ(t *testing.T) {
	if testing.Short() {
		t.Skip("scans for 5 s")
	}
	t.Parallel()
	s := bluezsim.Start(t, partialConfig())
	cli := cliOn(t, s)
	a, b := stripes(t, mono, "a.png"), boxPNG(t, t.TempDir(), 1, mono)
	state := filepath.Join(t.TempDir(), "state")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"scan", "-t", fmt.Sprint(slow, "s")}, bluezsim.Name},
		{[]string{"buzz"}, "Buzzer 0 plays"},
		{[]string{"info", "-d", bluezsim.Name}, "800 x 480"},
		{[]string{"upload", "-d", bluezsim.Address, "-state", state, a}, "Done in"},
		{[]string{"upload", "-d", bluezsim.Address, "-state", state, a}, "No pixel changed"},
		{[]string{"upload", "-d", bluezsim.Address, "-state", state, "-verify", a}, "No pixel changed"},
		{[]string{"upload", "-d", bluezsim.Address, b}, "Done in"},
		{[]string{"upload", "-d", bluezsim.Address, "-state", state, "-verify", a}, "Done in"},
	} {
		code, out := output(t, cli(c.args...))
		if code != 0 || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, want 0 and %q\n%s", c.args, code, c.want, out)
		}
	}
	full, checks := 0, 0
	for _, u := range s.Display.Uploads() {
		if u.Shown && u.Partial {
			checks++
		} else if u.Shown {
			full++
		}
	}
	if full != 3 || checks != 1 {
		t.Errorf("%d full frames and %d checks shown, want 3 and 1", full, checks)
	}
}

// partialConfig gives a mono display with pipe write and partial refresh.
func partialConfig() *config.Config {
	c := mono.config()
	c.Displays[0].TransmissionModes = config.TransmissionPipeWrite | config.TransmissionStreamingDecompression
	c.Displays[0].PartialUpdateSupport = uint8(imaging.PartialRegions)
	return c
}

func TestAnUnchangedPictureGoesOutAfterAVolumeWrite(t *testing.T) {
	t.Parallel()
	for _, shell := range []bool{false, true} {
		t.Run(fmt.Sprintf("one connection %v", shell), func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, partialConfig())
			cli := cliOn(t, s)
			up := "upload -state " + filepath.Join(t.TempDir(), "state") + " " + stripes(t, mono, "a.png")
			lines, text := []string{up, "volume -set 10", up}, ""
			if shell {
				cmd := cli("shell", "-d", bluezsim.Address)
				cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
				_, text = output(t, cmd)
			} else {
				for _, line := range lines {
					name, rest, _ := strings.Cut(line, " ")
					_, out := output(t, cli(append([]string{name, "-d", bluezsim.Address}, strings.Fields(rest)...)...))
					text += out
				}
			}
			if n := strings.Count(text, "Done in"); n != 2 {
				t.Errorf("%d full frames, want 2: a save can bring the boot screen\n%s", n, text)
			}
		})
	}
}

func TestUploadReadsTheStateAfterTheConnect(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, partialConfig())
	cli, state := cliOn(t, s), filepath.Join(t.TempDir(), "state")
	a, b := stripes(t, mono, "a.png"), boxPNG(t, t.TempDir(), 1, mono)
	upload := func(file string) *exec.Cmd { return cli("upload", "-d", bluezsim.Address, "-state", state, file) }
	if code, out := output(t, upload(a)); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	slowImage := upload("-")
	in, err := slowImage.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	end := begin(t, slowImage)
	time.Sleep(slow * 200 * time.Millisecond)
	if code, out := output(t, upload(b)); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	png, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = in.Write(png)
	_ = in.Close()
	if code, out := end(); code != 0 || strings.Contains(out, "No pixel changed") {
		t.Fatalf("exit %d: the panel keeps the image of the other upload\n%s", code, out)
	}
}

func TestUploadAfterARestartDuringTheConnect(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		removed bool
		flags   []string
		want    string
	}{
		{"BlueZ removed the device, so the connect scans again", true, nil, "Done in"},
		{"no second scan, with -verify", false, []string{"-verify"}, "Done in"},
		{"no second scan: the known limit of ADR 7 item 11", false, nil, "No pixel changed since the last upload"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, partialConfig())
			cli, state, a := cliOn(t, s), filepath.Join(t.TempDir(), "state"), stripes(t, mono, "a.png")
			upload := append(append([]string{"upload", "-d", bluezsim.Address, "-state", state}, c.flags...), a)
			if code, out := output(t, cli(upload...)); code != 0 {
				t.Fatalf("exit %d\n%s", code, out)
			}
			var once sync.Once
			s.Hook(func(_ uint32, method string) (err *dbus.Error) {
				if method == "Connect" {
					once.Do(func() {
						s.Reboot()
						if c.removed {
							s.Remove()
							err = dbus.NewError("org.bluez.Error.Failed", []any{"br-connection-canceled"})
						}
					})
				}
				return err
			})
			if code, out := output(t, cli(upload...)); code != 0 || !strings.Contains(out, c.want) {
				t.Errorf("exit %d, want 0 and %q\n%s", code, c.want, out)
			}
		})
	}
}

func TestClaimKeepsAnExistingKeyFile(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	var connects atomic.Int32
	s.Log(func(_ uint32, what string) {
		if what == "connect" {
			connects.Add(1)
		}
	})
	cli, file := cliOn(t, s), filepath.Join(t.TempDir(), "display.key")
	key := strings.Repeat("0a", 16) + "\n"
	if err := os.WriteFile(file, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	flagged, env := cli("claim", "-code", "-d", bluezsim.Address, "-key-file", file), cli("claim", "-code", "-d", bluezsim.Address)
	env.Env = append(env.Env, "OPENDISPLAY_KEY_FILE="+file)
	for _, cmd := range []*exec.Cmd{flagged, env} {
		code, out := output(t, cmd)
		wrongRefusal := code != 2 || !strings.Contains(out, "can hold the key of another display") || !strings.Contains(out, "OPENDISPLAY_KEY_FILE")
		if wrongRefusal {
			t.Errorf("exit %d, want 2 and the reason\n%s", code, out)
		}
	}
	b, err := os.ReadFile(file)
	touched := err != nil || string(b) != key || connects.Load() != 0
	if touched {
		t.Errorf("the key file changed (%v), or %d connects, want 0", err, connects.Load())
	}
}

// claimOn runs claim on a display in claim mode that refuses CONFIRM with
// refuse (0 accepts), and types the code that it shows. It gives the sim, the
// exit code, the output and the key in the key file, or nil.
func claimOn(t *testing.T, refuse byte) (*bluezsim.Sim, int, string, []byte) {
	t.Helper()
	s := bluezsim.Start(t, mono.config())
	s.Display.ClaimMode(refuse)
	file := filepath.Join(t.TempDir(), "display.key")
	code, out := claimWith(t, s, file, func() {})
	key, _ := opendisplay.LoadKey(file, "")
	return s, code, out, key
}

// claimWith runs claim with the key file on s, and calls atCode when the
// display shows its code. Then it types the code.
func claimWith(t *testing.T, s *bluezsim.Sim, file string, atCode func()) (code int, out string) {
	t.Helper()
	cmd := cliOn(t, s)("claim", "-code", "-d", bluezsim.Address, "-key-file", file)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	end := begin(t, cmd)
	for deadline := time.Now().Add(slow * 10 * time.Second); s.Display.ClaimCode() == "" && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	atCode()
	_, _ = io.WriteString(in, s.Display.ClaimCode()+"\n")
	_ = in.Close()
	return end()
}

func TestClaimSavesTheKeyOfTheDisplay(t *testing.T) {
	t.Parallel()
	s, code, out, key := claimOn(t, 0)
	claimed := code == 0 && key != nil && strings.Contains(out, "Claimed.") && !strings.Contains(out, "Type the")
	if !claimed {
		t.Fatalf("exit %d, key saved %v; want 0, Claimed. with no question, and a key\n%s", code, key != nil, out)
	}
	d, err := opendisplay.Open(s.Display.Connect(), key)
	if err != nil || !d.Encrypted() {
		t.Fatalf("the saved key does not open the claimed display: %v", err)
	}
	_ = d.Close()
}

func TestClaimRefusedConfirmKeepsTheSavedKey(t *testing.T) {
	t.Parallel()
	_, code, out, key := claimOn(t, 0x02)
	refusedAfterSave := code == 1 && key != nil && strings.Contains(out, "too late") && !strings.Contains(out, "Claimed.") && !strings.Contains(out, "not known")
	if !refusedAfterSave {
		t.Fatalf("exit %d, key saved %v; want 1, the refusal and a key\n%s", code, key != nil, out)
	}
}

func TestRefusedClaimSaysHowToClaimAgain(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	s.Display.ClaimMode(0x02)
	file := filepath.Join(t.TempDir(), "display.key")
	_, out := claimWith(t, s, file, func() {})
	saysWhatToDo := strings.Contains(out, "The key is saved in "+file) && strings.Contains(out, "To claim again, name a new key file")
	if !saysWhatToDo {
		t.Errorf("a refused claim leaves its key file, and the next claim refuses that file; the text does not say so\n%s", out)
	}
}

func TestClaimKeepsAKeyFileThatComesLater(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	s.Display.ClaimMode(0)
	file, other := filepath.Join(t.TempDir(), "display.key"), bytes.Repeat([]byte{7}, 16)
	code, out := claimWith(t, s, file, func() {
		if err := opendisplay.SaveKey(file, other); err != nil {
			t.Error(err)
		}
	})
	key, err := opendisplay.LoadKey(file, "")
	if err != nil || !bytes.Equal(key, other) {
		t.Errorf("the claim replaced a key that came after its first check (%v)", err)
	}
	refused := code == 2 && strings.Contains(out, "can hold the key of another display")
	if !refused {
		t.Errorf("exit %d, want 2 and the reason\n%s", code, out)
	}
	if _, err := opendisplay.Open(s.Display.Connect(), other); !errors.Is(err, opendisplay.ErrUnclaimed) {
		t.Errorf("open gave %v, want a display that is not claimed", err)
	}
}

// stopAndDrop makes the first write that on accepts send sig to the CLI. The
// link then drops, so that the write gets no reply.
func stopAndDrop(s *bluezsim.Sim, sig syscall.Signal, on func() bool) {
	var once sync.Once
	s.Hook(func(who uint32, method string) *dbus.Error {
		if method == "WriteValue" && on() {
			once.Do(func() {
				_ = syscall.Kill(int(who), sig)
				time.Sleep(slow * 200 * time.Millisecond)
				s.Remove()
			})
		}
		return nil
	})
}

func TestStopInAClaimNamesTheKeyFile(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{0, syscall.SIGINT, syscall.SIGTERM} {
		s := bluezsim.Start(t, mono.config())
		s.Display.ClaimMode(0)
		file := filepath.Join(t.TempDir(), "display.key")
		_, out := claimWith(t, s, file, func() { stopAndDrop(s, sig, func() bool { return exists(file) }) })
		for _, want := range []string{"not known", "The key is saved in " + file, `run "opendisplay info"`} {
			if !strings.Contains(out, want) {
				t.Errorf("signal %d: no %q\n%s", sig, want, out)
			}
		}
	}
}

func TestStopInARotationNamesTheStagedKey(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		s, key := bluezsim.Start(t, mono.config()), bytes.Repeat([]byte{7}, 16)
		file := filepath.Join(t.TempDir(), "display.key")
		if err := errors.Join(s.Display.SetKey(key), opendisplay.SaveKey(file, key)); err != nil {
			t.Fatal(err)
		}
		stopAndDrop(s, sig, func() bool { return exists(file + ".new") })
		_, out := output(t, cliOn(t, s)("rotate-key", "-d", bluezsim.Address, "-key-file", file))
		if !strings.Contains(out, "the new key is kept as the key file with .new added") {
			t.Errorf("signal %d: the text does not name the staged key\n%s", sig, out)
		}
	}
}

type event struct {
	who  uint32
	what string
}

type proc struct {
	cmd    *exec.Cmd
	name   string
	out    bytes.Buffer
	killed bool
	done   chan struct{}
}

var clean = []string{"Buzzer 0 plays", "holds the device lock", "serve closed the link", "serve stopped"}

// randomRun does n random steps: each one starts a serve or a buzz, or stops a
// call by Ctrl-C or kill. It gives the BlueZ events and the processes.
func randomRun(t *testing.T, seed uint64, n int) ([]event, []*proc) {
	r := rand.New(rand.NewPCG(seed, 1))
	s := bluezsim.Start(t, mono.config())
	cli := cliOn(t, s)
	var mu sync.Mutex
	var events []event
	note := func(p *proc, what string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event{uint32(p.cmd.Process.Pid), what})
	}
	s.Log(func(who uint32, what string) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, event{who, what})
	})
	s.Hook(func(uint32, string) *dbus.Error {
		mu.Lock()
		d := time.Duration(r.IntN(10)) * time.Millisecond
		mu.Unlock()
		time.Sleep(d)
		return nil
	})
	pick := func(k int) int { mu.Lock(); defer mu.Unlock(); return r.IntN(k) }
	var all []*proc
	start := func(name string) *proc {
		p := &proc{cmd: cli(name, "-d", bluezsim.Address), name: name, done: make(chan struct{})}
		p.cmd.Stdout, p.cmd.Stderr = &p.out, &p.out
		mu.Lock()
		err := p.cmd.Start()
		if err == nil {
			events = append(events, event{uint32(p.cmd.Process.Pid), "start"})
		}
		mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = p.cmd.Wait(); note(p, "exit"); close(p.done) }()
		all = append(all, p)
		return p
	}
	for range n {
		time.Sleep(time.Duration(pick(40)) * time.Millisecond)
		switch k := pick(10); {
		case k < 2:
			start("serve")
		case k < 7 || len(all) == 0:
			start("buzz")
		default:
			p := all[pick(len(all))]
			p.killed = true
			sig := []os.Signal{os.Interrupt, os.Kill}[pick(2)]
			note(p, sig.String())
			_ = p.cmd.Process.Signal(sig)
		}
	}
	for _, name := range []string{"buzz", "serve"} {
		for _, p := range all {
			if p.name != name {
				continue
			}
			if name == "serve" {
				note(p, os.Interrupt.String())
				_ = p.cmd.Process.Signal(os.Interrupt)
			}
			select {
			case <-p.done:
			case <-time.After(slow * 60 * time.Second):
				_ = p.cmd.Process.Signal(syscall.SIGQUIT)
				<-p.done
				t.Errorf("seed %d: %s did not end\n%s", seed, name, p.out.String())
			}
		}
	}
	mu.Lock()
	events = slices.Clip(events)
	run := events
	mu.Unlock()
	if code, out := output(t, cli("buzz", "-d", bluezsim.Address)); code != 0 {
		t.Errorf("seed %d: a call after the run: exit %d\n%s", seed, code, out)
	}
	return run, all
}

// checkAlone fails when two processes are between on and off at once. A kill
// or the end of a process is also off. A scan that starts after a Ctrl-C does
// not count: it ends with its process.
func checkAlone(t *testing.T, events []event, on, off string) {
	t.Helper()
	in, dead, stopped := map[uint32]bool{}, map[uint32]bool{}, map[uint32]bool{}
	for i, e := range events {
		if dead[e.who] {
			continue
		}
		switch e.what {
		case "killed":
			dead[e.who] = true
			delete(in, e.who)
		case "interrupt":
			stopped[e.who] = true
		case on:
			in[e.who] = on != "scan" || !stopped[e.who]
			if !in[e.who] {
				delete(in, e.who)
			}
		case off, "gone":
			delete(in, e.who)
		}
		if len(in) > 1 {
			t.Fatalf("event %d: two processes are past %q: %v\n%v", i, on, in, events)
		}
	}
}

// twoUsers gives events with one notify moved to before the unnotify of another
// process, so that two processes use the display. It is nil when none fits.
func twoUsers(events []event) []event {
	for i, off := range events {
		for j := i + 1; off.what == "unnotify" && j < len(events); j++ {
			if on := events[j]; on.what == "notify" && on.who != off.who {
				return slices.Insert(slices.Delete(slices.Clone(events), j, j+1), i, on)
			}
		}
	}
	return nil
}

// writeTrace writes the events of a run as the TLA+ module TraceData, for
// spec/tla/LinkTrace.tla. A call of a process can arrive after its kill: it is left out.
func writeTrace(t *testing.T, file string, events []event, all []*proc) {
	t.Helper()
	names, sets, dead := map[uint32]string{}, map[string][]string{}, map[uint32]bool{}
	for i, p := range all {
		n := fmt.Sprintf("%q", fmt.Sprint(p.name[0:1], i))
		names[uint32(p.cmd.Process.Pid)], sets[p.name] = n, append(sets[p.name], n)
	}
	var seq []string
	for _, e := range events {
		late := dead[e.who] && e.what != "exit"
		dead[e.who] = dead[e.who] || e.what == "killed"
		if n := names[e.who]; n != "" && !late {
			seq = append(seq, fmt.Sprintf("[who |-> %s, what |-> %q]", n, e.what))
		}
	}
	text := fmt.Sprintf("---- MODULE TraceData ----\nEXTENDS Sequences\nTraceServers == {%s}\nTraceClients == {%s}\nTrace == <<\n%s\n>>\n====\n",
		strings.Join(sets["serve"], ", "), strings.Join(sets["buzz"], ", "), strings.Join(seq, ",\n"))
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestManyProcessesShareTheDisplay(t *testing.T) {
	t.Parallel()
	seeds, n := 4, 25
	if testing.Short() {
		seeds = 1
	}
	if s, err := strconv.Atoi(os.Getenv("OD_SEEDS")); err == nil {
		seeds = s
	}
	for seed := range seeds {
		events, all := randomRun(t, uint64(seed), n)
		checkAlone(t, events, "scan", "unscan")
		checkAlone(t, events, "notify", "unnotify")
		if dir := os.Getenv("OD_TRACE"); dir != "" {
			writeTrace(t, filepath.Join(dir, fmt.Sprintf("good%d.tla", seed)), events, all)
			if bad := twoUsers(events); bad != nil {
				writeTrace(t, filepath.Join(dir, fmt.Sprintf("bad%d.tla", seed)), bad, all)
			}
		}
		for _, p := range all {
			out := p.out.String()
			unclearBuzz := p.name == "buzz" && !p.killed && !slices.ContainsFunc(clean, func(c string) bool { return strings.Contains(out, c) })
			if unclearBuzz {
				t.Errorf("seed %d: buzz ended with exit %d and the unclear text %q", seed, p.cmd.ProcessState.ExitCode(), out)
			}
		}
	}
}

func TestConfigBackupAndWriteOnBlueZ(t *testing.T) {
	if testing.Short() {
		t.Skip("scans for some seconds")
	}
	t.Parallel()
	c := partialConfig()
	c.LengthPrefixed = []config.LengthPrefixedPacket{{Type: config.PacketDisplayPanel, Body: []byte{1, 2, 3}}}
	s := bluezsim.Start(t, c)
	cli, dir := cliOn(t, s), t.TempDir()
	backup, before3x := filepath.Join(dir, "backup.json"), filepath.Join(dir, "2x.json")
	js, err := config.ExportJSON(partialConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(before3x, js, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"backup-config", backup}, 0, "it holds the key"},
		{[]string{"backup-config", backup}, 2, "never replaces a file"},
		{[]string{"write-config", "-y", before3x}, 2, "0xb1"},
		{[]string{"write-config", "-y", "-keep", "-discard", before3x}, 2, "not both"},
		{[]string{"write-config", "-y", "-keep", before3x}, 0, "Config written"},
		{[]string{"write-config", "-y", backup}, 0, "Config written"},
		{[]string{"write-config", "-y", "-discard", before3x}, 0, "Config written"},
		{[]string{"write-config", "-y", before3x}, 0, "Config written"},
	} {
		code, out := output(t, cli(append(c.args[:1:1], append([]string{"-d", bluezsim.Address}, c.args[1:]...)...)...))
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, want %d and %q\n%s", c.args, code, c.code, c.want, out)
		}
	}
}

func TestCtrlCInTheButtonWaitTellsTheKeyState(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, mono.config())
	s.Display.ClaimMode(0x10)
	file := filepath.Join(t.TempDir(), "display.key")
	var confirms atomic.Int32
	code, out := claimWith(t, s, file, func() {
		s.Hook(func(who uint32, method string) *dbus.Error {
			confirm := method == "WriteValue" && exists(file)
			if confirm && confirms.Add(1) == 2 {
				time.AfterFunc(slow*300*time.Millisecond, func() { _ = syscall.Kill(int(who), syscall.SIGINT) })
			}
			return nil
		})
	})
	for _, want := range []string{"stays unclaimed", "not in use", file, "claim again"} {
		if code != 130 || !strings.Contains(out, want) {
			t.Fatalf("exit %d, no %q; want 130 and the state of the key file\n%s", code, want, out)
		}
	}
}
