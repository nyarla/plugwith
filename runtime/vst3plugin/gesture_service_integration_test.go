package vst3plugin_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	vst3 "github.com/nyarla/plugwith/lib/vst3"
)

// TestVST3WrapperDeliversControllerGesturesWithoutEditor verifies X-20 end to
// end: the inner VST2 fixture raises beginEdit / endEdit from its process
// callback, and the wrapper must forward them through IComponentHandler even
// though the outer host never opens an editor (and therefore never calls the
// view timer).
func TestVST3WrapperDeliversControllerGesturesWithoutEditor(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping c-shared and native fixture builds in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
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
	inner := filepath.Join(dir, "edit_events.so")
	build(t, cc, "-shared", "-fPIC", "-o", inner,
		filepath.Join(root, "runtime", "vst3plugin", "testdata", "edit_events.c"))

	wrapper := filepath.Join(dir, "plugwith-vst3.so")
	buildCmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", wrapper,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	buildCmd.Dir = root
	if output, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}

	t.Setenv("PLUGWITH_VST3_PLUGIN", inner)
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")
	t.Setenv("PLUGWITH_VST3_NAME", "")
	t.Setenv("PLUGWITH_VST3_VENDOR", "")
	t.Setenv("PLUGWITH_VST3_PRODUCT", "")

	// VST3 instances must be created, processed and destroyed on one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	module, err := vst3.Open(wrapper, vst3.Options{})
	if err != nil {
		t.Fatalf("Open module: %v", err)
	}
	defer module.Close()

	inst, err := module.Open("", vst3.OpenOptions{})
	if err != nil {
		t.Fatalf("Open instance: %v", err)
	}
	defer inst.Close()
	if info := inst.Info(); info.Inputs != 2 || info.Outputs != 2 {
		t.Fatalf("audio channels = %d in / %d out", info.Inputs, info.Outputs)
	}
	if err := inst.Activate(48000, 64, vst3.SampleFloat32); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	defer inst.Deactivate()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for block := 0; block < 4; block++ {
		if _, err := inst.ProcessFloat(64, in, out, nil); err != nil {
			t.Fatalf("ProcessFloat block %d: %v", block, err)
		}
	}

	// No editor was opened. The wrapper's 16 ms service must flush the
	// controller queue on its own.
	deadline := time.Now().Add(3 * time.Second)
	var begins, ends int32
	for time.Now().Before(deadline) {
		begins, ends = inst.BeginEditCount(), inst.EndEditCount()
		if begins > 0 && ends > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("controller gestures were not delivered without an editor: beginEdit=%d endEdit=%d", begins, ends)
}
