package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func script(t *testing.T, shell string) string {
	t.Helper()
	code, out, errOut := runCLI(t, "completion", shell)
	if code != 0 {
		t.Fatalf("completion %s: exit %d, %s", shell, code, errOut)
	}
	return out
}

// tokens splits a script at spaces and shell quotes and brackets.
func tokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(" \t\n'\"()|", r) })
}

// TestCompletionDrift checks that every command, flag and value list in the
// code appears in all three scripts.
func TestCompletionDrift(t *testing.T) {
	if len(ditherModes()) != 10 || !slices.Contains(ditherModes(), "floyd_steinberg") {
		t.Errorf("ditherModes = %v", ditherModes())
	}
	for _, sh := range []string{"bash", "zsh", "fish"} {
		s := script(t, sh)
		toks := tokens(s)
		has := func(w string) bool { return slices.Contains(toks, w) }
		for _, w := range []string{"help", "completion", "bash", "zsh", "fish"} {
			if !has(w) {
				t.Errorf("%s: no %q", sh, w)
			}
		}
		for _, c := range commands {
			if !has(c.name) {
				t.Errorf("%s: no command %s", sh, c.name)
			}
			for _, e := range c.exts {
				if !strings.Contains(s, e) {
					t.Errorf("%s: no extension %s for %s", sh, e, c.name)
				}
			}
			for _, f := range compFlags(c) {
				want := "-" + f.name
				if sh == "fish" {
					want = "-n '__fish_seen_subcommand_from " + c.name + "' -o " + f.name + " "
					if !strings.Contains(s, want) {
						t.Errorf("fish: no line for %s -%s", c.name, f.name)
					}
				} else if !has(want) {
					t.Errorf("%s: no flag %s of %s", sh, want, c.name)
				}
				if f.kind != "bool" && sh != "fish" && !strings.Contains(s, `"`+c.name+" -"+f.name+`"`) {
					t.Errorf("%s: no value case for %s -%s", sh, c.name, f.name)
				}
			}
		}
		for name, vals := range flagValues {
			for _, v := range vals {
				if !has(v) {
					t.Errorf("%s: no value %q of -%s", sh, v, name)
				}
			}
		}
		if !isASCII(s) {
			t.Errorf("%s: the script has non-ASCII text", sh)
		}
	}
	if code, _, _ := runCLI(t, "completion", "tcsh"); code != 2 {
		t.Errorf("completion tcsh: exit %d, want 2", code)
	}
}

// shellOrSkip returns the path of a shell, or skips the test.
func shellOrSkip(t *testing.T, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no shell tests on Windows")
	}
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s is not installed", name)
	}
	// The tests cover bash 4 and later. macOS has bash 3.2 in /bin.
	if name == "bash" {
		if out, _ := exec.Command(p, "-c", "echo $BASH_VERSINFO").Output(); string(out) < "4" {
			t.Skip("bash is older than 4:", strings.TrimSpace(string(out)))
		}
	}
	return p
}

