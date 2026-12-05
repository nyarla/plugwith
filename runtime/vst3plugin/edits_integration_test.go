package vst3plugin_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	vst3 "github.com/nyarla/plugwith/lib/vst3"
)

// TestVST3WrapperReturnsInnerAutomationAsParameterChanges loads the real
// c-shared wrapper with a VST2 inner plugin that raises a complete edit
// gesture from its process callback on every block. The component path must
// return only audioMasterAutomate as output parameter changes; beginEdit,
// endEdit and updateDisplay stay in the controller queue.
//
// This test covers the component/process half of V2-11. The controller half
// (delivering the retained gestures to IComponentHandler) needs an attached
// editor and a test handler that records beginEdit/endEdit; it is covered by
// the queue routing tests in edits_test.go. The old shared queue also passed
// the output-changes assertions here, so do not treat this test alone as a
// regression test for the consumed gestures.
func TestVST3WrapperReturnsInnerAutomationAsParameterChanges(t *testing.T) {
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

	// VST3 instances must be created and destroyed on the same OS thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	infos, err := vst3.Probe(wrapper, vst3.Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d classes, want 1", len(infos))
	}
	if infos[0].Class.Name != "Edit Events" || infos[0].Inputs != 2 || infos[0].Outputs != 2 {
		t.Fatalf("probe info = %+v", infos[0])
	}

	module, err := vst3.Open(wrapper, vst3.Options{})
	if err != nil {
		t.Fatalf("Open module: %v", err)
	}
	defer module.Close()

	t.Run("one gesture per block", func(t *testing.T) {
		// VST3 instances must be created, processed and destroyed on the
		// same OS thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		inst, err := module.Open("", vst3.OpenOptions{})
		if err != nil {
			t.Fatalf("Open instance: %v", err)
		}
		defer inst.Close()
		info := inst.Info()
		if info.Inputs != 2 || info.Outputs != 2 {
			t.Fatalf("audio channels = %d in / %d out", info.Inputs, info.Outputs)
		}
		if inst.ParameterCount() != 1 {
			t.Fatalf("ParameterCount = %d, want 1", inst.ParameterCount())
		}
		if err := inst.Activate(48000, 64, vst3.SampleFloat32); err != nil {
			t.Fatalf("Activate: %v", err)
		}
		defer inst.Deactivate()

		in := [][]float32{make([]float32, 64), make([]float32, 64)}
		out := [][]float32{make([]float32, 64), make([]float32, 64)}
		for channel := range in {
			for frame := range in[channel] {
				in[channel][frame] = float32(channel*100 + frame)
			}
		}

		wantValues := []float64{0.5, 0.75, 1, 0.25, 0.5}
		for block, want := range wantValues {
			out[0][0] = -1
			events, err := inst.ProcessFloat(64, in, out, nil)
			if err != nil {
				t.Fatalf("ProcessFloat block %d: %v", block, err)
			}
			if len(events) != 0 {
				t.Fatalf("block %d output events = %+v, want none", block, events)
			}
			if out[0][0] != 0 || out[1][63] != 163 {
				t.Fatalf("block %d output = %v/%v", block, out[0][0], out[1][63])
			}
			changes := inst.OutputParameterChanges()
			if len(changes) != 1 {
				t.Fatalf("block %d output parameter changes = %+v, want 1 automation change", block, changes)
			}
			if changes[0].ID != 0 || changes[0].Value != want {
				t.Fatalf("block %d change = %+v, want id 0 value %v", block, changes[0], want)
			}
			if changes[0].SampleOffset != 0 {
				t.Fatalf("block %d sample offset = %d, want 0", block, changes[0].SampleOffset)
			}
			// A performEdit from the controller is a different delivery
			// path. The inner plugin raises beginEdit/endEdit/updateDisplay
			// on every block, but none of them may turn into automation or a
			// duplicate performEdit.
			if edits := inst.TakeParameterChanges(); len(edits) != 0 {
				t.Fatalf("block %d controller edits = %+v, want none", block, edits)
			}
		}
	})

	t.Run("many blocks keep returning one automation", func(t *testing.T) {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		inst, err := module.Open("", vst3.OpenOptions{})
		if err != nil {
			t.Fatalf("Open instance: %v", err)
		}
		defer inst.Close()
		if err := inst.Activate(48000, 64, vst3.SampleFloat32); err != nil {
			t.Fatalf("Activate: %v", err)
		}
		defer inst.Deactivate()

		in := [][]float32{make([]float32, 64), make([]float32, 64)}
		out := [][]float32{make([]float32, 64), make([]float32, 64)}
		for block := 0; block < 128; block++ {
			if _, err := inst.ProcessFloat(64, in, out, nil); err != nil {
				t.Fatalf("ProcessFloat block %d: %v", block, err)
			}
			changes := inst.OutputParameterChanges()
			if len(changes) != 1 {
				t.Fatalf("block %d output parameter changes = %+v, want 1", block, changes)
			}
			if changes[0].ID != 0 {
				t.Fatalf("block %d change id = %d, want 0", block, changes[0].ID)
			}
		}
	})
}
