package vst3plugin_test

import (
	"errors"
	"os"
	"runtime"
	"testing"

	"github.com/nyarla/plugwith/internal/wrapperfixture"
)

func TestMain(m *testing.M) {
	code := m.Run()
	wrapperfixture.Cleanup()
	os.Exit(code)
}

func buildVST3Wrapper(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping c-shared and native fixture builds in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	path, err := wrapperfixture.BuildVST3()
	if err != nil {
		if errors.Is(err, wrapperfixture.ErrGoToolUnavailable) {
			t.Skipf("%v", err)
		}
		t.Fatalf("%v", err)
	}
	// Each test gets its own path so the c-shared wrapper's process-global
	// configuration state does not leak between tests.
	copied, err := wrapperfixture.Copy(path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return copied
}
