// Command comments lists, deletes and checks the Go comments of this module
// for the /delete-comment skill. Run it from the repository root:
//
//	go run .claude/skills/delete-comment/comments.go list > comments.jsonl
//	go run .claude/skills/delete-comment/comments.go delete < ids.txt
//	go run .claude/skills/delete-comment/comments.go same HEAD
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/cr2007/go-opendisplay/internal/commentlint"
)

type group struct {
	ID      string   `json:"id"`
	End     int      `json:"end"`
	Kind    string   `json:"kind"`
	Decl    string   `json:"decl,omitempty"`
	Text    string   `json:"text"`
	Code    string   `json:"code"`
	Unknown []string `json:"unknown,omitempty"`
	Missing []string `json:"missing,omitempty"`
}

var names = map[string]bool{}

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "list":
		err = list(os.Stdout)
	case len(os.Args) == 2 && os.Args[1] == "delete":
		err = del(os.Stdin)
	case len(os.Args) == 3 && os.Args[1] == "same":
		err = same(os.Args[2])
	default:
		err = fmt.Errorf("usage: comments list | delete < ids | same REF")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func goFiles() ([]string, error) {
	var files []string
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		if d.IsDir() && n == ".git" {
			return filepath.SkipDir
		}
		names[n] = true
		p = filepath.ToSlash(p)
		if !d.IsDir() && strings.HasSuffix(n, ".go") && !skipped(p) {
			files = append(files, p)
		}
		return nil
	})
	return files, err
}

// skipped reports whether the go tool ignores the files of path: they are
// in testdata, vendor, or a folder whose name starts with a dot or "_".
func skipped(path string) bool {
	for _, e := range strings.Split(path, "/") {
		if e == "testdata" || e == "vendor" || e != "." && (e[0] == '.' || e[0] == '_') {
			return true
		}
	}
	return false
}

var (
	pathish = regexp.MustCompile(`[\w./-]*\w\.(go|tla|cfg|py|json|md|sh|yml|yaml|toml|txt|png|bin)\b`)
	codeish = regexp.MustCompile("`([^`]+)`|\\[([\\w.]+)\\]|\\b([a-z]+[A-Z]\\w*|[A-Z][a-z0-9]+[A-Z]\\w*|\\w+\\.[A-Z]\\w*)\\b|\\b(\\w+)\\(\\)")
	word    = regexp.MustCompile(`^[A-Za-z_]\w*$`)
)

func list(w io.Writer) error {
	files, err := goFiles()
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	parsed := map[string]*ast.File{}
	known := map[string]bool{}
	for _, p := range files {
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		parsed[p] = f
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Ident:
				known[n.Name] = true
			case *ast.ImportSpec:
				known[strings.Trim(n.Path.Value[strings.LastIndex(n.Path.Value, "/")+1:], `"`)] = true
			}
			return true
		})
	}
	enc := json.NewEncoder(w)
	for _, p := range files {
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		lines := strings.Split(string(src), "\n")
		for _, g := range groups(fset, parsed[p], p, known) {
			g.Code = codeNear(lines, g)
			if err := enc.Encode(g); err != nil {
				return err
			}
		}
	}
	return nil
}

func groups(fset *token.FileSet, f *ast.File, path string, known map[string]bool) []group {
	var out []group
	generated := ast.IsGenerated(f)
	for _, c := range commentlint.Scan(f, strings.HasSuffix(path, "_test.go")) {
		if generated {
			c.Kind = "generated"
		}
		var text []string
		for _, l := range c.Group.List {
			text = append(text, l.Text)
		}
		g := group{
			ID:   fmt.Sprintf("%s:%d", path, fset.Position(c.Group.Pos()).Line),
			End:  fset.Position(c.Group.End()).Line,
			Kind: string(c.Kind),
			Decl: c.Decl,
			Text: strings.Join(text, "\n"),
		}
		g.Unknown = unknown(g.Text, known)
		g.Missing = missing(g.Text, filepath.Dir(path))
		out = append(out, g)
	}
	return out
}

// missing returns the paths that a comment names and that exist neither
// from the root nor from dir. A bare file name counts when some file in the
// tree has that name.
func missing(text, dir string) []string {
	var out []string
	for _, m := range pathish.FindAllString(text, -1) {
		if exists(m) || exists(filepath.Join(dir, m)) {
			continue
		}
		if !strings.Contains(m, "/") && names[m] {
			continue
		}
		out = append(out, m)
	}
	return out
}

