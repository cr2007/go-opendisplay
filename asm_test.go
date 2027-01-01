package opendisplay

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestAssemblyNeedsNoAVX512 reads the code bytes of each assembly function for
// amd64. In 64-bit code, byte 62 starts an AVX-512 instruction and no other one.
func TestAssemblyNeedsNoAVX512(t *testing.T) {
	// Step 1: Find the packages with assembly, and count their functions.
	want, args := 0, []string{"build", "-asmflags=-S"}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		hiddenFolder := d.IsDir() && len(path) > 1 && path[0] == '.'
		if hiddenFolder {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, "_amd64.s") {
			return nil
		}
		src, err := os.ReadFile(path)
		want += strings.Count(string(src), "\nTEXT ·")
		args = append(args, "./"+filepath.ToSlash(filepath.Dir(path)))
		return err
	})
	if err != nil || want == 0 {
		t.Fatal("found no assembly function:", err)
	}
	// Step 2: The assembler lists the instructions of a function, then its bytes.
	env := append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	openSources(t, env, args[2:]...)
	cmd := exec.Command("go", args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	funcs := strings.Split(string(out), " STEXT ")[1:]
	if len(funcs) != want {
		t.Errorf("the listing has %d functions, want %d", len(funcs), want)
	}
	for _, f := range funcs {
		checkNoAVX512(t, f)
	}
}

var (
	asmSize  = regexp.MustCompile(`^.*\bsize=(\d+) `)
	asmBytes = regexp.MustCompile(`(?m)^\t0x[0-9a-f]{4,} ((?:[0-9a-f]{2} ){1,16})`)
	asmInstr = regexp.MustCompile(`(?m)^\t0x([0-9a-f]{4,}) \d+ \((.*)\)\t([A-Z].*)$`)
	asmWide  = regexp.MustCompile(`^(?:6[4-7] )*62 `)
	asmMask  = regexp.MustCompile(`\bK[0-7]\b`)
)

// checkNoAVX512 fails for each instruction of one listed function that starts
// with byte 62 or uses a mask register.
func checkNoAVX512(t *testing.T, listing string) {
	t.Helper()
	code := ""
	for _, m := range asmBytes.FindAllStringSubmatch(listing, -1) {
		code += m[1]
	}
	size, instrs := asmSize.FindStringSubmatch(listing), asmInstr.FindAllStringSubmatch(listing, -1)
	if size == nil || len(instrs) == 0 {
		t.Fatalf("cannot read the listing:\n%.300s", listing)
	}
	n, _ := strconv.Atoi(size[1])
	if len(code) < 3*n {
		t.Fatalf("the listing has %d of %d bytes", len(code)/3, n)
	}
	for _, m := range instrs {
		at, _ := strconv.ParseInt(m[1], 16, 32)
		if asmMask.MatchString(m[3]) || asmWide.MatchString(code[min(3*int(at), 3*n):3*n]) {
			t.Errorf("needs AVX-512: %s %s", filepath.Base(m[2]), m[3])
		}
	}
}
