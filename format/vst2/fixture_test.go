package vst2

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/lib/vst2"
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
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	name := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	out := filepath.Join(t.TempDir(), name+vst2.FileExtension)
	cmd := exec.Command(ccPath, "-shared", "-fPIC", "-o", out, filepath.Join("testdata", source))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build fixture %s: %v\n%s", source, err, b)
	}
	return out
}
