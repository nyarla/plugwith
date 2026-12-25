package vst2

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestHostCallbackBridgeHasPanicRecovery keeps the C-to-Go host callback on
// the same recovery path as the wrapper exports. A panic that reaches the cgo
// boundary would abort the host process.
func TestHostCallbackBridgeHasPanicRecovery(t *testing.T) {
	t.Parallel()
	file, err := parser.ParseFile(token.NewFileSet(), "host_export.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse host_export.go: %v", err)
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
		if !bodyUsesIdentifier(fn.Body, "panicguard") {
			t.Errorf("export %s does not call panicguard", fn.Name.Name)
		}
	}
	if checked != 1 {
		t.Fatalf("checked %d exports, want 1", checked)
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

func bodyUsesIdentifier(body *ast.BlockStmt, name string) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		ident, ok := node.(*ast.Ident)
		if ok && ident.Name == name {
			found = true
			return false
		}
		return true
	})
	return found
}
