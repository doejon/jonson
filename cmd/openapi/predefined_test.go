package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// fails when an error is added to jonson's rpc.go but not to predefinedErrors
func TestPredefinedErrorsComplete(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "../../rpc.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, p := range predefinedErrors {
		listed["Err"+p.name] = true
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.VAR {
			continue
		}
		for _, s := range g.Specs {
			for _, n := range s.(*ast.ValueSpec).Names {
				if n.IsExported() && strings.HasPrefix(n.Name, "Err") && !listed[n.Name] {
					t.Errorf("jonson.%s is missing from predefinedErrors", n.Name)
				}
			}
		}
	}
}
