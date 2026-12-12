package jack

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// buildJACKVST3StateFixture builds a real VST3 plugin that stores separate
// component and controller state. The JACK state helpers are exercised through
// format/vst3 instead of hand-written streams so that the component/controller
// split matches the code used by the JACK client.
func buildJACKVST3StateFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	compiler := os.Getenv("CXX")
	if compiler == "" {
		compiler = "g++"
	}
	compiler, err := exec.LookPath(compiler)
	if err != nil {
		t.Skipf("C++ compiler is not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "gain.vst3")
	cmd := exec.Command(compiler, "-std=c++17", "-shared", "-fPIC", "-O0",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func openVST3StateFixture(t *testing.T) *vst3host.Instance {
	t.Helper()
	inst, err := vst3host.Open(buildJACKVST3StateFixture(t), vst3host.OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if err := inst.Activate(48000, 32, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	return inst
}

func processVST3Block(t *testing.T, inst *vst3host.Instance) {
	t.Helper()
	inputs := make([][]float32, inst.AudioInputs())
	for i := range inputs {
		inputs[i] = make([]float32, 4)
	}
	outputs := make([][]float32, inst.AudioOutputs())
	for i := range outputs {
		outputs[i] = make([]float32, 4)
	}
	if _, err := inst.ProcessFloat(4, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
}

func changeVST3State(t *testing.T, inst *vst3host.Instance) vst3host.State {
	t.Helper()
	if !inst.SetParameterValue(0, 0.9) {
		t.Fatal("SetParameterValue(0) = false")
	}
	if !inst.SetParameterValue(1, 0.0) {
		t.Fatal("SetParameterValue(1) = false")
	}
	// The controller sees the parameters immediately and the component
	// records the gain after one process call.
	processVST3Block(t, inst)
	state, err := inst.State()
	if err != nil {
		t.Fatalf("State after changes: %v", err)
	}
	return state
}

func TestVST3StatePartsRoundTrip(t *testing.T) {
	inst := openVST3StateFixture(t)

	before, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(before.Component) == 0 || len(before.Controller) == 0 {
		t.Fatalf("state halves are empty: component=%d controller=%d",
			len(before.Component), len(before.Controller))
	}

	parts, err := vst3StateParts(inst)
	if err != nil {
		t.Fatalf("vst3StateParts: %v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("vst3StateParts returned %d parts, want component and controller", len(parts))
	}
	if parts[0].Name != "component" || parts[1].Name != "controller" {
		t.Fatalf("vst3StateParts names = %q/%q, want component/controller",
			parts[0].Name, parts[1].Name)
	}
	if !bytes.Equal(parts[0].Data, before.Component) {
		t.Error("component part differs from Instance.State")
	}
	if !bytes.Equal(parts[1].Data, before.Controller) {
		t.Error("controller part differs from Instance.State")
	}

	// Exercise the complete file path, including an unknown part that a
	// newer writer may add. Unknown parts are ignored for forward
	// compatibility as long as a known half is present.
	statePath := filepath.Join(t.TempDir(), "state.bin")
	fileParts := append([]jackStatePart{{Name: "future", Data: []byte{1}}}, parts...)
	if err := writeJACKState(statePath, vst3host.Format, fileParts); err != nil {
		t.Fatalf("writeJACKState: %v", err)
	}
	readParts, err := readJACKState(statePath, vst3host.Format)
	if err != nil {
		t.Fatalf("readJACKState: %v", err)
	}

	changed := changeVST3State(t, inst)
	if bytes.Equal(changed.Component, before.Component) {
		t.Error("component state did not change")
	}
	if bytes.Equal(changed.Controller, before.Controller) {
		t.Error("controller state did not change")
	}

	if err := applyVST3State(inst, readParts); err != nil {
		t.Fatalf("applyVST3State: %v", err)
	}
	restored, err := inst.State()
	if err != nil {
		t.Fatalf("State after restore: %v", err)
	}
	if !bytes.Equal(restored.Component, before.Component) {
		t.Error("component state was not restored")
	}
	if !bytes.Equal(restored.Controller, before.Controller) {
		t.Error("controller state was not restored")
	}
	if got, ok := inst.ParameterValue(0); !ok || got != 0.5 {
		t.Errorf("ParameterValue(0) after restore = %v/%v, want 0.5/true", got, ok)
	}
	if got, ok := inst.ParameterValue(1); !ok || got != 1.0 {
		t.Errorf("ParameterValue(1) after restore = %v/%v, want 1/true", got, ok)
	}
}

func TestVST3StatePartsRequireKnownHalf(t *testing.T) {
	inst := openVST3StateFixture(t)

	before, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	for _, test := range []struct {
		name  string
		parts []jackStatePart
	}{
		{"unknown only", []jackStatePart{{Name: "bogus", Data: []byte{1}}}},
		{"empty component", []jackStatePart{{Name: "component"}}},
		{"empty controller", []jackStatePart{{Name: "controller"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := applyVST3State(inst, test.parts); err == nil {
				t.Fatal("applyVST3State accepted an invalid state")
			}
			after, err := inst.State()
			if err != nil {
				t.Fatalf("State after rejected restore: %v", err)
			}
			if !bytes.Equal(after.Component, before.Component) || !bytes.Equal(after.Controller, before.Controller) {
				t.Error("a rejected state changed the plugin state")
			}
		})
	}
	if err := applyVST3State(inst, nil); err != nil {
		t.Errorf("applyVST3State(nil) = %v, want nil", err)
	}
}

func TestVST3StatePartsApplySingleHalf(t *testing.T) {
	inst := openVST3StateFixture(t)

	before, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	parts, err := vst3StateParts(inst)
	if err != nil {
		t.Fatalf("vst3StateParts: %v", err)
	}

	changed := changeVST3State(t, inst)
	if err := applyVST3State(inst, []jackStatePart{parts[0]}); err != nil {
		t.Fatalf("applyVST3State(component only): %v", err)
	}
	afterComponent, err := inst.State()
	if err != nil {
		t.Fatalf("State after component restore: %v", err)
	}
	if !bytes.Equal(afterComponent.Component, before.Component) {
		t.Error("component state was not restored")
	}
	// A VST3 component restore also forwards setComponentState to the edit
	// controller, so the controller half may change even without a
	// controller part. Only the targeted half is asserted here.

	// Make the component differ again, then restore only the controller.
	changed = changeVST3State(t, inst)
	if err := applyVST3State(inst, []jackStatePart{parts[1]}); err != nil {
		t.Fatalf("applyVST3State(controller only): %v", err)
	}
	afterController, err := inst.State()
	if err != nil {
		t.Fatalf("State after controller restore: %v", err)
	}
	if !bytes.Equal(afterController.Component, changed.Component) {
		t.Error("component state changed during a controller-only restore")
	}
	if !bytes.Equal(afterController.Controller, before.Controller) {
		t.Error("controller state was not restored")
	}
	if got, ok := inst.ParameterValue(0); !ok || got != 0.5 {
		t.Errorf("ParameterValue(0) after controller restore = %v/%v, want 0.5/true", got, ok)
	}
}

func TestVST3StatePartsRejectsClosedInstance(t *testing.T) {
	inst := openVST3StateFixture(t)
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := vst3StateParts(inst); err == nil {
		t.Fatal("vst3StateParts accepted a closed instance")
	}
}
