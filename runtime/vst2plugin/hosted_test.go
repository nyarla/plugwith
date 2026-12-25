package vst2plugin

import (
	"io"
	"log"
	"runtime"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
)

func testOuter(t *testing.T) *Plugin {
	t.Helper()
	return &Plugin{
		logger:     log.New(io.Discard, "", 0),
		sampleRate: 48000,
		blockSize:  64,
	}
}

func requireFixtureCompiler(t *testing.T, kind string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	var err error
	switch kind {
	case "C++":
		_, err = vst3fixture.Compiler()
	default:
		_, err = clapfixture.Compiler()
	}
	if err != nil {
		t.Skipf("%s compiler not available: %v", kind, err)
	}
}

func buildVST2Fixture(t *testing.T) string {
	t.Helper()
	requireFixtureCompiler(t, "C")
	path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("failed to build the VST2 fixture: %v", err)
	}
	return path
}

func buildCLAPFixture(t *testing.T) string {
	t.Helper()
	requireFixtureCompiler(t, "C")
	path, err := clapfixture.Build(clapfixture.Spec{
		Name:   "gain-nostate-nogui-notimer",
		Source: "gain",
		Flags: []string{
			"-DPWCLAP_NO_STATE=1",
			"-DPWCLAP_NO_GUI=1",
			"-DPWCLAP_NO_TIMER=1",
		},
	})
	if err != nil {
		t.Fatalf("failed to build the CLAP fixture: %v", err)
	}
	return path
}

func buildVST3Fixture(t *testing.T) string {
	t.Helper()
	requireFixtureCompiler(t, "C++")
	path, err := vst3fixture.BuildVariant("minimal")
	if err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v", err)
	}
	return path
}

func TestVST2HostedProcess(t *testing.T) {
	t.Parallel()
	path := buildVST2Fixture(t)
	host, err := openVST2Hosted(path, openOptions{sampleRate: 48000, blockSize: 64}, testOuter(t))
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer host.Close()

	desc := host.Describe()
	if desc.Name != "Gain" || desc.Inputs != 2 || desc.Outputs != 2 {
		t.Fatalf("description = %+v", desc)
	}
	if host.NumParams() != 2 {
		t.Fatalf("NumParams = %d, want 2", host.NumParams())
	}
	host.SetSampleRate(48000)
	host.SetBlockSize(64)
	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	defer host.Suspend()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] = float32(ch*100 + i)
		}
	}
	if _, err := host.ProcessFloat(64, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if out[0][0] != 0 || out[1][63] != 163 {
		t.Fatalf("output = %v/%v", out[0][0], out[1][63])
	}

	doubleIn := [][]float64{make([]float64, 64), make([]float64, 64)}
	doubleOut := [][]float64{make([]float64, 64), make([]float64, 64)}
	for ch := range doubleIn {
		for i := range doubleIn[ch] {
			doubleIn[ch][i] = float64(ch*100 + i)
		}
	}
	if _, err := host.ProcessDouble(64, doubleIn, doubleOut, nil); err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	if doubleOut[0][0] != 0 || doubleOut[1][63] != 163 {
		t.Fatalf("double output = %v/%v", doubleOut[0][0], doubleOut[1][63])
	}

	host.SetParamValue(0, 0.25)
	if got := host.ParamValue(0); got != 0.25 {
		t.Errorf("ParamValue = %v, want 0.25", got)
	}
	if got := host.ParamDisplay(0); got != "+0.25" {
		t.Errorf("ParamDisplay = %q", got)
	}
}

