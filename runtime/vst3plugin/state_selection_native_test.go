package vst3plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// buildVST3StateFixture builds the minimal VST3 plugin used by the format
// tests. It is a real shared library, so a state chunk that tried to load a
// second copy would actually succeed; that makes the regression test
// meaningful.
func buildVST3StateFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	compiler, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("g++ not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "inner.vst3")
	cmd := exec.Command(compiler, "-shared", "-fPIC", "-std=c++17",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-o", out,
		filepath.Join("..", "..", "format", "vst3", "testdata", "minimal.cpp"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func copyPluginFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestBridgeSetStateKeepsTheLoadedVST3Plugin uses the real VST3 loader. A
// state chunk naming another copy of the plugin must not cause a reload.
func TestBridgeSetStateKeepsTheLoadedVST3Plugin(t *testing.T) {
	path := buildVST3StateFixture(t)
	dir := filepath.Dir(path)
	other := filepath.Join(dir, "other.vst3")
	copyPluginFile(t, path, other)

	inner, err := pluginhost.Open(pluginhost.Config{Plugin: path}, pluginhost.OpenOptions{
		SampleRate: 44100,
		BlockSize:  512,
	})
	if err != nil {
		t.Fatalf("pluginhost.Open: %v", err)
	}
	t.Cleanup(func() { _ = inner.Close() })

	b, logs := newStateTestBridge(t, config{Plugin: path}, inner)
	if !b.SetState(vst3StateFor(t, config{Plugin: path}, []stateParam{{Index: 0, Value: 0.25}}, nil)) {
		t.Fatalf("SetState rejected the configured plugin: %q", logs.String())
	}
	if output := logs.String(); output != "" {
		t.Errorf("a matching state logged %q, want no message", output)
	}

	logs.Reset()
	if b.SetState(vst3StateFor(t, config{
		Plugin:  other,
		Name:    "Hijacked",
		Vendor:  "Mallory",
		Product: "Payload",
	}, []stateParam{{Index: 0, Value: 0.9}}, []byte{1, 2, 3})) {
		t.Fatal("SetState accepted a state for a different inner plugin")
	}
	if b.host != inner {
		t.Fatal("SetState replaced the loaded VST3 plugin")
	}
	if b.cfg.Plugin != path {
		t.Errorf("configured plugin = %q, want %q", b.cfg.Plugin, path)
	}
	if b.cfg.Name != "" {
		t.Errorf("display name = %q, want the unchanged empty value", b.cfg.Name)
	}
	message := logs.String()
	if !strings.Contains(message, "refusing to restore state for a different inner plugin") {
		t.Fatalf("log = %q, want a refusal", message)
	}
	if !strings.Contains(message, other) {
		t.Errorf("log = %q, want it to name %q", message, other)
	}
	if strings.Contains(message, "cannot restore inner plugin state") {
		t.Errorf("log = %q, want no inner chunk restore attempt", message)
	}
	if name := inner.Describe().Name; name != "Gain" {
		t.Errorf("inner plugin name = %q, want Gain", name)
	}
}
