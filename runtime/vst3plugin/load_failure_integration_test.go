package vst3plugin_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// TestVST3WrapperRejectsInnerLoadFailure follows the real factory → component
// path. The probe opens a template instance for a missing inner plugin, the
// first component adopts it, and initialize must fail instead of presenting
// the pass-through as the requested plugin (V3-05).
func TestVST3WrapperRejectsInnerLoadFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the c-shared build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("the native wrapper build is not available on %s", runtime.GOOS)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not available: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "plugwith-vst3.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", wrapper,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}

	missing := filepath.Join(dir, "missing.vst3")
	t.Setenv("PLUGWITH_VST3_PLUGIN", missing)
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")
	t.Setenv("PLUGWITH_VST3_NAME", "")
	t.Setenv("PLUGWITH_VST3_VENDOR", "")
	t.Setenv("PLUGWITH_VST3_PRODUCT", "")

	// The factory description already runs globalDescription, which opens the
	// template inner plugin. Opening an instance must fail instead of
	// presenting the pass-through fallback (V3-05).
	inst, err := vst3host.Open(wrapper, vst3host.OpenOptions{})
	if err == nil {
		inst.Close()
		t.Fatal("Open succeeded although the inner plugin could not be loaded")
	}
	if !strings.Contains(err.Error(), "initialize") {
		t.Fatalf("Open error = %v, want the component initialize failure", err)
	}
}
