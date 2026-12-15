package jack

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	claphost "github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func TestVST2RuntimeCallbacksProcessAndShutdown(t *testing.T) {
	inst, err := vst2host.Open(buildJACKVST2Fixture(t), vst2host.Options{
		SampleRate: 48000,
		BufferSize: 256,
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
		done:        make(chan struct{}),
		logger:      discardLogger,
	}
	r.configureLocked(44100, 512)
	defer func() {
		r.mu.Lock()
		r.freeBuffersLocked()
		r.mu.Unlock()
	}()
	if got := r.host.SampleRate; int(got) != 44100 {
		t.Fatalf("configured sample rate = %v, want 44100", got)
	}
	if got := r.bufferSizeChanged(0); got != 0 || r.bufferSize != 512 {
		t.Fatalf("bufferSizeChanged(0) = %d with size %d, want 0/512", got, r.bufferSize)
	}
	if got := r.bufferSizeChanged(128); got != 0 || r.bufferSize != 128 || r.host.BufferSize != 128 {
		t.Fatalf("bufferSizeChanged(128) = %d with size %d/%d, want 0/128/128", got, r.bufferSize, r.host.BufferSize)
	}
	if got := r.sampleRateChanged(0); got != 0 || int(r.host.SampleRate) != 44100 {
		t.Fatalf("sampleRateChanged(0) = %d with rate %v, want 0/44100", got, r.host.SampleRate)
	}
	if got := r.sampleRateChanged(48000); got != 0 || int(r.host.SampleRate) != 48000 {
		t.Fatalf("sampleRateChanged(48000) = %d with rate %v, want 0/48000", got, r.host.SampleRate)
	}

	r.plugin.Resume()
	defer r.plugin.Suspend()
	if got := r.process(64); got != 0 {
		t.Errorf("process(64) = %d, want 0", got)
	}
	if r.frames != 0 {
		t.Errorf("frames after process = %d, want 0", r.frames)
	}

	r.signalDone()
	r.signalDone()
	select {
	case <-r.done:
	default:
		t.Fatal("signalDone did not close the runtime done channel")
	}
	if err := runClientLoop(clientLoop{
		ctx:    context.Background(),
		logger: discardLogger,
		done:   r.done,
	}); err != nil {
		t.Errorf("runClientLoop after shutdown = %v", err)
	}
}

func TestCLAPRuntimeCallbacksServiceAndShutdown(t *testing.T) {
	inst := openJACKCLAPFixtureInstance(t)
	r := newJACKCLAPTestRuntime(inst)
	r.mode = processModeFloat
	if got := r.bufferSizeChanged(128); got != 0 {
		t.Errorf("bufferSizeChanged(128) = %d, want 0", got)
	}
	if got := r.sampleRateChanged(0); got != 0 || r.pendingRate.Load() != 0 {
		t.Errorf("sampleRateChanged(0) = %d with pending %d, want 0/0", got, r.pendingRate.Load())
	}
	if got := r.sampleRateChanged(48000); got != 0 || r.pendingRate.Load() != 48000 {
		t.Fatalf("sampleRateChanged(48000) = %d with pending %d, want 0/48000", got, r.pendingRate.Load())
	}
	r.service()
	if got := r.sampleRate; got != 48000 {
		t.Errorf("sample rate after service = %d, want 48000", got)
	}
	if got := inst.SampleRate(); got != 48000 {
		t.Errorf("plugin sample rate after service = %v, want 48000", got)
	}
	if got := r.process(64); got != 0 {
		t.Errorf("process(64) = %d, want 0", got)
	}
	if r.frames != 0 {
		t.Errorf("frames after process = %d, want 0", r.frames)
	}

	r.signalDone()
	r.signalDone()
	select {
	case <-r.done:
	default:
		t.Fatal("signalDone did not close the CLAP runtime done channel")
	}
	if err := runClientLoop(clientLoop{
		ctx:    context.Background(),
		logger: discardLogger,
		done:   r.done,
	}); err != nil {
		t.Errorf("runClientLoop after CLAP shutdown = %v", err)
	}
}

func TestVST3RuntimeCallbacksServiceAndShutdown(t *testing.T) {
	inst := openJACKVST3FixtureInstance(t)
	r := newJACKVST3TestRuntime(t, inst)
	if got := r.bufferSizeChanged(128); got != 0 {
		t.Errorf("bufferSizeChanged(128) = %d, want 0", got)
	}
	if got := r.sampleRateChanged(0); got != 0 || r.pendingRate.Load() != 0 {
		t.Errorf("sampleRateChanged(0) = %d with pending %d, want 0/0", got, r.pendingRate.Load())
	}
	if got := r.sampleRateChanged(48000); got != 0 || r.pendingRate.Load() != 48000 {
		t.Fatalf("sampleRateChanged(48000) = %d with pending %d, want 0/48000", got, r.pendingRate.Load())
	}
	r.service()
	if got := r.sampleRate; got != 48000 {
		t.Errorf("sample rate after service = %d, want 48000", got)
	}
	if !inst.IsActive() {
		t.Error("VST3 plugin is inactive after the sample rate service")
	}
	if got := r.process(64); got != 0 {
		t.Errorf("process(64) = %d, want 0", got)
	}
	if r.frames != 0 {
		t.Errorf("frames after process = %d, want 0", r.frames)
	}

	r.signalDone()
	r.signalDone()
	select {
	case <-r.done:
	default:
		t.Fatal("signalDone did not close the VST3 runtime done channel")
	}
	if err := runClientLoop(clientLoop{
		ctx:    context.Background(),
		logger: discardLogger,
		done:   r.done,
	}); err != nil {
		t.Errorf("runClientLoop after VST3 shutdown = %v", err)
	}
}

