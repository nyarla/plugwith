package vst2

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/internal/vst2fixture"
)

// buildFixture compiles testdata/gain.c into a native VST2 plugin and
// returns its path. Building a native plugin (instead of using a Go one)
// keeps the test close to how real plugins are loaded.
func buildFixture(t *testing.T) string {
	t.Helper()
	return buildSharedLibrary(t, "gain.c")
}

// buildSharedLibrary compiles one of the testdata sources into a shared
// library with the platform VST2 extension.
func buildSharedLibrary(t *testing.T, source string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	if _, err := vst2fixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	name := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	out, err := vst2fixture.Build(vst2fixture.Spec{
		Name:   name,
		Source: filepath.Join("format", "vst2", "testdata", source),
	})
	if err != nil {
		t.Fatalf("failed to build fixture %s: %v", source, err)
	}
	return out
}

// copyFixtureForTest copies a cached fixture into a test-owned directory.
// Shared fixture paths are read-only; tests that create sibling files must
// operate on a copy.
func copyFixtureForTest(t *testing.T, src string) string {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), filepath.Base(src))
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}
