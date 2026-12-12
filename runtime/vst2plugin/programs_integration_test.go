package vst2plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/lib/vst2"
	"pipelined.dev/signal"
)

// buildVST3ProgramFixtureForVST2Wrapper builds an inner VST3 plugin with a
// program list and a program change parameter. The VST2 wrapper hosts it and
// exposes the programs through AEffect.
func buildVST3ProgramFixtureForVST2Wrapper(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "programs.vst3")
	cmd := exec.Command(cxx,
		"-std=c++17", "-shared", "-fPIC",
		"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func TestVST2WrapperExposesVST3Programs(t *testing.T) {
	inner := buildVST3ProgramFixtureForVST2Wrapper(t)
	wrapper := buildVST2Wrapper(t)

	// The VST2 wrapper's Go runtime may not observe t.Setenv after the
	// c-shared library was loaded (X-28). Use the sidecar file, which is
	// resolved from the library path instead.
	if err := os.WriteFile(wrapper+".conf", []byte("plugin = "+inner+"\n"), 0o644); err != nil {
		t.Fatalf("write the wrapper sidecar: %v", err)
	}
	t.Setenv("PLUGWITH_VST2_PLUGIN", "")
	t.Setenv("PLUGWITH_VST2_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST2_CONFIG", "")
	t.Setenv("PLUGWITH_VST2_NAME", "")
	t.Setenv("PLUGWITH_VST2_VENDOR", "")
	t.Setenv("PLUGWITH_VST2_PRODUCT", "")

	inst, err := vst2host.Open(wrapper, vst2host.Options{
		SampleRate: signal.Frequency(48000),
		BufferSize: 64,
	})
	if err != nil {
		t.Fatalf("open the VST2 wrapper: %v", err)
	}
	defer inst.Close()
	plugin := inst.Plugin()
	if plugin == nil {
		t.Fatal("wrapper returned a nil VST2 plugin")
	}

	if got := plugin.NumPrograms(); got != 2 {
		t.Errorf("NumPrograms = %d, want 2", got)
	}
	if got := plugin.ProgramName(0); got != "Init" {
		t.Errorf("ProgramName(0) = %q", got)
	}
	if got := plugin.ProgramName(1); got != "Loud" {
		t.Errorf("ProgramName(1) = %q", got)
	}
	if got := plugin.ProgramName(9); got != "" {
		t.Errorf("ProgramName(9) = %q, want empty", got)
	}
	if got := plugin.Program(); got != 0 {
		t.Errorf("Program = %d, want 0", got)
	}
	if got := plugin.CurrentProgramName(); got != "Init" {
		t.Errorf("CurrentProgramName = %q", got)
	}

	// VST2's effSetProgram carries the program number in the value
	// argument. Use both the host helper and a direct dispatch so the
	// argument convention is fixed by this regression test.
	plugin.SetProgram(1)
	if got := plugin.Program(); got != 1 {
		t.Errorf("Program after SetProgram = %d, want 1", got)
	}
	if got := plugin.CurrentProgramName(); got != "Loud" {
		t.Errorf("CurrentProgramName after SetProgram = %q", got)
	}

	plugin.Dispatch(vst2.PlugSetProgram, 0, 0, nil, 0)
	if got := plugin.Program(); got != 0 {
		t.Errorf("Program after direct effSetProgram(0) = %d, want 0", got)
	}
	plugin.Dispatch(vst2.PlugSetProgram, 1, 0, nil, 0)
	if got := plugin.Program(); got != 0 {
		t.Errorf("Program after effSetProgram with index-only argument = %d, want 0", got)
	}
}