// unknown returns the code-like words of a comment that no identifier in
// the module, and no imported package name, matches.
func unknown(text string, known map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range codeish.FindAllStringSubmatch(text, -1) {
		for _, s := range m[1:] {
			for _, part := range strings.Split(strings.TrimSuffix(s, "()"), ".") {
				if word.MatchString(part) && !known[part] && !seen[part] {
					seen[part] = true
					out = append(out, part)
				}
			}
		}
	}
	return out
}

// codeNear returns the code on the line of a trailing comment, or else the
// next line that is not blank and not a comment.
func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func codeNear(lines []string, g group) string {
	start := lineOf(g.ID)
	if l := lines[start-1]; !strings.HasPrefix(strings.TrimSpace(l), "//") && !strings.HasPrefix(strings.TrimSpace(l), "/*") {
		return clip(l)
	}
	for i := g.End; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t != "" && !strings.HasPrefix(t, "//") {
			return clip(t)
		}
	}
	return ""
}

func lineOf(id string) int {
	var n int
	fmt.Sscanf(id[strings.LastIndex(id, ":")+1:], "%d", &n)
	return n
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}

// del removes the comment groups named by "path:line" ids (the first field
// of each input line), then formats each changed file.
func del(r io.Reader) error {
	ids := map[string]map[int]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		i := strings.LastIndex(f[0], ":")
		if i < 0 {
			return fmt.Errorf("bad id %q", f[0])
		}
		p := f[0][:i]
		if ids[p] == nil {
			ids[p] = map[int]bool{}
		}
		ids[p][lineOf(f[0])] = true
	}
	if err := sc.Err(); err != nil {
		return err
	}
	paths := make([]string, 0, len(ids))
	for p := range ids {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := delFile(p, ids[p]); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	return nil
}

func delFile(path string, want map[int]bool) error {
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		return err
	}
	cut := make([]bool, len(src))
	for _, cg := range f.Comments {
		start := fset.Position(cg.Pos()).Line
		if !want[start] {
			continue
		}
		delete(want, start)
		for _, c := range cg.List {
			if commentlint.IsDirective(c.Text) {
				continue
			}
			for i := fset.Position(c.Pos()).Offset; i < fset.Position(c.End()).Offset; i++ {
				cut[i] = true
			}
		}
	}
	for l := range want {
		return fmt.Errorf("no comment starts on line %d", l)
	}
	var b strings.Builder
	lineStart, touched := 0, false
	keep := []byte{}
	for i := 0; i <= len(src); i++ {
		if i == len(src) || src[i] == '\n' {
			if touched {
				t := strings.TrimRight(string(keep), " \t")
				if strings.TrimSpace(t) != "" {
					b.WriteString(t)
					b.WriteByte('\n')
				}
			} else {
				b.Write(src[lineStart:i])
				if i < len(src) {
					b.WriteByte('\n')
				}
			}
			lineStart, touched, keep = i+1, false, keep[:0]
			continue
		}
		if cut[i] {
			touched = true
			continue
		}
		keep = append(keep, src[i])
	}
	out, err := format.Source([]byte(b.String()))
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}

// same checks that each Go file changed since ref has the same tokens as at
// ref, so the compiler sees the same program. Comments do not count.
func same(ref string) error {
	out, err := exec.Command("git", "diff", "--name-status", ref, "--", "*.go").Output()
	if err != nil {
		return err
	}
	bad := 0
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		if f[0] != "M" {
			fmt.Printf("%s %s: not a comment change\n", f[0], f[1])
			bad++
			continue
		}
		old, err := exec.Command("git", "show", ref+":"+f[1]).Output()
		if err != nil {
			return err
		}
		cur, err := os.ReadFile(f[1])
		if err != nil {
			return err
		}
		if a, b := tokens(old), tokens(cur); a != b {
			fmt.Printf("%s: code changed\n", f[1])
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d files changed more than comments", bad)
	}
	fmt.Println("only comments changed")
	return nil
}

func tokens(src []byte) string {
	fset := token.NewFileSet()
	var s scanner.Scanner
	s.Init(fset.AddFile("", -1, len(src)), src, nil, 0)
	var b strings.Builder
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return b.String()
		}
		fmt.Fprintf(&b, "%d %s\n", tok, lit)
	}
}