func TestVST3HostedProcess(t *testing.T) {
	t.Parallel()
	path := buildVST3Fixture(t)
	host, err := openVST3Hosted(path, "", testOuter(t))
	if err != nil {
		t.Fatalf("openVST3Hosted: %v", err)
	}
	defer host.Close()

	desc := host.Describe()
	if desc.Name != "Gain" || desc.Inputs != 2 || desc.Outputs != 2 {
		t.Fatalf("description = %+v", desc)
	}
	if host.NumParams() != 2 {
		t.Fatalf("NumParams = %d, want 2", host.NumParams())
	}
	host.SetSampleRate(48000)
	host.SetBlockSize(64)
	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	defer host.Suspend()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] = float32(ch*100 + i)
		}
	}
	events, err := host.ProcessFloat(64, in, out, []MIDIEvent{{Frame: 3, Data: []byte{0x90, 60, 100}}})
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if out[0][0] != 0 || out[1][63] != 163 {
		t.Fatalf("output = %v/%v", out[0][0], out[1][63])
	}
	if len(events) != 1 || events[0].Frame != 3 {
		t.Errorf("events = %+v, want one MIDI event at frame 3", events)
	}

	if info := host.ParamInfo(0); info.Name != "Gain" || info.Unit != "dB" {
		t.Errorf("ParamInfo = %+v", info)
	}
	host.SetParamValue(0, 0.25)
	if got := host.ParamDisplay(0); got == "" {
		t.Error("ParamDisplay is empty")
	}
	if !host.CanAutomate(0) {
		t.Error("CanAutomate(0) = false")
	}
	if samples, ok := host.Latency(); !ok || samples != 7 {
		t.Errorf("Latency = %d/%v, want 7/true", samples, ok)
	}
	if samples, ok := host.Tail(); !ok || samples != 0 {
		t.Errorf("Tail = %d/%v, want 0/true", samples, ok)
	}
	if state, err := host.State(); err != nil || len(state) == 0 {
		t.Errorf("State = %d bytes/%v, want a non-empty VST3 state envelope", len(state), err)
	}
}

func TestCLAPHostedProcessAndParameters(t *testing.T) {
	t.Parallel()
	path := buildCLAPFixture(t)
	host, err := openCLAPHosted(path, "", testOuter(t))
	if err != nil {
		t.Fatalf("openCLAPHosted: %v", err)
	}
	defer host.Close()

	desc := host.Describe()
	if desc.Name != "Gain" || desc.Inputs != 2 || desc.Outputs != 2 {
		t.Fatalf("description = %+v", desc)
	}
	if host.NumParams() != 10 {
		t.Fatalf("NumParams = %d, want 10", host.NumParams())
	}
	if got := host.ParamInfo(0); got.Name != "Gain" || got.Value != 0.5 {
		t.Fatalf("ParamInfo(0) = %+v", got)
	}
	if !host.CanSendMIDI() {
		t.Error("CanSendMIDI = false")
	}
	host.SetSampleRate(48000)
	host.SetBlockSize(64)
	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	defer host.Suspend()

	in := [][]float32{make([]float32, 64), make([]float32, 64)}
	out := [][]float32{make([]float32, 64), make([]float32, 64)}
	for ch := range in {
		for i := range in[ch] {
			in[ch][i] = float32(ch*100 + i)
		}
	}
	host.SetParamValue(0, 0.25)
	if got := host.ParamValue(0); got != 0.25 {
		t.Errorf("pending ParamValue = %v, want 0.25", got)
	}
	events, err := host.ProcessFloat(64, in, out, []MIDIEvent{{Frame: 2, Data: []byte{0x90, 60, 100}}})
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	// Normalized 0.25 is -10 dB, which the fixture applies as a linear gain.
	const linear = float32(0.31622776601683794)
	if diff := out[0][0] - 0; diff < -1e-6 || diff > 1e-6 {
		t.Fatalf("output[0][0] = %v, want 0", out[0][0])
	}
	if diff := out[1][63] - 163*linear; diff < -1e-4 || diff > 1e-4 {
		t.Fatalf("output[1][63] = %v, want %v", out[1][63], 163*linear)
	}
	if got := host.ParamValue(0); got != 0.25 {
		t.Errorf("processed ParamValue = %v, want 0.25", got)
	}
	if got := host.ParamDisplay(0); got != "-10.00 dB" {
		t.Errorf("ParamDisplay = %q, want -10.00 dB", got)
	}
	if len(events) != 1 || events[0].Frame != 2 {
		t.Errorf("events = %+v, want one MIDI event at frame 2", events)
	}
	if samples, ok := host.Latency(); !ok || samples != 64 {
		t.Errorf("Latency = %d/%v, want 64/true", samples, ok)
	}
	if samples, ok := host.Tail(); !ok || samples != 128 {
		t.Errorf("Tail = %d/%v, want 128/true", samples, ok)
	}
	// This fixture is built with PWCLAP_NO_STATE so the wrapper must not
	// claim that it can save or restore inner state.
	if host.CanSaveState() || host.CanRestoreState() {
		t.Errorf("state capabilities = %v/%v, want false/false", host.CanSaveState(), host.CanRestoreState())
	}
	if state, err := host.State(); err == nil || state != nil {
		t.Errorf("State = %v/%v, want an unsupported error", state, err)
	}
}
