package vst3plugin

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestEveryCgoExportHasPanicRecovery reads bridge.go and requires every
// //export function to route through bridgeValue, bridgeVoid or panicguard.
// The behaviour tests cover the helpers; this test catches a newly added
// export that calls a Bridge method directly and bypasses the recovery.
func TestEveryCgoExportHasPanicRecovery(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "bridge.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse bridge.go: %v", err)
	}
	guards := []string{"bridgeValue", "bridgeVoid", "panicguard"}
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
	// There are 47 goVST3* exports in bridge.go. Keep the count close to the
	// real number so a parser regression does not silently pass this test.
	if checked != 47 {
		t.Fatalf("checked %d exports, want 47", checked)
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
