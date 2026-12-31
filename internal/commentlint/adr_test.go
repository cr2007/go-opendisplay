package commentlint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var outsideNames = []string{
	"resetNonceState",
	"encryptResponse",
	"isAuthenticated",
	"mapEpd",
	"u8Colors_4gray",
	"u8Colors_4gray_v2",
	"u8Colors_4clr_v2",
	"BuzzerConfig.duty_percent",
	"shaLen",
	"docs/SECURITY_V2.md",
	"docs/SECURITY_V3.md",
	"gap_linux.go",
	"gap_darwin.go",
	"gap_windows.go",
	"adapter_linux.go",
	"adapter_darwin.go",
	"gattc_linux.go",
	"gattc_darwin.go",
	"gattc_windows.go",
	"default_handler.go",
	"object.go",
	"PropertiesChanged",
	"NameOwnerChanged",
	"connectionError",
	"InterfacesAdded",
	"ServicesResolved",
	"Discovering",
	"org.bluez.Error.InProgress",
	"Device1",
	"Device1.Connect",
	"Device1.Disconnect",
	"GattCharacteristic1.MTU",
	"GattSession.MaxPduSize",
	"maximumWriteValueLength",
	"ImageCms",
	"ImagingAlphaComposite",
	"ImagingResampleInner",
	"LinLerp1D",
	"cmd/internal/robustio",
	"config/_tokens_colors_generated.scss",
	"imaging/testdata/zlib/*.go.z",
	"Default_Ignorable_Code_Point",
	"DerivedCoreProperties.txt",
}

var (
	backticked = regexp.MustCompile("`([^`\n]+)`")
	lineSuffix = regexp.MustCompile(`:[0-9][0-9,-]*$`)
	identPath  = regexp.MustCompile(`^[A-Za-z_]\w*(\.[A-Za-z_]\w*)*$`)
	mixedCase  = regexp.MustCompile(`(^|\.)\w*([a-z]\w*[A-Z]|[A-Z]\w*[a-z])`)
	fileExt    = regexp.MustCompile(`\.(go|tla|cfg|lean|sh|md|txt|ttf)$`)
)

// TestADRNamesExist fails when an ADR names a repo file or a Go identifier
// that does not exist. A name of outside code goes into outsideNames.
func TestADRNamesExist(t *testing.T) {
	files, idents := repoNames(t)
	adrs, err := filepath.Glob("../../docs/adr/*.md")
	if err != nil || len(adrs) == 0 {
		t.Fatal("no ADRs", err)
	}
	for _, adr := range adrs {
		raw, err := os.ReadFile(adr)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			for _, m := range backticked.FindAllStringSubmatch(line, -1) {
				name := lineSuffix.ReplaceAllString(m[1], "")
				known := slices.Contains(outsideNames, name) || nameExists(name, files, idents)
				if !known {
					t.Errorf("%s:%d: `%s` is not in the repo", filepath.Base(adr), i+1, name)
				}
			}
		}
	}
}

// repoNames gives the paths and base names of the repo files, and the
// identifiers of its Go files.
func repoNames(t *testing.T) (files []string, idents map[string]bool) {
	idents = map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		notRepoFiles := name == ".git" || name == "worktrees" || name == "bench-results"
		if d.IsDir() && notRepoFiles {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel("../..", p)
		files = append(files, filepath.ToSlash(rel), name)
		goFile := !d.IsDir() && strings.HasSuffix(p, ".go")
		if !goFile {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				idents[id.Name] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files, idents
}

// nameExists reports if name is in the repo. It is true for a text that is
// not a repo path and not a mixed-case Go identifier.
func nameExists(name string, files []string, idents map[string]bool) bool {
	if isRepoPath(name) {
		p := strings.TrimSuffix(name, "/")
		return slices.ContainsFunc(files, func(f string) bool {
			ok, _ := filepath.Match(p, f)
			return ok
		})
	}
	id := strings.TrimSuffix(name, "()")
	mixedCaseIdent := identPath.MatchString(id) && mixedCase.MatchString(id)
	if !mixedCaseIdent {
		return true
	}
	for part := range strings.SplitSeq(id, ".") {
		if !idents[part] {
			return false
		}
	}
	return true
}

// isRepoPath reports if p starts with a top folder of the repo or ends as a
// source or text file.
func isRepoPath(p string) bool {
	if strings.ContainsAny(p, " \\(") {
		return false
	}
	top, _, nested := strings.Cut(p, "/")
	startsWithFolder := nested && top != ""
	if startsWithFolder {
		if fi, err := os.Stat("../../" + top); err == nil && fi.IsDir() {
			return true
		}
	}
	return fileExt.MatchString(p) && !strings.HasPrefix(p, ".")
}
