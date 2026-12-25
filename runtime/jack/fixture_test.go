package jack

import (
	"os"
	"path/filepath"
	"testing"
)

// copyFixtureForTest copies a cached native fixture into a test-owned
// directory. Shared cache paths are read-only and some tests keep modules
// mapped or depend on a fresh module entry for the lifetime of the test.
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
