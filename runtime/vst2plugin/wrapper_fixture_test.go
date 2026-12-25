package vst2plugin_test

import (
	"errors"
	"os"
	"testing"

	"github.com/nyarla/plugwith/internal/wrapperfixture"
)

func TestMain(m *testing.M) {
	code := m.Run()
	wrapperfixture.Cleanup()
	os.Exit(code)
}

func buildVST2Wrapper(t *testing.T) string {
	t.Helper()
	path, err := wrapperfixture.BuildVST2()
	if err != nil {
		if errors.Is(err, wrapperfixture.ErrGoToolUnavailable) {
			t.Skipf("%v", err)
		}
		t.Fatalf("%v", err)
	}
	// Each test gets its own path so sidecar configuration and loaded library
	// state stay isolated even though the shared library is compiled once.
	copied, err := wrapperfixture.Copy(path, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return copied
}
