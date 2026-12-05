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
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	cmd := exec.Command("go", "build", "-gcflags=-S", "./dither", "./imaging")
	cmd.Env = append(os.Environ(), "GOARCH=arm64", "GOOS=linux", "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	at := regexp.MustCompile(`\(([^()]+\.go):(\d+)\)\s+F(MADD|MSUB|NMADD|NMSUB)D`)
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(nil, 1<<20)
	seen := 0
	for sc.Scan() {
		m := at.FindStringSubmatch(sc.Text())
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
			t.Errorf("%s:%d fuses a product on arm64; wrap it in float64() or use math.FMA: %s", m[1], n, strings.TrimSpace(line))
		}
	}
	if seen == 0 {
		t.Fatal("no FMA instruction found; the check reads the wrong output")
	}
}
