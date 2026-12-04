// Package commentlint sorts the comments of a Go file by kind. The ratchet
// test of this package bans every kind that Kind.Allowed refuses, and the
// /delete-comment skill uses Scan to list and delete comments.
package commentlint

import (
	"go/ast"
	"regexp"
)

// Kind is where a comment group sits.
type Kind string

// The kinds of comment groups.
const (
	APIDoc     Kind = "api-doc"     // doc of an exported identifier of a library package
	PackageDoc Kind = "package-doc" // doc of the package
	Directive  Kind = "directive"   // //go:build, //nolint and other tool directives
	Doc        Kind = "doc"         // doc of any other declaration or field
	Line       Kind = "line"        // trailing comment of any other field or spec
	Body       Kind = "body"        // inside a function body
	Other      Kind = "other"       // anywhere else
)

// Allowed reports whether the comment rule allows a comment of kind k.
// API and package docs are the documentation on pkg.go.dev.
func (k Kind) Allowed() bool { return k == APIDoc || k == PackageDoc || k == Directive }

// Comment is one comment group and its kind. Decl is the declaration it
// documents or the function it is in.
type Comment struct {
	Group *ast.CommentGroup
	Kind  Kind
	Decl  string
}

var directive = regexp.MustCompile(`^//(go:|line |export |extern |nolint|lint:)|^// \+build`)

// Scan returns every comment group of f. test is true for a _test.go file:
// its docs are not API docs.
func Scan(f *ast.File, test bool) []Comment {
	api := !test && f.Name.Name != "main"
	kind := map[*ast.CommentGroup]Comment{}
	mark := func(cg *ast.CommentGroup, k Kind, exported bool, name string) {
		if cg == nil {
			return
		}
		if api && exported {
			k = APIDoc
		}
		kind[cg] = Comment{cg, k, name}
	}
	type span struct {
		body *ast.BlockStmt
		name string
	}
	var bodies []span
	var fn, typ string
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			fn = n.Name.Name
			exported := ast.IsExported(fn)
			if n.Recv != nil && len(n.Recv.List) > 0 {
				recv := recvName(n.Recv.List[0].Type)
				fn = recv + "." + fn
				exported = exported && ast.IsExported(recv)
			}
			mark(n.Doc, Doc, exported, fn)
			if n.Body != nil {
				bodies = append(bodies, span{n.Body, fn})
			}
		case *ast.FuncLit:
			bodies = append(bodies, span{n.Body, fn})
		case *ast.GenDecl:
			name, exported := "", false
			for _, s := range n.Specs {
				for _, id := range specNames(s) {
					if name == "" || ast.IsExported(id) && !exported {
						name, exported = id, ast.IsExported(id)
					}
				}
			}
			mark(n.Doc, Doc, exported, name)
		case *ast.TypeSpec:
			typ = n.Name.Name
			mark(n.Doc, Doc, ast.IsExported(typ), typ)
			mark(n.Comment, Line, ast.IsExported(typ), typ)
		case *ast.ValueSpec:
			name := n.Names[0].Name
			mark(n.Doc, Doc, ast.IsExported(name), name)
			mark(n.Comment, Line, ast.IsExported(name), name)
		case *ast.ImportSpec:
			mark(n.Comment, Line, false, n.Path.Value)
		case *ast.Field:
			name := ""
			if len(n.Names) > 0 {
				name = n.Names[0].Name
			}
			exported := ast.IsExported(typ) && (name == "" || ast.IsExported(name))
			mark(n.Doc, Doc, exported, typ+"."+name)
			mark(n.Comment, Line, exported, typ+"."+name)
		}
		return true
	})
	out := make([]Comment, 0, len(f.Comments))
	for _, cg := range f.Comments {
		c, ok := kind[cg]
		if !ok {
			c = Comment{cg, Other, ""}
		}
		for _, b := range bodies {
			if cg.Pos() > b.body.Lbrace && cg.End() < b.body.Rbrace {
				c.Kind, c.Decl = Body, b.name
			}
		}
		switch {
		case allDirectives(cg):
			c.Kind = Directive
		case cg == f.Doc:
			c.Kind = PackageDoc
		}
		out = append(out, c)
	}
	return out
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
