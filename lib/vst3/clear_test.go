package vst3

import "testing"

func TestClearPendingParameters(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

func TestSetStateFailureClearsPendingParameters(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		state func(*testing.T, *Instance) State
	}{
		{
			name: "component",
			state: func(*testing.T, *Instance) State {
				return State{Component: []byte("not a PWC1 stream")}
			},
		},
		{
			name: "controller",
			state: func(t *testing.T, instance *Instance) State {
				t.Helper()
				component, err := instance.ComponentState()
				if err != nil {
					t.Fatalf("ComponentState: %v", err)
				}
				return State{
					Component:  component,
					Controller: []byte("not a PWS1 stream"),
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := activatedFloatInstance(t, 8)
			state := test.state(t, instance)
			if !instance.SetParameterValue(0, 0.9) {
				t.Fatal("SetParameterValue failed")
			}
			if err := instance.SetState(state); err == nil {
				t.Fatal("SetState accepted a malformed state")
			}

			// The queued 0.9 must not reach the component after the failed
			// restore. The fixture's initial gain is 0.5, so an input of 2
			// becomes 1 when the pending automation was discarded.
			inputs := [][]float32{{2, 2, 2, 2}, {2, 2, 2, 2}}
			outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
			if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
				t.Fatalf("ProcessFloat: %v", err)
			}
			for channel := range outputs {
				if got := outputs[channel][0]; got != 1 {
					t.Errorf("output[%d][0] = %v, want 1 (pending automation must be discarded)", channel, got)
				}
			}
		})
	}
}

func TestHalfSettersKeepPendingParameters(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		set  func(*testing.T, *Instance)
	}{
		{
			name: "component",
			set: func(t *testing.T, instance *Instance) {
				t.Helper()
				state, err := instance.ComponentState()
				if err != nil {
					t.Fatalf("ComponentState: %v", err)
				}
				if err := instance.SetComponentState(state); err != nil {
					t.Fatalf("SetComponentState: %v", err)
				}
			},
		},
		{
			name: "controller",
			set: func(t *testing.T, instance *Instance) {
				t.Helper()
				state, err := instance.ControllerState()
				if err != nil {
					t.Fatalf("ControllerState: %v", err)
				}
				if err := instance.SetControllerState(state); err != nil {
					t.Fatalf("SetControllerState: %v", err)
				}
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			instance := activatedFloatInstance(t, 8)
			if !instance.SetParameterValue(0, 0.9) {
				t.Fatal("SetParameterValue failed")
			}
			test.set(t, instance)

			inputs := [][]float32{{2, 2, 2, 2}, {2, 2, 2, 2}}
			outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
			if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
				t.Fatalf("ProcessFloat: %v", err)
			}
			for channel := range outputs {
				if got := outputs[channel][0]; got != 1.8 {
					t.Errorf("output[%d][0] = %v, want 1.8 (half setter must keep pending automation)", channel, got)
				}
			}
		})
	}
}
