package vst3

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func openFixtureInstance(t *testing.T) *Instance {
	t.Helper()
	module, err := Open(fixtureBundle(t, "gain"), Options{})
	if err != nil {
		t.Fatalf("Open module: %v", err)
	}
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		_ = module.Close()
		t.Fatalf("Open instance: %v", err)
	}
	t.Cleanup(func() {
		_ = instance.Close()
		_ = module.Close()
	})
	return instance
}

func TestInstanceInfoAndClose(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	info := instance.Info()
	if info.Class.Name != "Gain" {
		t.Errorf("Class.Name = %q", info.Class.Name)
	}
	if instance.Path() == "" || instance.ModulePath() == "" {
		t.Error("path accessors are empty")
	}
	if !instance.SupportsFloat() || !instance.SupportsDouble() {
		t.Error("sample format support is missing")
	}
	if instance.IsActive() {
		t.Error("new instance is active")
	}
	if instance.Class().Name != "Gain" {
		t.Errorf("Class = %+v", instance.Class())
	}
	if err := instance.Activate(48000, 512, SampleFloat32); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if !instance.IsActive() {
		t.Error("IsActive = false after Activate")
	}
	instance.Deactivate()
	if instance.IsActive() {
		t.Error("IsActive = true after Deactivate")
	}

	if err := instance.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if instance.IsActive() {
		t.Error("closed instance reports active")
	}
	if instance.SupportsFloat() || instance.SupportsDouble() {
		t.Error("closed instance reports sample format support")
	}
	if instance.Info().Class.Name != "Gain" {
		t.Error("Info after Close lost the cached value")
	}
}

func TestActivateValidation(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	cases := []struct {
		name       string
		sampleRate float64
		maxFrames  int
		format     SampleFormat
	}{
		{"zero rate", 0, 64, SampleFloat32},
		{"negative rate", -1, 64, SampleFloat32},
		{"zero frames", 48000, 0, SampleFloat32},
		{"negative frames", 48000, -1, SampleFloat32},
		{"bad format", 48000, 64, SampleFormat(2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := instance.Activate(tc.sampleRate, tc.maxFrames, tc.format); err == nil {
				t.Errorf("Activate(%v, %d, %d) returned no error", tc.sampleRate, tc.maxFrames, tc.format)
			}
		})
	}
	if err := instance.Activate(48000, 64, SampleFloat32); err != nil {
		t.Fatalf("valid Activate: %v", err)
	}
	// A second activation replaces the first setup.
	if err := instance.Activate(44100, 32, SampleFloat64); err != nil {
		t.Fatalf("second Activate: %v", err)
	}
	if _, err := instance.ProcessFloat(1, [][]float32{{0}, {0}}, [][]float32{{0}, {0}}, nil); err == nil {
		t.Error("ProcessFloat accepted a float64 activation")
	}
	if _, err := instance.ProcessDouble(1, [][]float64{{0}, {0}}, [][]float64{{0}, {0}}, nil); err != nil {
		t.Errorf("ProcessDouble after float64 Activate: %v", err)
	}
}

func TestProcessBeforeActivate(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	_, err := instance.ProcessFloat(1, [][]float32{{0}, {0}}, [][]float32{{0}, {0}}, nil)
	if !errors.Is(err, ErrNotActivated) {
		t.Errorf("ProcessFloat before Activate = %v, want ErrNotActivated", err)
	}
	_, err = instance.ProcessDouble(1, [][]float64{{0}, {0}}, [][]float64{{0}, {0}}, nil)
	if !errors.Is(err, ErrNotActivated) {
		t.Errorf("ProcessDouble before Activate = %v, want ErrNotActivated", err)
	}
}

func TestClosedInstance(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	if err := instance.Activate(48000, 64, SampleFloat32); !errors.Is(err, ErrClosed) {
		t.Errorf("Activate after Close = %v", err)
	}
	_, err := instance.ProcessFloat(1, [][]float32{{0}, {0}}, [][]float32{{0}, {0}}, nil)
	if !errors.Is(err, ErrClosed) {
		t.Errorf("ProcessFloat after Close = %v", err)
	}
	if instance.ParameterCount() != 0 {
		t.Error("ParameterCount after Close is not zero")
	}
	if _, ok := instance.Parameter(0); ok {
		t.Error("Parameter after Close returned a value")
	}
	if _, err := instance.ComponentState(); !errors.Is(err, ErrClosed) {
		t.Errorf("ComponentState after Close = %v", err)
	}
	if err := instance.CreateView(); !errors.Is(err, ErrClosed) {
		t.Errorf("CreateView after Close = %v", err)
	}
	if instance.TakeRestartFlags() != 0 {
		t.Error("TakeRestartFlags after Close is not zero")
	}
	if instance.TakeParameterChanges() != nil {
		t.Error("TakeParameterChanges after Close is not nil")
	}
}

