package opendisplay

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestNoImplicitFMA(t *testing.T) {
	if testing.Short() {
		t.Skip("the full test job checks the cross builds")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	targets := []struct {
		name string
		env  []string
		fma  *regexp.Regexp
	}{
		{"arm64", []string{"GOARCH=arm64"}, regexp.MustCompile(`\(([^()]+\.go):(\d+)\)\s+F(MADD|MSUB|NMADD|NMSUB)D`)},
		{"amd64 v3", []string{"GOARCH=amd64", "GOAMD64=v3"}, regexp.MustCompile(`\(([^()]+\.go):(\d+)\)\s+VFN?M(ADD|SUB)\d+[SP][DS]`)},
	}
	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			env := append(append(os.Environ(), "GOOS=linux", "CGO_ENABLED=0"), tg.env...)
			openSources(t, env, "./dither", "./imaging")
			cmd := exec.Command("go", "build", "-gcflags=-S", "./dither", "./imaging")
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go build: %v\n%s", err, out)
			}
			sc := bufio.NewScanner(bytes.NewReader(out))
			sc.Buffer(nil, 1<<20)
			seen := 0
			for sc.Scan() {
				m := tg.fma.FindStringSubmatch(sc.Text())
				if m == nil {
					continue
				}
				seen++
				src, err := os.ReadFile(m[1])
				if err != nil {
					t.Fatal(err)
				}
				n, _ := strconv.Atoi(m[2])
				if line := strings.Split(string(src), "\n")[n-1]; !strings.Contains(line, "math.FMA") {
					t.Errorf("%s:%d fuses a product on %s; wrap it in float64() or use math.FMA: %s", m[1], n, tg.name, strings.TrimSpace(line))
				}
			}
			if seen == 0 {
				t.Fatal("no FMA instruction found; the check reads the wrong output")
			}
		})
	}
}

// openSources lists each folder that a build of pkgs reads. The Go test cache
// sees only the files that the test itself opens (ADR 15).
func openSources(t *testing.T, env []string, pkgs ...string) {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-deps", "-f", "{{if not .Standard}}{{.Dir}}{{end}}"}, pkgs...)...)
	cmd.Env = env
	dirs, err := cmd.Output()
	if err != nil {
		t.Fatal("go list:", err)
	}
	for dir := range strings.Lines(string(dirs)) {
		if _, err := os.ReadDir(strings.TrimSpace(dir)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat("go.mod"); err != nil {
		t.Fatal(err)
	}
}
