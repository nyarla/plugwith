package jack

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func buildJACKVST2Fixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if goruntime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", goruntime.GOOS)
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "gain.so")
	cmd := exec.Command(ccPath, "-shared", "-fPIC", "-o", out,
		filepath.Join("..", "..", "format", "vst2", "testdata", "gain.c"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST2 fixture: %v\n%s", err, output)
	}
	return out
}

func TestVST2RuntimeNotifiesPluginOfBufferSize(t *testing.T) {
	inst, err := vst2host.Open(buildJACKVST2Fixture(t), vst2host.Options{
		SampleRate: 48000,
		BufferSize: 512,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })

	r := &vst2Runtime{
		plugin:      inst.Plugin(),
		host:        inst.Host(),
		mode:        processModeFloat,
		inChannels:  pluginhost.MaxInt(1, inst.Info.Inputs),
		outChannels: pluginhost.MaxInt(1, inst.Info.Outputs),
	}
	r.configureLocked(48000, 512)
	if r.bufferSize != 512 || r.host.BufferSize != 512 {
		t.Fatalf("initial buffer size = %d/%d, want 512", r.bufferSize, r.host.BufferSize)
	}
	if r.capacity != defaultMaxBlock {
		t.Fatalf("preallocated capacity = %d, want %d", r.capacity, defaultMaxBlock)
	}

	// Growing within the preallocated range must notify the plugin without
	// reallocating the sample buffers.
	r.updateBufferSizeLocked(4096)
	if r.bufferSize != 4096 || r.host.BufferSize != 4096 {
		t.Errorf("buffer size after growth = %d/%d, want 4096", r.bufferSize, r.host.BufferSize)
	}
	if r.capacity != defaultMaxBlock {
		t.Errorf("capacity within the preallocated range = %d, want %d", r.capacity, defaultMaxBlock)
	}

	r.updateBufferSizeLocked(defaultMaxBlock * 2)
	if r.bufferSize != defaultMaxBlock*2 || r.host.BufferSize != defaultMaxBlock*2 {
		t.Errorf("buffer size above the preallocation = %d/%d, want %d", r.bufferSize, r.host.BufferSize, defaultMaxBlock*2)
	}
	if r.capacity != defaultMaxBlock*2 {
		t.Errorf("grown capacity = %d, want %d", r.capacity, defaultMaxBlock*2)
	}
}