func TestNilInstance(t *testing.T) {
	t.Parallel()
	var instance *Instance
	if info := instance.Info(); info.Path != "" || info.Class.Name != "" || info.Buses != nil {
		t.Error("nil Info is not zero")
	}
	if instance.Path() != "" || instance.ModulePath() != "" {
		t.Error("nil path accessors are not empty")
	}
	if instance.SupportsFloat() || instance.SupportsDouble() || instance.IsActive() {
		t.Error("nil instance reports support or activity")
	}
	if err := instance.Close(); err != nil {
		t.Errorf("nil Close = %v", err)
	}
	if err := instance.Activate(48000, 64, SampleFloat32); !errors.Is(err, ErrClosed) {
		t.Errorf("nil Activate = %v", err)
	}
	if _, err := instance.ProcessFloat(1, nil, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("nil ProcessFloat = %v", err)
	}
	if _, err := instance.ProcessDouble(1, nil, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("nil ProcessDouble = %v", err)
	}
}

func TestDebugCallback(t *testing.T) {
	t.Parallel()
	var lines []string
	bundle := fixtureBundle(t, "gain")
	module, err := Open(bundle, Options{Debug: func(line string) {
		lines = append(lines, line)
	}})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		_ = module.Close()
		t.Fatal(err)
	}
	_ = instance.Close()
	_ = module.Close()
	if len(lines) == 0 {
		t.Error("Debug callback was never called")
	}
	found := false
	for _, line := range lines {
		if strings.Contains(line, "loaded module") {
			found = true
		}
	}
	if !found {
		t.Errorf("debug lines = %v", lines)
	}
}

func TestDescribe(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	base := instance.Info()
	if base.Parameters != nil || base.ProgramLists != nil {
		t.Errorf("Instance.Info queried parameters: %+v", base)
	}
	described := instance.Describe()
	if len(described.Parameters) != 4 {
		t.Errorf("Describe parameters = %d, want 4", len(described.Parameters))
	}
	if len(described.ProgramLists) != 1 || len(described.ProgramLists[0].Programs) != 2 {
		t.Errorf("Describe program lists = %+v", described.ProgramLists)
	}
	if len(described.Programs) != 2 || described.Programs[0] != "Init" {
		t.Errorf("Describe programs = %+v", described.Programs)
	}
	// Describe returns a deep copy.
	described.Parameters[0].Name = "mutated"
	described.ProgramLists[0].Programs[0] = "mutated"
	again := instance.Describe()
	if again.Parameters[0].Name == "mutated" || again.ProgramLists[0].Programs[0] == "mutated" {
		t.Error("Describe exposed internal slices")
	}
}

