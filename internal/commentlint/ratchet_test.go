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

const baselineFile = "testdata/baseline.txt"

func TestCommentRatchet(t *testing.T) {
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
		if _, ok := found[dir]; !ok {
			found[dir] = nil
		}
		for _, c := range Scan(f, strings.HasSuffix(n, "_test.go")) {
			if !c.Kind.Allowed() {
				found[dir] = append(found[dir], fmt.Sprintf("%s:%d %s", rel, fset.Position(c.Group.Pos()).Line, c.Kind))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	base, err := readBaseline()
	if err != nil {
		t.Fatal(err)
	}
	update := os.Getenv("UPDATE_COMMENT_BASELINE") != ""
	lower := false
	for dir, n := range base {
		_, present := found[dir]
		gone := !present && n > 0
		if gone {
			t.Errorf("%s: package gone, baseline %d; run UPDATE_COMMENT_BASELINE=1 go test ./internal/commentlint", dir, n)
			lower = true
		}
	}
	for dir, list := range found {
		switch n, b := len(list), base[dir]; {
		case n > b:
			t.Errorf("%s: %d comments, baseline %d. Put a reason in docs/adr, a limit in a GitHub issue, or delete it:\n\t%s",
				dir, n, b, strings.Join(list, "\n\t"))
		case n < b && !update:
			t.Errorf("%s: %d comments, baseline %d; lower it with UPDATE_COMMENT_BASELINE=1 go test ./internal/commentlint", dir, n, b)
			lower = true
		case n < b:
			lower = true
		}
	}
	saveLower := update && lower && !t.Failed()
	if saveLower {
		writeBaseline(t, found)
	}
}

func readBaseline() (map[string]int, error) {
	raw, err := os.ReadFile(baselineFile)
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
			return nil, fmt.Errorf("%s: %q: %w", baselineFile, l, err)
		}
		base[dir] = n
	}
	return base, nil
}

func writeBaseline(t *testing.T, found map[string][]string) {
	var lines []string
	for dir, list := range found {
		if len(list) > 0 {
			lines = append(lines, fmt.Sprintf("%s %d", dir, len(list)))
		}
	}
	sort.Strings(lines)
	if err := os.WriteFile(baselineFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("baseline lowered: %s", baselineFile)
}