func TestCompletionSyntax(t *testing.T) {
	for _, tc := range []struct{ shell, flag string }{{"bash", "-n"}, {"zsh", "-n"}, {"fish", "--no-execute"}} {
		t.Run(tc.shell, func(t *testing.T) {
			sh := shellOrSkip(t, tc.shell)
			f := filepath.Join(t.TempDir(), "od."+tc.shell)
			if err := os.WriteFile(f, []byte(script(t, tc.shell)), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(sh, tc.flag, f).CombinedOutput(); err != nil {
				t.Errorf("%s %s: %v\n%s", tc.shell, tc.flag, err, out)
			}
		})
	}
}

// compCase is a command line, the words that its completion must offer and
// a word that it must not offer.
type compCase struct {
	line      string
	want      []string
	notWanted string
}

var compCases = []compCase{
	{"opendisplay ", []string{"upload", "scan", "help", "completion"}, ""},
	{"opendisplay help ", []string{"buzz", "write-config"}, ""},
	{"opendisplay upload -di", []string{"-dither"}, "--dither"},
	{"opendisplay upload -dither ", []string{"burkes", "floyd_steinberg", "dizzy"}, ""},
	{"opendisplay upload -fit ", []string{"contain", "cover", "stretch", "crop"}, ""},
	{"opendisplay upload ", []string{"photo.png"}, "notes.txt"},
	{"opendisplay upload -d ", []string{"AA:BB:CC:DD:EE:FF"}, ""},
}

// compDirs makes a work dir with an image and a text file, and a HOME with
// a fake key file.
func compDirs(t *testing.T, shell string) (dir, home, file string) {
	t.Helper()
	root := t.TempDir()
	dir, home = filepath.Join(root, "work"), filepath.Join(root, "home")
	keys := filepath.Join(home, ".config", "go-opendisplay", "keys")
	for _, d := range []string{dir, keys} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file = filepath.Join(root, "od."+shell)
	for name, body := range map[string]string{
		filepath.Join(dir, "photo.png"):         "",
		filepath.Join(dir, "notes.txt"):         "",
		filepath.Join(keys, "AABBCCDDEEFF.key"): "",
		file:                                    script(t, shell),
	} {
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, home, file
}

func checkCompletion(t *testing.T, tc compCase, cmd *exec.Cmd, home string) {
	t.Helper()
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%q: %v\n%s", tc.line, err, out)
	}
	got := tokens(string(out))
	for _, w := range tc.want {
		if !slices.Contains(got, w) {
			t.Errorf("%q: no %q in %q", tc.line, w, out)
		}
	}
	if tc.notWanted != "" && slices.Contains(got, tc.notWanted) {
		t.Errorf("%q: offers %q", tc.line, tc.notWanted)
	}
}

// shq quotes s for bash and zsh.
func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// words splits a command line as readline does. A line that ends in a space
// gets an empty last word.
func words(line string) []string {
	w := strings.Fields(line)
	if strings.HasSuffix(line, " ") {
		w = append(w, "")
	}
	return w
}

// TestCompletionFish runs the fish completion engine with complete -C.
func TestCompletionFish(t *testing.T) {
	fish := shellOrSkip(t, "fish")
	for _, tc := range append(compCases, compCase{"opendisplay upload -d AA:BB", []string{"AA:BB:CC:DD:EE:FF"}, ""}) {
		dir, home, file := compDirs(t, "fish")
		cmd := exec.Command(fish, "--no-config", "-c", `source $argv[1]; complete -C $argv[2]`, file, tc.line)
		cmd.Dir = dir
		checkCompletion(t, tc, cmd, home)
	}
}

// TestCompletionBash calls the completion function with COMP_WORDS and
// COMP_CWORD, as bash does on Tab, after bash-completion when present.
func TestCompletionBash(t *testing.T) {
	bash := shellOrSkip(t, "bash")
	// COMP_WORDBREAKS splits AA:BB into three words, and readline replaces only BB.
	colon := compCase{"opendisplay upload -d AA : BB", []string{"BB:CC:DD:EE:FF"}, "AA:BB:CC:DD:EE:FF"}
	for _, tc := range append(compCases, colon) {
		dir, home, file := compDirs(t, "bash")
		w := words(tc.line)
		q := make([]string, len(w))
		for i, s := range w {
			q[i] = shq(s)
		}
		cmd := exec.Command(bash, "-c", `
for f in /usr/share/bash-completion/bash_completion /opt/homebrew/share/bash-completion/bash_completion; do
    [[ -r $f ]] && source "$f" && break
done
source "$1"
COMP_WORDS=(`+strings.Join(q, " ")+`)
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
_opendisplay
printf '%s\n' "${COMPREPLY[@]}"`, "bash", file)
		cmd.Dir = dir
		checkCompletion(t, tc, cmd, home)
	}
}

// TestCompletionZsh runs _opendisplay with words and CURRENT set and with
// compadd and _files replaced by stubs that print their matches. A zpty test
// would also run the zsh matcher, but it needs a pseudo-terminal, an
// interactive zsh and a compadd capture harness. The stubs test the script
// logic in a few lines. The _files stub expands the -g pattern in the work
// dir, so the test checks which files the pattern selects.
func TestCompletionZsh(t *testing.T) {
	zsh := shellOrSkip(t, "zsh")
	for _, tc := range compCases {
		dir, home, file := compDirs(t, "zsh")
		w := words(tc.line)
		q := make([]string, len(w))
		for i, s := range w {
			q[i] = shq(s)
		}
		cmd := exec.Command(zsh, "-f", "-c", `
source "$1"
compadd() { [[ $1 == -- ]] && shift; print -l -- "$@"; }
_files() { if [[ $1 == -g ]]; then print -l -- ${~2}(N); else print -l -- *(N); fi; }
words=(`+strings.Join(q, " ")+`)
CURRENT=${#words}
_opendisplay`, "zsh", file)
		cmd.Dir = dir
		checkCompletion(t, tc, cmd, home)
	}
}
