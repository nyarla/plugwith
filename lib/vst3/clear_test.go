package vst3

import "testing"

func TestClearPendingParameters(t *testing.T) {
	instance := activatedFloatInstance(t, 8)
	if !instance.SetParameterValue(0, 0.75) {
		t.Fatal("SetParameterValue failed")
	}
	instance.ClearPendingParameters()
	inputs := [][]float32{{1, 1, 1, 1}, {1, 1, 1, 1}}
	outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	state, err := instance.ComponentState()
	if err != nil {
		t.Fatalf("ComponentState: %v", err)
	}
	if got := parseComponentState(t, state).Gain; got != 0.5 {
		t.Errorf("component gain = %v after clearing pending automation, want 0.5", got)
	}
}

func TestClearProcessContextRestoresDefault(t *testing.T) {
	instance := activatedFloatInstance(t, 8)
	instance.SetProcessContext(ProcessContext{
		State:              ProcessPlaying | ProcessTempoValid,
		ProjectTimeSamples: 100,
		Tempo:              90,
	})
	instance.ClearProcessContext()
	inputs := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	context := instance.ProcessContext()
	if context.Tempo != 120 {
		t.Errorf("tempo after clear = %v, want the default 120", context.Tempo)
	}
	if context.State&ProcessTempoValid == 0 {
		t.Errorf("state after clear = %#x, want the default tempo flag", context.State)
	}
}
