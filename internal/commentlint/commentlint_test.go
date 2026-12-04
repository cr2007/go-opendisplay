package commentlint

import (
	"go/parser"
	"go/token"
	"testing"
)

const sample = `// Package p is a sample.
package p

//go:generate stringer -type=T

// T is exported.
type T struct {
	A int // a field
	// b is unexported.
	b int
}

type u struct {
	C int // on an unexported type
}

// F is exported.
func F() {
	// inside
	_ = 1 // trailing
	_ = func() {
		// in a literal
	}
}

// M is a method of an exported type.
func (T) M() {}

// N is a method of an unexported type.
func (u) N() {}

// g is unexported.
func g() {}

const (
	X = 1 // exported
	y = 2 // unexported
)

// floating

func h() {}
`

func TestScan(t *testing.T) {
	want := map[string][2]Kind{
		"// Package p is a sample.":               {PackageDoc, PackageDoc},
		"//go:generate stringer -type=T":          {Directive, Directive},
		"// T is exported.":                       {APIDoc, Doc},
		"// a field":                              {APIDoc, Line},
		"// b is unexported.":                     {Doc, Doc},
		"// on an unexported type":                {Line, Line},
		"// F is exported.":                       {APIDoc, Doc},
		"// inside":                               {Body, Body},
		"// trailing":                             {Body, Body},
		"// in a literal":                         {Body, Body},
		"// M is a method of an exported type.":   {APIDoc, Doc},
		"// N is a method of an unexported type.": {Doc, Doc},
		"// g is unexported.":                     {Doc, Doc},
		"// exported":                             {APIDoc, Line},
		"// unexported":                           {Line, Line},
		"// floating":                             {Other, Other},
	}
	for i, test := range []bool{false, true} {
		f, err := parser.ParseFile(token.NewFileSet(), "p.go", sample, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		got := Scan(f, test)
		if len(got) != len(want) {
			t.Fatalf("test=%v: %d groups, want %d", test, len(got), len(want))
		}
		for _, c := range got {
			text := c.Group.List[0].Text
			if k := want[text][i]; c.Kind != k {
				t.Errorf("test=%v: %q is %s, want %s", test, text, c.Kind, k)
			}
		}
	}
}
