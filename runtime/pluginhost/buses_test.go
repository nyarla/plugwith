package pluginhost

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// buildVST3MultiBusFixture builds the same multi-bus VST3 fixture that
// format/vst3 uses. The adapter is expected to flatten its three input
// channels and two output channels into Description.
func buildVST3MultiBusFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	cxx := os.Getenv("CXX")
	if cxx == "" {
		cxx = "g++"
	}
	cxxPath, err := exec.LookPath(cxx)
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "gain-multibus.vst3")
	cmd := exec.Command(cxxPath,
		"-std=c++17", "-shared", "-fPIC",
		"-DPW_VST3_FIXTURE_MULTI_BUS=1",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the multi-bus VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func TestVST3HostedFlattensBuses(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	host, err := newVST3Hosted(buildVST3MultiBusFixture(t), "", OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
	})
	if err != nil {
		t.Fatalf("newVST3Hosted: %v", err)
	}
	defer host.Close()

	desc := host.Describe()
	// The fixture exposes main 2ch + aux 1ch audio inputs and 2ch audio
	// outputs across several buses. Hosted has no bus vocabulary, so the
	// wrapper sees only the flattened totals.
	if desc.Inputs != 3 || desc.Outputs != 2 {
		t.Errorf("flattened I/O = %d/%d, want 3/2", desc.Inputs, desc.Outputs)
	}
	if !host.CanReceiveMIDI() || !host.CanSendMIDI() {
		t.Errorf("flattened MIDI = receive:%v send:%v, want both", host.CanReceiveMIDI(), host.CanSendMIDI())
	}
}
