package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/internal/wrapperfixture"
)

func TestMain(m *testing.M) {
	code := m.Run()
	wrapperfixture.Cleanup()
	os.Exit(code)
}

func TestSharedLibraryExportsGetPluginFactory(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping c-shared build in short mode")
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not available: %v", err)
	}
	out, err := wrapperfixture.BuildVST3()
	if err != nil {
		if errors.Is(err, wrapperfixture.ErrGoToolUnavailable) {
			t.Skipf("%v", err)
		}
		t.Fatalf("%v", err)
	}
	cmd := exec.Command(goTool, "tool", "nm", out)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go tool nm: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), " T GetPluginFactory") {
		t.Fatalf("GetPluginFactory is missing from the shared library:\n%s", output)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("built library is missing: %v", err)
	}
}
