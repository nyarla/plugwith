package pluginhost

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/lib/vst2"
)

func buildVST3HostedFixture(t *testing.T) string {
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
	out := filepath.Join(t.TempDir(), "gain.vst3")
	cmd := exec.Command(cxxPath,
		"-std=c++17", "-shared", "-fPIC",
		"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
		"-o", out,
		filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v\n%s", err, output)
	}
	return out
}

func TestHostedVST2LatencyTailNormalization(t *testing.T) {
	path := buildVST2HostedFixture(t)
	tests := []struct {
		name        string
		latency     int
		tail        int
		wantLatency int
		wantTail    int
	}{
		{"negative values", -5, -1, 0, 0},
		{"no latency and tail", 0, 0, 0, 0},
		{"unknown tail", 42, 1, 42, InfiniteTail},
		{"finite values", 1, 2, 1, 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("PW_TEST_OVERRIDE", "1")
			t.Setenv("PW_TEST_BAD_MAGIC", "")
			t.Setenv("PW_TEST_INITIAL_DELAY", strconv.Itoa(test.latency))
			t.Setenv("PW_TEST_TAIL_SIZE", strconv.Itoa(test.tail))
			host, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
			if err != nil {
				t.Fatalf("openVST2Hosted: %v", err)
			}
			defer host.Close()
			if got, ok := host.Latency(); !ok || got != test.wantLatency {
				t.Errorf("Latency = %d/%v, want %d/true", got, ok, test.wantLatency)
			}
			if got, ok := host.Tail(); !ok || got != test.wantTail {
				t.Errorf("Tail = %d/%v, want %d/true", got, ok, test.wantTail)
			}
		})
	}
}

