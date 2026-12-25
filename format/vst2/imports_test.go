package vst2

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVST2ImplementationUsesLocalLibrary guards the migration away from a
// direct dependency on pipelined.dev/audio/vst2. The local lib/vst2 package is
// the only place allowed to import the upstream vocabulary package; every
// format, runtime, GUI and command package must use lib/vst2 instead.
func TestVST2ImplementationUsesLocalLibrary(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skipf("not running in the plugwith source tree: %v", err)
	}

	var offenders []string
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			name := entry.Name()
			switch {
			case name == ".git", name == "vendor", name == "node_modules":
				return fs.SkipDir
			case path == filepath.Join(root, "lib", "vst2"):
				// The local library owns the upstream aliases.
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			if spec.Path.Value == `"pipelined.dev/audio/vst2"` {
				rel, _ := filepath.Rel(root, path)
				offenders = append(offenders, rel)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking source tree: %v", err)
	}
	if len(offenders) > 0 {
		t.Fatalf("direct pipelined.dev/audio/vst2 imports outside lib/vst2: %s",
			strings.Join(offenders, ", "))
	}
}
