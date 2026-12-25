package clap

import (
	"errors"
	"testing"

	core "github.com/nyarla/plugwith/lib/clap"
)

func TestOpenInfoLatencyAndTail(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 64 {
		t.Errorf("LatencySamples = %v, want 64", inst.Info.LatencySamples)
	}
	if inst.Info.TailSamples == nil || *inst.Info.TailSamples != 128 {
		t.Errorf("TailSamples = %v, want 128", inst.Info.TailSamples)
	}

	infos, err := Probe(fixtureModule(t, "gain"))
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if infos[0].LatencySamples != nil || infos[0].TailSamples != nil {
		t.Errorf("Probe latency/tail = %v/%v, want nil", infos[0].LatencySamples, infos[0].TailSamples)
	}
}

func TestStateRoundTrip(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if !inst.HasState() {
		t.Fatal("HasState = false")
	}
	if err := inst.Activate(48000, 1, 8); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inst.QueueParameter(1, 0.8)
	processOnce(t, inst, 8)
	if value, _ := inst.ParameterValue(1); value != 0.8 {
		t.Fatalf("ParameterValue(1) = %v before save, want 0.8", value)
	}

	saved, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(saved) == 0 {
		t.Fatal("State returned an empty stream")
	}

	inst.QueueParameter(1, 0)
	processOnce(t, inst, 8)
	if value, _ := inst.ParameterValue(1); value != 0 {
		t.Fatalf("ParameterValue(1) = %v after reset, want 0", value)
	}
	inst.QueueParameter(1, 0.1)
	if err := inst.SetState(saved); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if value, _ := inst.ParameterValue(1); value != 0.8 {
		t.Fatalf("ParameterValue(1) = %v after restore, want 0.8", value)
	}
	if got := inst.PendingParameterCount(); got != 0 {
		t.Errorf("PendingParameterCount after restore = %d, want 0", got)
	}
}

func TestStateWithoutExtension(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-nostate"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if inst.HasState() {
		t.Fatal("HasState = true for a plugin without clap.state")
	}
	if _, err := inst.State(); !errors.Is(err, core.ErrUnsupported) {
		t.Errorf("State = %v, want ErrUnsupported", err)
	}
	if err := inst.SetState(nil); !errors.Is(err, core.ErrUnsupported) {
		t.Errorf("SetState = %v, want ErrUnsupported", err)
	}
}

func TestProcessOutputParameterChanges(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 8); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	result, err := inst.Process(ProcessFrame{
		Frames:  8,
		Inputs:  [][]float32{make([]float32, 8), make([]float32, 8)},
		Outputs: [][]float32{make([]float32, 8), make([]float32, 8)},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if len(result.ParameterChanges) != 2 {
		t.Fatalf("ParameterChanges = %+v, want two changes", result.ParameterChanges)
	}
	first, second := result.ParameterChanges[0], result.ParameterChanges[1]
	if first.ID != 1 || first.Frame != 0 || first.Value != 0 {
		t.Errorf("first change = %+v, want ID 1 at frame 0 with 0", first)
	}
	if second.ID != 5 || second.Frame != 7 {
		t.Errorf("second change = %+v, want ID 5 at frame 7", second)
	}
}

func TestProcessContextIsDeliveredToThePlugin(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 8); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	context := &ProcessContext{
		Flags:        TransportHasTempo | TransportIsPlaying,
		SongPosBeats: 3 << 31,
		Tempo:        140,
	}
	inst.SetProcessContext(context)
	if got, ok := inst.ProcessContext(); !ok || got != *context {
		t.Fatalf("ProcessContext = %+v/%v, want %+v/true", got, ok, *context)
	}

	processOnce(t, inst, 8)
	if value, _ := inst.ParameterValue(8); value != 140 {
		t.Errorf("tempo seen by plugin = %v, want 140", value)
	}
	flags, _ := inst.ParameterValue(9)
	if uint32(flags)&TransportIsPlaying == 0 {
		t.Errorf("transport flags seen by plugin = %#x, want TransportIsPlaying", uint32(flags))
	}

	inst.ClearProcessContext()
	if _, ok := inst.ProcessContext(); ok {
		t.Error("ProcessContext still reports a context after Clear")
	}
}

func processOnce(t *testing.T, inst *Instance, frames int) {
	t.Helper()
	inputs := [][]float32{make([]float32, frames), make([]float32, frames)}
	outputs := [][]float32{make([]float32, frames), make([]float32, frames)}
	if _, err := inst.Process(ProcessFrame{Frames: frames, Inputs: inputs, Outputs: outputs}); err != nil {
		t.Fatalf("Process: %v", err)
	}
}