func TestActivateFailureClearsState(t *testing.T) {
	instance := openFixtureInstance(t)
	if err := instance.Activate(48000, 64, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PW_VST3_FIXTURE_FAIL_SETACTIVE", "1")
	if err := instance.Activate(44100, 32, SampleFloat32); err == nil {
		t.Fatal("Activate unexpectedly succeeded")
	}
	if instance.IsActive() {
		t.Error("IsActive = true after a failed Activate")
	}
	_, err := instance.ProcessFloat(1, [][]float32{{0}, {0}}, [][]float32{{0}, {0}}, nil)
	if !errors.Is(err, ErrNotActivated) {
		t.Errorf("Process after failed Activate = %v, want ErrNotActivated", err)
	}
}

func TestFloatOnlyPlugin(t *testing.T) {
	t.Parallel()
	module, err := Open(fixtureBundle(t, "gain-floatonly"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()
	if !instance.SupportsFloat() || instance.SupportsDouble() {
		t.Errorf("support = float:%v double:%v", instance.SupportsFloat(), instance.SupportsDouble())
	}
	if err := instance.Activate(48000, 32, SampleFloat64); err == nil {
		t.Error("Activate(float64) succeeded")
	}
	if instance.IsActive() {
		t.Error("failed float64 Activate left the instance active")
	}
	if err := instance.Activate(48000, 32, SampleFloat32); err != nil {
		t.Errorf("Activate(float32): %v", err)
	}
}

func TestNoControllerPlugin(t *testing.T) {
	t.Parallel()
	module, err := Open(fixtureBundle(t, "gain-nocontroller"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()

	info := instance.Info()
	if info.HasEditor {
		t.Error("HasEditor = true without a controller")
	}
	if instance.HasEditor() {
		t.Error("Instance.HasEditor = true without a controller")
	}
	if instance.ParameterCount() != 0 {
		t.Errorf("ParameterCount = %d", instance.ParameterCount())
	}
	if lists := instance.ProgramLists(); lists != nil {
		t.Errorf("ProgramLists = %+v", lists)
	}
	if _, ok := instance.Parameter(0); ok {
		t.Error("Parameter(0) succeeded without a controller")
	}
	if _, err := instance.ControllerState(); err == nil {
		t.Error("ControllerState succeeded without a controller")
	}
	state, err := instance.State()
	if err != nil {
		t.Fatalf("State without a controller: %v", err)
	}
	if len(state.Component) == 0 || len(state.Controller) != 0 {
		t.Errorf("State = %+v", state)
	}
	if err := instance.SetState(state); err != nil {
		t.Errorf("SetState without a controller: %v", err)
	}
	described := instance.Describe()
	if described.Parameters != nil || described.ProgramLists != nil {
		t.Errorf("Describe without a controller = %+v", described)
	}
}

func TestMultiBusPlugin(t *testing.T) {
	t.Parallel()
	module, err := Open(fixtureBundle(t, "gain-multibus"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer instance.Close()

	info := instance.Info()
	if info.Inputs != 3 || info.Outputs != 2 {
		t.Fatalf("I/O = %d/%d, want 3/2", info.Inputs, info.Outputs)
	}
	if info.MIDIInputChannels != 2 || info.MIDIOutputChannels != 1 {
		t.Errorf("MIDI channels = %d/%d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	if len(info.Buses) != 6 {
		t.Fatalf("Buses = %+v", info.Buses)
	}
	audioIn := info.Buses[:2]
	if audioIn[0].Channels != 2 || audioIn[0].Name != "Stereo" || audioIn[0].Type != BusMain ||
		audioIn[1].Channels != 1 || audioIn[1].Name != "Mono Side" || audioIn[1].Type != BusAux {
		t.Errorf("audio inputs = %+v", audioIn)
	}
	audioOut := info.Buses[2]
	if audioOut.Channels != 2 || audioOut.Direction != BusOutput || audioOut.Type != BusMain {
		t.Errorf("audio outputs = %+v", audioOut)
	}
	eventsIn := info.Buses[3:5]
	if eventsIn[0].Name != "MIDI" || eventsIn[1].Name != "MIDI 2" {
		t.Errorf("event inputs = %+v", eventsIn)
	}
	if err := instance.Activate(48000, 16, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	if !instance.SetParameterValue(0, 0.5) {
		t.Fatal("SetParameterValue failed")
	}
	inputs := [][]float32{{1, 2}, {3, 4}, {5, 6}}
	outputs := [][]float32{{0, 0}, {0, 0}}
	if _, err := instance.ProcessFloat(2, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	want := [][]float32{{0.5, 1}, {1.5, 2}}
	for ch := range want {
		for frame := range want[ch] {
			if outputs[ch][frame] != want[ch][frame] {
				t.Errorf("outputs[%d][%d] = %v, want %v", ch, frame, outputs[ch][frame], want[ch][frame])
			}
		}
	}
}

func TestRefreshInfo(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	before := instance.Info()
	after := instance.RefreshInfo()
	if after.Inputs != before.Inputs || after.Outputs != before.Outputs ||
		after.LatencySamples != before.LatencySamples || len(after.Buses) != len(before.Buses) {
		t.Errorf("RefreshInfo changed static information: before=%+v after=%+v", before, after)
	}
	if len(after.Buses) != 4 {
		t.Errorf("RefreshInfo buses = %+v", after.Buses)
	}
	// RefreshInfo is a documented no-op while the instance is active.
	if err := instance.Activate(48000, 64, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	active := instance.RefreshInfo()
	if active.Inputs != before.Inputs || active.LatencySamples != before.LatencySamples ||
		len(active.Buses) != len(before.Buses) {
		t.Errorf("RefreshInfo while active changed cached info: %+v", active)
	}
	instance.Deactivate()
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	if refreshed := instance.RefreshInfo(); refreshed.Path != "" {
		t.Errorf("RefreshInfo after Close = %+v", refreshed)
	}
}

func TestActivateRejectsNonFiniteRate(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	for _, rate := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := instance.Activate(rate, 64, SampleFloat32); err == nil {
			t.Errorf("Activate(%v) returned no error", rate)
		}
	}
}

func TestRefreshLatencyTail(t *testing.T) {
	instance := openFixtureInstance(t)
	if err := instance.Activate(48000, 64, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PW_VST3_FIXTURE_LATENCY", "42")
	latency, tail := instance.RefreshLatencyTail()
	if latency != 42 {
		t.Fatalf("RefreshLatencyTail latency = %d, want 42", latency)
	}
	if tail != instance.Info().TailSamples {
		t.Errorf("RefreshLatencyTail tail = %d, Info tail = %d", tail, instance.Info().TailSamples)
	}
	if instance.Info().LatencySamples != 42 {
		t.Errorf("Info.LatencySamples = %d, want 42", instance.Info().LatencySamples)
	}
	// The controller has no IMidiMapping; the call still has to refresh the
	// cached null mapping without crashing.
	instance.RefreshMidiMapping()
}
