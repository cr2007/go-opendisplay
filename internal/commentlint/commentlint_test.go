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
	// Step 1: read the input.
	_ = 0
	// Step 2.1: check it.
	_ = 0
	// step 3 in lower case
	_ = 0
	// Step 4: a label
	// with a second line
	_ = 0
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

// The doc of wrong does not start with its name.
func wrong() {}

// long has a doc
// of four
// lines, which is
// too long.
func long() {}

// floating

func h() {}
`

func TestScan(t *testing.T) {
	want := map[string][2]Kind{
		"// Package p is a sample.":                         {PackageDoc, PackageDoc},
		"//go:generate stringer -type=T":                    {Directive, Directive},
		"// T is exported.":                                 {APIDoc, Doc},
		"// a field":                                        {APIDoc, Line},
		"// b is unexported.":                               {Doc, Doc},
		"// on an unexported type":                          {Line, Line},
		"// F is exported.":                                 {APIDoc, FuncDoc},
		"// inside":                                         {Body, Body},
		"// Step 1: read the input.":                        {Step, Step},
		"// Step 2.1: check it.":                            {Step, Step},
		"// step 3 in lower case":                           {Body, Body},
		"// Step 4: a label":                                {Body, Body},
		"// The doc of wrong does not start with its name.": {Doc, Doc},
		"// long has a doc":                                 {Doc, Doc},
		"// trailing":                                       {Body, Body},
		"// in a literal":                                   {Body, Body},
		"// M is a method of an exported type.":             {APIDoc, FuncDoc},
		"// N is a method of an unexported type.":           {FuncDoc, FuncDoc},
		"// g is unexported.":                               {FuncDoc, FuncDoc},
		"// exported":                                       {APIDoc, Line},
		"// unexported":                                     {Line, Line},
		"// floating":                                       {Other, Other},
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
