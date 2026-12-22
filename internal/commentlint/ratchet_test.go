package commentlint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type limit struct {
	file, env, noun, hint string
}

var commentLimit = limit{
	file: "testdata/baseline.txt",
	env:  "UPDATE_COMMENT_BASELINE",
	noun: "comments",
	hint: "Put a reason in docs/adr, a limit in a GitHub issue, or delete it",
}

func TestCommentRatchet(t *testing.T) {
	found := walkRepo(t, func(f *ast.File, fset *token.FileSet, rel string, test bool) []string {
		var out []string
		for _, c := range Scan(f, test) {
			if !c.Kind.Allowed() {
				out = append(out, fmt.Sprintf("%s:%d %s", rel, fset.Position(c.Group.Pos()).Line, c.Kind))
			}
		}
		return out
	})
	ratchet(t, found, commentLimit)
}

// walkRepo parses each Go file of the repo and gives the findings of visit,
// keyed by package folder. A folder with no finding is still a key.
func walkRepo(t *testing.T, visit func(f *ast.File, fset *token.FileSet, rel string, test bool) []string) map[string][]string {
	found := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n := d.Name()
		notRepoCode := n[0] == '.' || n[0] == '_' || n == "testdata" || n == "vendor" || n == "bench-results"
		skipTree := d.IsDir() && p != "../.." && notRepoCode
		if skipTree {
			return filepath.SkipDir
		}
		goFile := !d.IsDir() && strings.HasSuffix(n, ".go")
		if !goFile {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		if ast.IsGenerated(f) {
			return nil
		}
		rel, _ := filepath.Rel("../..", p)
		rel = filepath.ToSlash(rel)
		dir := filepath.ToSlash(filepath.Dir(rel))
		found[dir] = append(found[dir], visit(f, fset, rel, strings.HasSuffix(n, "_test.go"))...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// ratchet fails when a folder has more findings than its baseline, and asks
// to lower a baseline that is too high. With the update variable set it
// writes the lower counts.
func ratchet(t *testing.T, found map[string][]string, l limit) {
	base, err := readBaseline(l.file)
	if err != nil {
		t.Fatal(err)
	}
	update := os.Getenv(l.env) != ""
	lower := false
	for dir, n := range base {
		_, present := found[dir]
		gone := !present && n > 0
		if gone {
			t.Errorf("%s: package gone, baseline %d; run %s=1 go test ./internal/commentlint", dir, n, l.env)
			lower = true
		}
	}
	for dir, list := range found {
		switch n, b := len(list), base[dir]; {
		case n > b:
			t.Errorf("%s: %d %s, baseline %d. %s:\n\t%s", dir, n, l.noun, b, l.hint, strings.Join(list, "\n\t"))
		case n < b && !update:
			t.Errorf("%s: %d %s, baseline %d; lower it with %s=1 go test ./internal/commentlint", dir, n, l.noun, b, l.env)
			lower = true
		case n < b:
			lower = true
		}
	}
	saveLower := update && lower && !t.Failed()
	if saveLower {
		writeBaseline(t, l.file, found)
	}
}

func readBaseline(file string) (map[string]int, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	base := map[string]int{}
	for l := range strings.SplitSeq(strings.TrimSpace(string(raw)), "\n") {
		var dir string
		var n int
		if l == "" {
			continue
		}
		if _, err := fmt.Sscanf(l, "%s %d", &dir, &n); err != nil {
			return nil, fmt.Errorf("%s: %q: %w", file, l, err)
		}
		base[dir] = n
	}
	return base, nil
}

func writeBaseline(t *testing.T, file string, found map[string][]string) {
	var lines []string
	for dir, list := range found {
		if len(list) > 0 {
			lines = append(lines, fmt.Sprintf("%s %d", dir, len(list)))
		}
	}
	sort.Strings(lines)
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("baseline lowered: %s", file)
}
