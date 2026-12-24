//go:build linux

package main

import (
	"encoding/json"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/bluezsim"
)

// TestMain runs the test binary as odbench when OD_BENCH_CLI is set.
func TestMain(m *testing.M) {
	if os.Getenv("OD_BENCH_CLI") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// e2e runs `odbench e2e` against s and gives its exit code and JSON line.
func e2e(t *testing.T, s *bluezsim.Sim, target string, args ...string) (int, map[string]any) {
	t.Helper()
	dir := t.TempDir()
	img := filepath.Join(dir, "a.png")
	f, err := os.Create(img)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewGray(image.Rect(0, 0, 800, 480))); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], append([]string{"e2e", "-image", img}, args...)...)
	cmd.Env = []string{"OD_BENCH_CLI=1", "DBUS_SYSTEM_BUS_ADDRESS=" + s.Bus, "HOME=" + dir,
		"OPENDISPLAY_DEVICE=" + target, "GOCOVERDIR=" + os.Getenv("GOCOVERDIR")}
	out, _ := cmd.Output()
	var line map[string]any
	if err := json.Unmarshal(out, &line); err != nil {
		t.Fatalf("not one JSON line: %v\n%s", err, out)
	}
	return cmd.ProcessState.ExitCode(), line
}

func display() *config.Config {
	return &config.Config{
		System: &config.SystemConfig{}, Manufacturer: &config.ManufacturerData{}, Power: &config.PowerOption{PowerMode: 1},
		Displays: []config.DisplayConfig{{PixelWidth: 800, PixelHeight: 480}},
	}
}

func TestE2ELine(t *testing.T) {
	t.Parallel()
	s := bluezsim.Start(t, display())
	code, l := e2e(t, s, bluezsim.Address, "-run", "3", "-version", "A")
	if code != 0 || l["error"] != nil {
		t.Fatalf("exit %d: %v", code, l)
	}
	sum := 0.0
	for _, k := range []string{"find", "open", "prepare", "upload", "refresh", "close"} {
		v, ok := l[k].(float64)
		if !ok {
			t.Fatalf("no phase %q: %v", k, l)
		}
		sum += v
	}
	total, _ := l["total"].(float64)
	if d := total - sum; d < -0.01 || d > 5 {
		t.Errorf("total %v, sum of phases %v", total, sum)
	}
	start, _ := l["start"].(string)
	_, err := time.Parse(time.RFC3339Nano, start)
	wrongLabels := err != nil || l["run"] != 3.0 || l["version"] != "A"
	if wrongLabels {
		t.Errorf("labels: %v", l)
	}
}

func TestE2EFailedRunGivesALine(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		hook      func(uint32, string) *dbus.Error
		args      []string
		wantError string
	}{
		"error": {func(_ uint32, m string) *dbus.Error {
			if m != "Connect" {
				return nil
			}
			return dbus.NewError("org.bluez.Error.Failed", []any{"refused " + bluezsim.Address})
		}, nil, "refused <display>"},
		"stall": {func(_ uint32, m string) *dbus.Error {
			if m == "Connect" {
				time.Sleep(time.Minute)
			}
			return nil
		}, []string{"-timeout", "3s"}, "timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := bluezsim.Start(t, display())
			s.Hook(c.hook)
			code, l := e2e(t, s, bluezsim.Address, c.args...)
			msg, _ := l["error"].(string)
			total, _ := l["total"].(float64)
			counted := l["failed_in"] == "open" && total > 0 && l["find"] != nil && l["open"] == nil
			lost := code != 1 || !strings.Contains(msg, c.wantError) || !counted
			if lost {
				t.Errorf("exit %d: %v", code, l)
			}
		})
	}
}
