package vst3

import (
	"bytes"
	"strings"
	"testing"
)

func TestComponentStateRoundTrip(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.Activate(48000, 32, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	initial, err := instance.ComponentState()
	if err != nil {
		t.Fatalf("ComponentState: %v", err)
	}
	parsed := parseComponentState(t, initial)
	if parsed.Gain != 0.5 {
		t.Errorf("initial gain = %v", parsed.Gain)
	}

	// Change the gain and process one block so the component keeps the new
	// value in its own state.
	if !instance.SetParameterValue(0, 0.75) {
		t.Fatal("SetParameterValue failed")
	}
	if _, err := instance.ProcessFloat(1, [][]float32{{1}, {1}}, [][]float32{{0}, {0}}, nil); err != nil {
		t.Fatal(err)
	}
	changed, err := instance.ComponentState()
	if err != nil {
		t.Fatal(err)
	}
	if parseComponentState(t, changed).Gain != 0.75 {
		t.Errorf("changed gain = %v", parseComponentState(t, changed).Gain)
	}
	if bytes.Equal(initial, changed) {
		t.Error("component state did not change")
	}

	// Restoring the old state updates both the component and the controller
	// through setComponentState.
	if err := instance.SetComponentState(initial); err != nil {
		t.Fatalf("SetComponentState: %v", err)
	}
	if value, _ := instance.ParameterValue(0); value != 0.5 {
		t.Errorf("gain after restore = %v, want 0.5", value)
	}
	if _, err := instance.ProcessFloat(1, [][]float32{{1}, {1}}, [][]float32{{0}, {0}}, nil); err != nil {
		t.Fatal(err)
	}
	if parsed := parseComponentState(t, mustState(t, instance)); parsed.Gain != 0.5 {
		t.Errorf("component gain after restore = %v", parsed.Gain)
	}
}

func mustState(t *testing.T, instance *Instance) []byte {
	t.Helper()
	state, err := instance.ComponentState()
	if err != nil {
		t.Fatalf("ComponentState: %v", err)
	}
	return state
}

func TestComponentStateInvalid(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.SetComponentState([]byte("bad")); err == nil {
		t.Error("SetComponentState accepted invalid data")
	}
	if err := instance.SetComponentState(nil); err == nil {
		t.Error("SetComponentState accepted an empty stream")
	}
	// A valid magic with a truncated payload must also fail.
	truncated := []byte("PWC1\x00\x00")
	if err := instance.SetComponentState(truncated); err == nil {
		t.Error("SetComponentState accepted a truncated payload")
	}
}

func TestControllerStateRoundTrip(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	initial, err := instance.ControllerState()
	if err != nil {
		t.Fatalf("ControllerState: %v", err)
	}
	values := parseControllerState(t, initial)
	if values != [4]float64{0.5, 1.0, 0.0, 0.5} {
		t.Errorf("initial controller values = %v", values)
	}

	if !instance.SetParameterValue(0, 0.125) || !instance.SetParameterValue(1, 0.0) {
		t.Fatal("SetParameterValue failed")
	}
	changed, err := instance.ControllerState()
	if err != nil {
		t.Fatal(err)
	}
	if parseControllerState(t, changed) != [4]float64{0.125, 0.0, 0.0, 0.5} {
		t.Errorf("changed controller values = %v", parseControllerState(t, changed))
	}

	if err := instance.SetControllerState(initial); err != nil {
		t.Fatalf("SetControllerState: %v", err)
	}
	restored, err := instance.ControllerState()
	if err != nil {
		t.Fatal(err)
	}
	if parseControllerState(t, restored) != [4]float64{0.5, 1.0, 0.0, 0.5} {
		t.Errorf("restored controller values = %v", parseControllerState(t, restored))
	}
}

func TestControllerStateInvalid(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.SetControllerState([]byte("bad")); err == nil {
		t.Error("SetControllerState accepted invalid data")
	}
	if err := instance.SetControllerState(nil); err == nil {
		t.Error("SetControllerState accepted an empty stream")
	}
}

func TestCombinedState(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if !instance.SetParameterValue(0, 0.125) || !instance.SetParameterValue(1, 0) {
		t.Fatal("SetParameterValue failed")
	}
	state, err := instance.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(state.Component) == 0 || len(state.Controller) == 0 {
		t.Fatalf("State halves are empty: %+v", state)
	}
	if parseComponentState(t, state.Component).Gain != 0.5 {
		// The component only sees a parameter after a process call.
		t.Logf("component gain before process = %v", parseComponentState(t, state.Component).Gain)
	}

	if !instance.SetParameterValue(0, 0.5) || !instance.SetParameterValue(1, 1) {
		t.Fatal("SetParameterValue reset failed")
	}
	if err := instance.SetState(state); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if value, _ := instance.ParameterValue(0); value != 0.125 {
		t.Errorf("gain after SetState = %v", value)
	}
	controller, err := instance.ControllerState()
	if err != nil {
		t.Fatal(err)
	}
	if parseControllerState(t, controller) != [4]float64{0.125, 0, 0, 0.5} {
		t.Errorf("controller state after SetState = %v", parseControllerState(t, controller))
	}
}

func TestCombinedStateEmpty(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	// The fixture implements a state format and rejects an empty stream, so
	// the error must mention the component half.
	if err := instance.SetState(State{}); err == nil {
		t.Error("SetState(empty) returned no error")
	} else if !strings.Contains(err.Error(), "component state") {
		t.Errorf("SetState(empty) = %v", err)
	}
}

func TestStateSizeLimit(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	oversized := make([]byte, (64<<20)+1)
	if err := instance.SetComponentState(oversized); err == nil {
		t.Error("SetComponentState accepted an oversized buffer")
	} else if !strings.Contains(err.Error(), "oversized") {
		t.Errorf("SetComponentState error = %v, want an oversized-buffer error", err)
	}
	if err := instance.SetControllerState(oversized); err == nil {
		t.Error("SetControllerState accepted an oversized buffer")
	} else if !strings.Contains(err.Error(), "oversized") {
		t.Errorf("SetControllerState error = %v, want an oversized-buffer error", err)
	}
}
