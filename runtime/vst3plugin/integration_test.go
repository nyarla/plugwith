package vst3plugin_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// TestVST3WrapperLoadsVST2Inner builds the c-shared wrapper and loads it with
// the VST3 host implementation in this repository. It exercises the real
// factory, component, controller and audio path rather than the Go bridge in
// isolation.
func TestVST3WrapperLoadsVST2Inner(t *testing.T) {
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
	inner := filepath.Join(dir, "gain.so")
	build(t, cc, "-shared", "-fPIC", "-o", inner,
		filepath.Join(root, "format", "vst2", "testdata", "gain.c"))

	wrapper := filepath.Join(dir, "plugwith-vst3.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", wrapper,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}

	t.Setenv("PLUGWITH_VST3_PLUGIN", inner)
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")
	t.Setenv("PLUGWITH_VST3_NAME", "")
	t.Setenv("PLUGWITH_VST3_VENDOR", "")
	t.Setenv("PLUGWITH_VST3_PRODUCT", "")

	infos, err := vst3host.Probe(wrapper)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d classes, want 1", len(infos))
	}
	if infos[0].PluginName != "Gain" || infos[0].Inputs != 2 || infos[0].Outputs != 2 {
		t.Fatalf("probe info = %+v", infos[0])
	}

	inst, err := vst3host.Open(wrapper, vst3host.OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if inst.AudioInputs() != 2 || inst.AudioOutputs() != 2 {
		t.Fatalf("audio channels = %d in / %d out", inst.AudioInputs(), inst.AudioOutputs())
	}
	if inst.ParameterCount() != 2 {
		t.Fatalf("ParameterCount = %d, want 2", inst.ParameterCount())
	}
	if _, ok := inst.Parameter(0); !ok {
		t.Fatal("Parameter(0) is unavailable")
	}
	if !inst.SetParameterValue(1, 1) {
		t.Fatal("SetParameterValue failed")
	}
	if value, ok := inst.ParameterValue(1); !ok || value != 1 {
		t.Errorf("ParameterValue(1) = %v (%v)", value, ok)
	}
	if err := inst.Activate(48000, 64, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	defer inst.Deactivate()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] = float32(ch*100 + i)
		}
	}
	if _, err := inst.ProcessFloat(64, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if out[0][0] != 0 || out[1][63] != 163 {
		t.Fatalf("output = %v/%v", out[0][0], out[1][63])
	}

	inst.Deactivate()
	if err := inst.Activate(48000, 64, true); err != nil {
		t.Fatalf("Activate double: %v", err)
	}
	doubleIn := [][]float64{make([]float64, 64), make([]float64, 64)}
	doubleOut := [][]float64{make([]float64, 64), make([]float64, 64)}
	for ch := range doubleIn {
		for i := range doubleIn[ch] {
			doubleIn[ch][i] = float64(ch*100 + i)
		}
	}
	if _, err := inst.ProcessDouble(64, doubleIn, doubleOut, nil); err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	if doubleOut[0][0] != 0 || doubleOut[1][63] != 163 {
		t.Fatalf("double output = %v/%v", doubleOut[0][0], doubleOut[1][63])
	}
}

func build(t *testing.T, compiler string, args ...string) {
	t.Helper()
	cmd := exec.Command(compiler, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build failed: %v\n%s", err, output)
	}
}

// TestVST3WrapperSubstitutesVersionForInnerWithoutVersion guards X-13: the
// wrapper must not decode its byte-packed VST2 vendor version as a decimal
// version when the inner CLAP plugin has no version string. The shim supplies
// its 1.0.0 default instead of producing a negative decimal string.
func TestVST3WrapperSubstitutesVersionForInnerWithoutVersion(t *testing.T) {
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
	inner := filepath.Join(dir, "gain.clap")
	build(t, cc, "-std=c11", "-shared", "-fPIC",
		"-DPWCLAP_NO_VERSION=1",
		"-I", filepath.Join(root, "lib", "clap", "include"),
		"-o", inner,
		filepath.Join(root, "lib", "clap", "testdata", "gain.c"),
		"-lm")

	wrapper := filepath.Join(dir, "plugwith-vst3.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", wrapper,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}

	t.Setenv("PLUGWITH_VST3_PLUGIN", inner)
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")
	t.Setenv("PLUGWITH_VST3_NAME", "")
	t.Setenv("PLUGWITH_VST3_VENDOR", "")
	t.Setenv("PLUGWITH_VST3_PRODUCT", "")

	infos, err := vst3host.Probe(wrapper)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d classes, want 1", len(infos))
	}
	if infos[0].Version != "1.0.0" {
		t.Errorf("wrapper version = %q, want the shim default 1.0.0", infos[0].Version)
	}
}
