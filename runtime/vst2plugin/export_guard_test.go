package vst2plugin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestEveryCgoExportHasPanicRecovery reads bridge.go and requires every
// //export function to route through the panic guard. The behaviour tests
// cover the helpers; this test catches a newly added export that calls
// plugin.dispatch or a Hosted method directly.
func TestEveryCgoExportHasPanicRecovery(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "bridge.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse bridge.go: %v", err)
	}
	guards := []string{
		"panicguard",
		"dispatchWithRecovery",
		"processFloatWithRecovery",
		"processDoubleWithRecovery",
		"setParameterWithRecovery",
		"getParameterWithRecovery",
	}
	checked := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Doc == nil || fn.Body == nil {
			continue
		}
		if !hasExportComment(fn.Doc) {
			continue
		}
		checked++
		if !bodyUsesAny(fn.Body, guards) {
			t.Errorf("export %s does not call a panic guard", fn.Name.Name)
		}
	}
	if checked != 6 {
		t.Fatalf("checked %d exports, want 6", checked)
	}
}

func hasExportComment(doc *ast.CommentGroup) bool {
	for _, comment := range doc.List {
		if strings.HasPrefix(comment.Text, "//export ") {
			return true
		}
	}
	return false
}

func bodyUsesAny(body *ast.BlockStmt, names []string) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		ident, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		for _, name := range names {
			if ident.Name == name {
				found = true
				return false
			}
		}
		return true
	})
	return found
}
