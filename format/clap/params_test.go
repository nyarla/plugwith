package clap

import (
	"path/filepath"
	"testing"
)

func TestInstanceParameters(t *testing.T) {
	path := buildSource(t, filepath.Join("testdata", "gain.c"), "-DPLUGWITH_PARAMS")
	inst, err := Open(path, OpenOptions{SampleRate: 48000, MaxFrames: 64})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if got := inst.ParameterCount(); got != 2 {
		t.Fatalf("ParameterCount = %d, want 2", got)
	}
	gain, ok := inst.ParameterInfo(0)
	if !ok {
		t.Fatal("ParameterInfo(0) is missing")
	}
	if gain.Name != "Gain" || gain.Min != -20 || gain.Max != 20 || gain.Default != 0 {
		t.Errorf("gain info = %+v", gain)
	}
	if !gain.Automatable() || gain.ReadOnly() || gain.Stepped() {
		t.Errorf("gain flags = %#x", gain.Flags)
	}
	if mode, ok := inst.ParameterInfo(1); !ok || !mode.Stepped() || mode.Max-mode.Min != 1 {
		t.Errorf("mode info = %+v (%v)", mode, ok)
	}
	if got := inst.ParameterText(gain.ID, -10); got != "-10.00" {
		t.Errorf("ParameterText = %q, want -10.00", got)
	}

	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inputs := [][]float32{make([]float32, 64), make([]float32, 64)}
	outputs := [][]float32{make([]float32, 64), make([]float32, 64)}
	inst.QueueParameter(gain.ID, 5)
	if _, err := inst.Process(ProcessFrame{Frames: 64, Inputs: inputs, Outputs: outputs}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if value, ok := inst.ParameterValue(gain.ID); !ok || value != 5 {
		t.Errorf("ParameterValue = %v (%v), want 5", value, ok)
	}
}