func TestHostedVST2StateLatencyTailAndTimeInfo(t *testing.T) {
	t.Setenv("PW_TEST_OVERRIDE", "")
	path := buildVST2HostedFixture(t)
	host, err := openVST2Hosted(path, OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	defer host.Close()

	if !host.CanSaveState() || !host.CanRestoreState() {
		t.Errorf("state capabilities = %v/%v, want true/true", host.CanSaveState(), host.CanRestoreState())
	}
	state, err := host.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	decoded, err := decodeVST2State(state)
	if err != nil {
		t.Fatalf("decodeVST2State: %v", err)
	}
	if string(decoded.Bank) != "initial" || string(decoded.Program) != "initial" {
		t.Errorf("decoded state = %q/%q, want initial/initial", decoded.Bank, decoded.Program)
	}

	replacement, err := encodeVST2State(hostedVST2State{
		Bank:    []byte("BANK"),
		Program: []byte("PROGRAM"),
	})
	if err != nil {
		t.Fatalf("encodeVST2State: %v", err)
	}
	if err := host.SetState(replacement); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got := string(host.GetChunk(false)); got != "PROGRAM" {
		t.Errorf("bank chunk after SetState = %q, want the program chunk applied last", got)
	}
	if got := host.plugin().Dispatch(testOpChunkIndex, 0, 0, nil, 0); got != 1 {
		t.Errorf("last chunk index = %d, want program (1)", got)
	}

	// A bank-only state must not send an empty program chunk after the bank
	// chunk: that would clear the value that was just restored.
	bankOnly, err := encodeVST2State(hostedVST2State{Bank: []byte("BANK-ONLY")})
	if err != nil {
		t.Fatalf("encodeVST2State: %v", err)
	}
	if err := host.SetState(bankOnly); err != nil {
		t.Fatalf("SetState bank-only: %v", err)
	}
	if got := string(host.GetChunk(false)); got != "BANK-ONLY" {
		t.Errorf("bank chunk after bank-only SetState = %q, want BANK-ONLY", got)
	}
	if got := host.plugin().Dispatch(testOpChunkIndex, 0, 0, nil, 0); got != 0 {
		t.Errorf("last chunk index after bank-only SetState = %d, want bank (0)", got)
	}

	if samples, ok := host.Latency(); !ok || samples != 42 {
		t.Errorf("Latency = %d/%v, want 42/true", samples, ok)
	}
	if samples, ok := host.Tail(); !ok || samples != 321 {
		t.Errorf("Tail = %d/%v, want 321/true", samples, ok)
	}
	if got := host.TakeOutputParameterChanges(); got != nil {
		t.Errorf("TakeOutputParameterChanges = %v, want nil for a VST2 inner plugin", got)
	}

	info := &vst2.TimeInfo{Tempo: 123, Flags: vst2.TempoValid}
	host.SetTimeInfo(info)
	if got := host.currentTimeInfo(); got == nil || got.Tempo != 123 || got.Flags != vst2.TempoValid {
		t.Errorf("currentTimeInfo = %+v, want the supplied time info", got)
	}
	// The stored copy must not alias the caller's structure.
	info.Tempo = 999
	if got := host.currentTimeInfo(); got == nil || got.Tempo != 123 {
		t.Errorf("currentTimeInfo after caller mutation = %+v, want 123", got)
	}
	host.SetTimeInfo(nil)
	if got := host.currentTimeInfo(); got != nil {
		t.Errorf("currentTimeInfo after clear = %+v, want nil", got)
	}

	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, ok := host.Latency(); ok {
		t.Error("Latency still reports a value after Close")
	}
	if _, ok := host.Tail(); ok {
		t.Error("Tail still reports a value after Close")
	}
}

func TestHostedVST3StateLatencyTailTransportAndAutomation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	path := buildVST3HostedFixture(t)
	host, err := newVST3Hosted(path, "", OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("newVST3Hosted: %v", err)
	}
	defer host.Close()
	host.SetSampleRate(48000)

	if !host.CanSaveState() || !host.CanRestoreState() {
		t.Errorf("state capabilities = %v/%v, want true/true", host.CanSaveState(), host.CanRestoreState())
	}
	if samples, ok := host.Latency(); !ok || samples != 7 {
		t.Errorf("Latency = %d/%v, want 7/true", samples, ok)
	}
	if samples, ok := host.Tail(); !ok || samples != 0 {
		t.Errorf("Tail = %d/%v, want 0/true", samples, ok)
	}

	saved, err := host.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	decoded, err := decodeVST3State(saved)
	if err != nil {
		t.Fatalf("decodeVST3State: %v", err)
	}
	if len(decoded.Component) == 0 || len(decoded.Controller) == 0 {
		t.Fatalf("decoded state = %d/%d bytes, want both halves", len(decoded.Component), len(decoded.Controller))
	}
	if got := host.GetChunk(false); !bytes.Equal(got, saved) {
		t.Errorf("GetChunk(false) differs from State")
	}
	if err := host.SetChunk(saved, false); err != nil {
		t.Errorf("SetChunk: %v", err)
	}
	if err := host.SetState([]byte("broken")); err == nil {
		t.Error("SetState accepted a malformed state")
	}

	original := host.ParamValue(0)
	host.SetParamValue(0, 0.9)
	if host.ParamValue(0) == original {
		t.Fatal("SetParamValue did not change the parameter")
	}
	if err := host.SetState(saved); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got := host.ParamValue(0); got != original {
		t.Errorf("ParamValue(0) after restore = %v, want %v", got, original)
	}

	context := &vst2.TimeInfo{
		SamplePos:          4800,
		SampleRate:         48000,
		PpqPos:             2,
		Tempo:              140,
		BarStartPos:        0,
		CycleStartPos:      0,
		CycleEndPos:        4,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
		Flags: vst2.PpqPosValid | vst2.TempoValid | vst2.BarsValid |
			vst2.CyclePosValid | vst2.TimeSigValid | vst2.TransportPlaying |
			vst2.TransportCycleActive,
	}
	host.SetTimeInfo(context)
	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	inputs := [][]float32{make([]float32, 8), make([]float32, 8)}
	outputs := [][]float32{make([]float32, 8), make([]float32, 8)}
	if _, err := host.ProcessFloat(8, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	got := host.inst.ProcessContext()
	if got.SampleRate != 48000 || got.ProjectTimeMusic != 2 || got.Tempo != 140 {
		t.Errorf("VST3 process context = %+v", got)
	}
	if got.State&vst3host.ProcessPlaying == 0 {
		t.Errorf("VST3 context state = %#x, want playing", got.State)
	}
	if got.ProjectTimeSamples != 4800 || got.ContinuousTimeSamples != 4800 {
		t.Errorf("VST3 block-start time = %d/%d, want 4800/4800", got.ProjectTimeSamples, got.ContinuousTimeSamples)
	}
	host.SetTimeInfo(nil)
	if got := host.inst.ProcessContext(); got != (vst3host.ProcessContext{}) {
		t.Errorf("VST3 process context after clear = %+v, want zero", got)
	}

	changes := host.TakeOutputParameterChanges()
	if len(changes) != 1 {
		t.Fatalf("TakeOutputParameterChanges = %+v, want one change", changes)
	}
	if changes[0].ID != 0 || changes[0].Index != 0 || changes[0].Frame != 0 || changes[0].Value != 0.5 {
		t.Errorf("change = %+v, want ID 0 index 0 frame 0 value 0.5", changes[0])
	}
	if again := host.TakeOutputParameterChanges(); again != nil {
		t.Errorf("second TakeOutputParameterChanges = %+v, want nil", again)
	}
}

func TestHostedCLAPStateLatencyTailTransportAndAutomation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	path := buildTracedCLAPFixture(t)
	host, err := newCLAPHosted(path, "", OpenOptions{SampleRate: 48000, BlockSize: 64})
	if err != nil {
		t.Fatalf("newCLAPHosted: %v", err)
	}
	defer host.Close()

	if !host.CanSaveState() || !host.CanRestoreState() {
		t.Errorf("state capabilities = %v/%v, want true/true", host.CanSaveState(), host.CanRestoreState())
	}
	if samples, ok := host.Latency(); !ok || samples != 64 {
		t.Errorf("Latency = %d/%v, want 64/true", samples, ok)
	}
	if samples, ok := host.Tail(); !ok || samples != 128 {
		t.Errorf("Tail = %d/%v, want 128/true", samples, ok)
	}

	saved, err := host.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(saved) == 0 {
		t.Fatal("State returned an empty stream")
	}
	if got := host.GetChunk(false); !bytes.Equal(got, saved) {
		t.Error("GetChunk(false) differs from State")
	}
	if err := host.SetChunk(saved, false); err != nil {
		t.Errorf("SetChunk: %v", err)
	}
	if err := host.SetState([]byte("broken")); err == nil {
		t.Error("SetState accepted a malformed state")
	}

	if err := host.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	host.SetParamValue(0, 0.75)
	inputs := [][]float32{make([]float32, 8), make([]float32, 8)}
	outputs := [][]float32{make([]float32, 8), make([]float32, 8)}
	if _, err := host.ProcessFloat(8, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if got := host.ParamValue(0); got != 0.75 {
		t.Fatalf("ParamValue(0) = %v, want 0.75", got)
	}
	restored, err := host.State()
	if err != nil {
		t.Fatalf("State after parameter change: %v", err)
	}

	host.SetParamValue(0, 0)
	if _, err := host.ProcessFloat(8, inputs, outputs, nil); err != nil {
		t.Fatalf("second ProcessFloat: %v", err)
	}
	if got := host.ParamValue(0); got != 0 {
		t.Fatalf("ParamValue(0) = %v after reset, want 0", got)
	}
	// Automation queued after the save must not overwrite the restored
	// state on the next process call.
	host.SetParamValue(0, 0.1)
	if err := host.SetState(restored); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got := host.ParamValue(0); got != 0.75 {
		t.Errorf("ParamValue(0) after restore = %v, want 0.75", got)
	}

	context := &vst2.TimeInfo{
		SamplePos:          24000,
		SampleRate:         48000,
		PpqPos:             4,
		Tempo:              140,
		BarStartPos:        4,
		CycleStartPos:      0,
		CycleEndPos:        8,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
		Flags: vst2.PpqPosValid | vst2.TempoValid | vst2.BarsValid |
			vst2.CyclePosValid | vst2.TimeSigValid | vst2.TransportPlaying |
			vst2.TransportCycleActive,
	}
	host.SetTimeInfo(context)
	if got, ok := host.inst.ProcessContext(); !ok {
		t.Fatal("CLAP process context was not set")
	} else if got.Tempo != 140 || got.Flags&clap.TransportIsPlaying == 0 {
		t.Errorf("CLAP process context = %+v", got)
	}
	host.SetTimeInfo(nil)
	if _, ok := host.inst.ProcessContext(); ok {
		t.Error("CLAP process context was not cleared")
	}

	if _, err := host.ProcessFloat(8, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat with transport: %v", err)
	}
	changes := host.TakeOutputParameterChanges()
	if len(changes) != 2 {
		t.Fatalf("TakeOutputParameterChanges = %+v, want two changes", changes)
	}
	if changes[0].ID != 1 || changes[0].Index != 0 || changes[0].Frame != 0 || changes[0].Value != 0.75 {
		t.Errorf("first change = %+v, want ID 1 index 0 frame 0 value 0.75", changes[0])
	}
	if changes[1].ID != 5 || changes[1].Index != 4 || changes[1].Frame != 7 {
		t.Errorf("second change = %+v, want ID 5 index 4 frame 7", changes[1])
	}
	if again := host.TakeOutputParameterChanges(); again != nil {
		t.Errorf("second TakeOutputParameterChanges = %+v, want nil", again)
	}
}

func TestNullHostedNewCapabilities(t *testing.T) {
	host := NewNull("")
	if host.CanSaveState() || host.CanRestoreState() {
		t.Error("pass-through plugin advertises state support")
	}
	if _, err := host.State(); err == nil {
		t.Error("State succeeded on the pass-through plugin")
	}
	if err := host.SetState(nil); err == nil {
		t.Error("SetState succeeded on the pass-through plugin")
	}
	if _, ok := host.Latency(); ok {
		t.Error("Latency reports a value for the pass-through plugin")
	}
	if _, ok := host.Tail(); ok {
		t.Error("Tail reports a value for the pass-through plugin")
	}
	if got := host.TakeOutputParameterChanges(); got != nil {
		t.Errorf("TakeOutputParameterChanges = %v, want nil", got)
	}
	host.SetTimeInfo(&vst2.TimeInfo{Tempo: 120})
}

func TestHostedTailInfiniteSentinel(t *testing.T) {
	infinite := ^uint32(0)
	vst3 := &vst3Hosted{info: vst3host.Info{TailSamples: &infinite}}
	if samples, ok := vst3.Tail(); !ok || samples != InfiniteTail {
		t.Errorf("VST3 Tail = %d/%v, want InfiniteTail/true", samples, ok)
	}
	clapHost := &clapHosted{inst: &clap.Instance{Info: &clap.Info{TailSamples: &infinite}}}
	if samples, ok := clapHost.Tail(); !ok || samples != InfiniteTail {
		t.Errorf("CLAP Tail = %d/%v, want InfiniteTail/true", samples, ok)
	}

	noTail := uint32(0)
	vst3 = &vst3Hosted{info: vst3host.Info{TailSamples: &noTail}}
	if samples, ok := vst3.Tail(); !ok || samples != 0 {
		t.Errorf("VST3 kNoTail = %d/%v, want 0/true", samples, ok)
	}
}
