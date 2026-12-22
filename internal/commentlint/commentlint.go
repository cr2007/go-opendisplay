// Package commentlint sorts the comments of a Go file by kind. The ratchet
// test of this package bans every kind that Kind.Allowed refuses, and the
// /delete-comment skill uses Scan to list and delete comments.
package commentlint

import (
	"go/ast"
	"regexp"
	"strings"
)

// Kind is where a comment group sits.
type Kind string

// The kinds of comment groups.
const (
	APIDoc     Kind = "api-doc"     // doc of an exported identifier of a library package
	PackageDoc Kind = "package-doc" // doc of the package
	Directive  Kind = "directive"   // //go:build, //nolint and other tool directives
	FuncDoc    Kind = "func-doc"    // doc of any other function: starts with its name, 3 lines at most
	Doc        Kind = "doc"         // doc of any other declaration or field
	Line       Kind = "line"        // trailing comment of any other field or spec
	Step       Kind = "step"        // one "Step N:" or "Step N.M:" line inside a function body
	Body       Kind = "body"        // inside a function body
	Other      Kind = "other"       // anywhere else
)

// Allowed reports whether the comment rule allows a comment of kind k.
// API and package docs are the documentation on pkg.go.dev. Function docs
// and step labels give the contract and the flow of a function; a reason
// goes into docs/adr.
func (k Kind) Allowed() bool {
	return k == APIDoc || k == PackageDoc || k == Directive || k == FuncDoc || k == Step
}

// Comment is one comment group and its kind. Decl is the declaration it
// documents or the function it is in.
type Comment struct {
	Group *ast.CommentGroup
	Kind  Kind
	Decl  string
}

var (
	directive = regexp.MustCompile(`^//(go:|line |export |extern |nolint|lint:)|^// \+build`)
	stepLine  = regexp.MustCompile(`^// Step [0-9]+(\.[0-9]+)?: \S`)
)

const funcDocLines = 3

// Scan returns every comment group of f. test is true for a _test.go file:
// its docs are not API docs.
func Scan(f *ast.File, test bool) []Comment {
	s := &scanner{api: !test && f.Name.Name != "main", kind: map[*ast.CommentGroup]Comment{}}
	ast.Inspect(f, s.visit)
	out := make([]Comment, 0, len(f.Comments))
	for _, cg := range f.Comments {
		out = append(out, s.classify(cg, f.Doc))
	}
	return out
}

type span struct {
	body *ast.BlockStmt
	name string
}

type scanner struct {
	api     bool
	kind    map[*ast.CommentGroup]Comment
	bodies  []span
	fn, typ string
}

// mark records the kind of cg, or [APIDoc] for an exported name in a library.
// A nil cg does nothing.
func (s *scanner) mark(cg *ast.CommentGroup, k Kind, exported bool, name string) {
	if cg == nil {
		return
	}
	if s.api && exported {
		k = APIDoc
	}
	s.kind[cg] = Comment{cg, k, name}
}

// visit marks the doc and line comments of n and collects function bodies.
func (s *scanner) visit(n ast.Node) bool {
	// Step 1: record functions and their bodies.
	switch n := n.(type) {
	case *ast.FuncDecl:
		var exported bool
		s.fn, exported = funcName(n)
		k := Doc
		if isFuncDoc(n.Doc, n.Name.Name) {
			k = FuncDoc
		}
		s.mark(n.Doc, k, exported, s.fn)
		if n.Body != nil {
			s.bodies = append(s.bodies, span{n.Body, s.fn})
		}
	case *ast.FuncLit:
		s.bodies = append(s.bodies, span{n.Body, s.fn})
	// Step 2: record declarations, specs and fields.
	case *ast.GenDecl:
		name, exported := genDeclName(n)
		s.mark(n.Doc, Doc, exported, name)
	case *ast.TypeSpec:
		s.typ = n.Name.Name
		s.mark(n.Doc, Doc, ast.IsExported(s.typ), s.typ)
		s.mark(n.Comment, Line, ast.IsExported(s.typ), s.typ)
	case *ast.ValueSpec:
		name := n.Names[0].Name
		s.mark(n.Doc, Doc, ast.IsExported(name), name)
		s.mark(n.Comment, Line, ast.IsExported(name), name)
	case *ast.ImportSpec:
		s.mark(n.Comment, Line, false, n.Path.Value)
	case *ast.Field:
		name := ""
		if len(n.Names) > 0 {
			name = n.Names[0].Name
		}
		exported := ast.IsExported(s.typ) && (name == "" || ast.IsExported(name))
		s.mark(n.Doc, Doc, exported, s.typ+"."+name)
		s.mark(n.Comment, Line, exported, s.typ+"."+name)
	}
	return true
}

// classify gives the final kind of cg: its position in a body overrides its mark.
func (s *scanner) classify(cg, pkgDoc *ast.CommentGroup) Comment {
	c, ok := s.kind[cg]
	if !ok {
		c = Comment{cg, Other, ""}
	}
	for _, b := range s.bodies {
		if cg.Pos() > b.body.Lbrace && cg.End() < b.body.Rbrace {
			c.Kind, c.Decl = Body, b.name
		}
	}
	isStepLabel := c.Kind == Body && len(cg.List) == 1 && stepLine.MatchString(cg.List[0].Text)
	if isStepLabel {
		c.Kind = Step
	}
	switch {
	case allDirectives(cg):
		c.Kind = Directive
	case cg == pkgDoc:
		c.Kind = PackageDoc
	}
	return c
}

// funcName gives "Recv.Name" or "Name", and whether the function is exported.
func funcName(n *ast.FuncDecl) (string, bool) {
	name := n.Name.Name
	if n.Recv == nil || len(n.Recv.List) == 0 {
		return name, ast.IsExported(name)
	}
	recv := recvName(n.Recv.List[0].Type)
	return recv + "." + name, ast.IsExported(name) && ast.IsExported(recv)
}

// genDeclName gives the first exported name of n, else its first name.
func genDeclName(n *ast.GenDecl) (name string, exported bool) {
	for _, s := range n.Specs {
		for _, id := range specNames(s) {
			betterName := name == "" || ast.IsExported(id) && !exported
			if betterName {
				name, exported = id, ast.IsExported(id)
			}
		}
	}
	return name, exported
}

// isFuncDoc reports whether cg starts with name and has 3 lines at most.
func isFuncDoc(cg *ast.CommentGroup, name string) bool {
	return cg != nil && len(cg.List) <= funcDocLines && strings.HasPrefix(cg.List[0].Text, "// "+name+" ")
}

// IsDirective reports whether the text of one comment is a tool directive.
func IsDirective(text string) bool { return directive.MatchString(text) }

func allDirectives(cg *ast.CommentGroup) bool {
	for _, c := range cg.List {
		if !IsDirective(c.Text) {
			return false
		}
	}
	return true
}

// recvName gives the type name of a receiver with no pointer or type parameters.
func recvName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.IndexExpr:
		return recvName(t.X)
	case *ast.IndexListExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return ""
}

// specNames gives the names of a type or value spec, and nil for other specs.
func specNames(s ast.Spec) []string {
	switch s := s.(type) {
	case *ast.TypeSpec:
		return []string{s.Name.Name}
	case *ast.ValueSpec:
		names := make([]string, 0, len(s.Names))
		for _, n := range s.Names {
			names = append(names, n.Name)
		}
		return names
	}
	return nil
}