func TestCLAPStatePartsRoundTrip(t *testing.T) {
	inst, err := claphost.Open(buildJACKCLAPFixture(t), claphost.OpenOptions{})
	if err != nil {
		t.Fatalf("clap.Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if err := inst.Activate(48000, 1, 8); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inst.QueueParameter(1, 0.8)
	processCLAPBlock(t, inst, 8)
	if value, _ := inst.ParameterValue(1); value != 0.8 {
		t.Fatalf("ParameterValue(1) = %v before save, want 0.8", value)
	}
	parts, err := clapStateParts(inst)
	if err != nil {
		t.Fatalf("clapStateParts: %v", err)
	}
	if len(parts) != 1 || parts[0].Name != "state" || len(parts[0].Data) == 0 {
		t.Fatalf("clapStateParts = %+v, want one non-empty state part", parts)
	}
	path := filepath.Join(t.TempDir(), "clap.state")
	if err := writeJACKState(path, claphost.Format, parts); err != nil {
		t.Fatalf("writeJACKState: %v", err)
	}

	inst.QueueParameter(1, 0)
	processCLAPBlock(t, inst, 8)
	if value, _ := inst.ParameterValue(1); value != 0 {
		t.Fatalf("ParameterValue(1) = %v after reset, want 0", value)
	}
	loaded, err := readJACKState(path, claphost.Format)
	if err != nil {
		t.Fatalf("readJACKState: %v", err)
	}
	if err := applyCLAPState(inst, loaded); err != nil {
		t.Fatalf("applyCLAPState: %v", err)
	}
	if value, _ := inst.ParameterValue(1); value != 0.8 {
		t.Errorf("ParameterValue(1) = %v after restore, want 0.8", value)
	}
}

func TestVST2StatePartsRoundTrip(t *testing.T) {
	path := buildVST2ChunkFixture(t)
	inst, err := vst2host.Open(path, vst2host.Options{SampleRate: 48000, BufferSize: 64})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })

	before := inst.Plugin().GetBankData()
	if len(before) == 0 {
		t.Fatal("fixture has no bank chunk")
	}
	parts, err := vst2StateParts(inst)
	if err != nil {
		t.Fatalf("vst2StateParts: %v", err)
	}
	if len(parts) == 0 {
		t.Fatal("vst2StateParts returned no parts")
	}
	statePath := filepath.Join(t.TempDir(), "vst2.state")
	if err := writeJACKState(statePath, vst2host.Format, parts); err != nil {
		t.Fatalf("writeJACKState: %v", err)
	}

	inst.Plugin().SetBankData([]byte("changed"))
	if got := inst.Plugin().GetBankData(); string(got) != "changed" {
		t.Fatalf("bank chunk after change = %q, want changed", got)
	}
	loaded, err := readJACKState(statePath, vst2host.Format)
	if err != nil {
		t.Fatalf("readJACKState: %v", err)
	}
	if err := applyVST2State(inst, loaded); err != nil {
		t.Fatalf("applyVST2State: %v", err)
	}
	if got := inst.Plugin().GetBankData(); string(got) != string(before) {
		t.Errorf("bank chunk after restore = %q, want %q", got, before)
	}
}

func processCLAPBlock(t *testing.T, inst *claphost.Instance, frames int) {
	t.Helper()
	inputCount, outputCount := 0, 0
	if inst.Info.Inputs != nil {
		inputCount = *inst.Info.Inputs
	}
	if inst.Info.Outputs != nil {
		outputCount = *inst.Info.Outputs
	}
	inputs := make([][]float32, inputCount)
	for index := range inputs {
		inputs[index] = make([]float32, frames)
	}
	outputs := make([][]float32, outputCount)
	for index := range outputs {
		outputs[index] = make([]float32, frames)
	}
	if _, err := inst.Process(claphost.ProcessFrame{Frames: frames, Inputs: inputs, Outputs: outputs}); err != nil {
		t.Fatalf("Process: %v", err)
	}
}

func buildVST2ChunkFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	out := filepath.Join(t.TempDir(), "plugin.so")
	cmd := exec.Command(cc,
		"-shared", "-fPIC",
		"-I", filepath.Join("..", "..", "lib", "vst2", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst2", "testdata", "plugin.c"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST2 chunk fixture: %v\n%s", err, output)
	}
	return out
}
