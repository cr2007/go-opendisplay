package commentlint

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

var conditionLimit = limit{
	file: "testdata/conditions.txt",
	env:  "UPDATE_CONDITION_BASELINE",
	noun: "compound conditions",
	hint: "Give each a named boolean that states its rule (AGENTS.md, Conditions)",
}

// TestConditionRatchet fails on a new if or case condition with three or
// more parts, or with && and || mixed.
func TestConditionRatchet(t *testing.T) {
	found := walkRepo(t, func(f *ast.File, fset *token.FileSet, rel string, _ bool) []string {
		var out []string
		ast.Inspect(f, func(n ast.Node) bool {
			if cond := conditionOf(n); cond != nil && compound(cond) {
				out = append(out, fmt.Sprintf("%s:%d", rel, fset.Position(cond.Pos()).Line))
			}
			return true
		})
		return out
	})
	ratchet(t, found, conditionLimit)
}

// conditionOf gives the condition of an if statement or of a case with one
// expression, or nil.
func conditionOf(n ast.Node) ast.Expr {
	switch s := n.(type) {
	case *ast.IfStmt:
		return s.Cond
	case *ast.CaseClause:
		if len(s.List) == 1 {
			return s.List[0]
		}
	}
	return nil
}

// compound reports if e joins three or more parts with && or ||, or mixes
// the two operators.
func compound(e ast.Expr) bool {
	ops := map[token.Token]bool{}
	return parts(e, ops) >= 3 || len(ops) == 2
}

// parts counts the operands of the && and || chain at the top of e. A
// negated group adds its parts to the chain.
func parts(e ast.Expr, ops map[token.Token]bool) int {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return parts(x.X, ops)
	case *ast.UnaryExpr:
		if _, group := x.X.(*ast.ParenExpr); group && x.Op == token.NOT {
			return parts(x.X, ops)
		}
	case *ast.BinaryExpr:
		if x.Op == token.LAND || x.Op == token.LOR {
			ops[x.Op] = true
			return parts(x.X, ops) + parts(x.Y, ops)
		}
	}
	return 1
}

func TestCompound(t *testing.T) {
	cases := map[string]bool{
		"a && b":            false,
		"a && b && c":       true,
		"a || b && c":       true,
		"!(a || b) && c":    true,
		"(a)":               false,
		"f(a && b, c && d)": false,
		"x == 1 || y == 2":  false,
		"!(a && b)":         false,
	}
	for src, want := range cases {
		e, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(src, err)
		}
		if got := compound(e); got != want {
			t.Errorf("compound(%s) = %v, want %v", src, got, want)
		}
	}
}
