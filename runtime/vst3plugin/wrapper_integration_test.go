package vst3plugin_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

func buildVST3WrapperIntegration(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping c-shared and native fixture builds in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not available: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "plugwith-vst3.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", out,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}
	return out
}

func buildVST3GainInnerIntegration(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping c-shared and native fixture builds in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "inner.vst3")
	cmd := exec.Command(cxx,
		"-std=c++17", "-shared", "-fPIC",
		"-I", filepath.Join(root, "lib", "vst3", "include"),
		"-o", out,
		filepath.Join(root, "lib", "vst3", "testdata", "gain.cpp"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func clearVST3WrapperEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"PLUGWITH_VST3_PLUGIN",
		"PLUGWITH_VST3_PLUGIN_ID",
		"PLUGWITH_VST3_CONFIG",
		"PLUGWITH_VST3_NAME",
		"PLUGWITH_VST3_VENDOR",
		"PLUGWITH_VST3_PRODUCT",
	} {
		t.Setenv(key, "")
	}
}

func TestVST3WrapperStateMultipleInstancesAndEditor(t *testing.T) {
	inner := buildVST3GainInnerIntegration(t)
	wrapper := buildVST3WrapperIntegration(t)
	clearVST3WrapperEnvironment(t)
	t.Setenv("PLUGWITH_VST3_PLUGIN", inner)

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if _, err := vst3host.Probe(wrapper); err != nil {
		t.Fatalf("Probe: %v", err)
	}

	instA, err := vst3host.Open(wrapper, vst3host.OpenOptions{})
	if err != nil {
		t.Fatalf("Open first instance: %v", err)
	}
	defer instA.Close()
	instB, err := vst3host.Open(wrapper, vst3host.OpenOptions{})
	if err != nil {
		t.Fatalf("Open second instance: %v", err)
	}
	defer instB.Close()

	if got := instA.ParameterCount(); got != 4 {
		t.Fatalf("ParameterCount = %d, want 4", got)
	}
	param, ok := instA.Parameter(0)
	if !ok {
		t.Fatal("Parameter(0) is unavailable")
	}
	paramID := param.ID
	valueA, ok := instA.ParameterValue(paramID)
	if !ok || valueA != 0.5 {
		t.Fatalf("initial parameter = %v/%v, want 0.5/true", valueA, ok)
	}
	if !instA.SetParameterValue(paramID, 0.25) {
		t.Fatal("SetParameterValue(first) failed")
	}
	if value, ok := instA.ParameterValue(paramID); !ok || value != 0.25 {
		t.Errorf("first instance parameter = %v/%v, want 0.25/true", value, ok)
	}
	if value, ok := instB.ParameterValue(paramID); !ok || value != 0.5 {
		t.Errorf("second instance parameter = %v/%v, want the independent default 0.5/true", value, ok)
	}

	state, err := instA.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(state.Component) == 0 {
		t.Fatal("wrapper state has no component half")
	}
	if !instA.SetParameterValue(paramID, 0.75) {
		t.Fatal("SetParameterValue(changed) failed")
	}
	if err := instA.SetState(state); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if value, ok := instA.ParameterValue(paramID); !ok || value != 0.25 {
		t.Errorf("parameter after state restore = %v/%v, want 0.25/true", value, ok)
	}
	if value, ok := instB.ParameterValue(paramID); !ok || value != 0.5 {
		t.Errorf("second instance changed during the first instance restore: %v/%v", value, ok)
	}

	if err := instA.SetState(vst3host.State{Component: []byte("not a valid wrapper state")}); err == nil {
		t.Fatal("SetState accepted malformed wrapper state")
	}
	if value, ok := instA.ParameterValue(paramID); !ok || value != 0.25 {
		t.Errorf("parameter after rejected state = %v/%v, want the unchanged 0.25/true", value, ok)
	}

	if !instA.Info.HasEditor || !instA.HasEditor() {
		t.Error("wrapper does not expose the inner VST3 editor")
	}
	if err := instA.CreateView(); err != nil {
		t.Fatalf("CreateView: %v", err)
	}
	if width, height, ok := instA.ViewSize(); !ok || width <= 0 || height <= 0 {
		t.Errorf("ViewSize = %dx%d/%v, want a usable view", width, height, ok)
	}
	instA.DestroyView()
}
