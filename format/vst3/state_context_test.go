package vst3

import (
	"bytes"
	"errors"
	"testing"

	core "github.com/nyarla/plugwith/lib/vst3"
)

func TestStateRoundTrip(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	before, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(before.Component) == 0 {
		t.Fatal("component state is empty")
	}
	if len(before.Controller) == 0 {
		t.Fatal("controller state is empty")
	}
	original, ok := inst.ParameterValue(0)
	if !ok {
		t.Fatal("ParameterValue(0) is not available")
	}

	if !inst.SetParameterValue(0, 0.9) {
		t.Fatal("SetParameterValue(0) = false")
	}
	if got, _ := inst.ParameterValue(0); got == original {
		t.Fatalf("ParameterValue(0) = %v after set, want a changed value", got)
	}

	if err := inst.SetState(before); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if got, ok := inst.ParameterValue(0); !ok || got != original {
		t.Fatalf("ParameterValue(0) after restore = %v/%v, want %v/true", got, ok, original)
	}
}

func TestStateComponentOnlyForPluginWithoutController(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "nocontroller"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	state, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(state.Component) == 0 {
		t.Error("component state is empty")
	}
	if len(state.Controller) != 0 {
		t.Errorf("controller state = %d bytes, want none", len(state.Controller))
	}
	if err := inst.SetState(state); err != nil {
		t.Errorf("SetState with a component-only state: %v", err)
	}
}

func TestSetStateRejectsMalformedComponent(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	before, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	err = inst.SetState(State{Component: []byte("not a PWC1 stream")})
	if err == nil {
		t.Fatal("SetState accepted a malformed component stream")
	}
	if bytes.Equal(before.Component, []byte("not a PWC1 stream")) {
		t.Fatal("test state unexpectedly equals the malformed stream")
	}
}

func TestStateAfterClose(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := inst.State(); !errors.Is(err, core.ErrClosed) {
		t.Errorf("State after Close = %v, want ErrClosed", err)
	}
	if err := inst.SetState(State{}); !errors.Is(err, core.ErrClosed) {
		t.Errorf("SetState after Close = %v, want ErrClosed", err)
	}
}

func TestOutputParameterChanges(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 8, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	in := [][]float32{{1, 2, 3, 4}, {5, 6, 7, 8}}
	out := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	changes := inst.OutputParameterChanges()
	if len(changes) != 1 {
		t.Fatalf("OutputParameterChanges = %v, want one change", changes)
	}
	if changes[0].ID != 0 || changes[0].SampleOffset != 0 || changes[0].Value != 0.5 {
		t.Errorf("change = %+v, want ID 0 at frame 0 with 0.5", changes[0])
	}

	// A second process call replaces the previous output list.
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatalf("second ProcessFloat: %v", err)
	}
	if got := inst.OutputParameterChanges(); len(got) != 1 {
		t.Errorf("second OutputParameterChanges = %v, want one change", got)
	}
}

func TestProcessContextRoundTripAndClear(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 8, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	want := ProcessContext{
		State:                 ProcessPlaying | ProcessTempoValid | ProcessTimeSigValid,
		SampleRate:            48000,
		ProjectTimeSamples:    1234,
		ContinuousTimeSamples: 5678,
		ProjectTimeMusic:      8,
		BarPositionMusic:      8,
		Tempo:                 140,
		TimeSigNumerator:      3,
		TimeSigDenominator:    4,
	}
	inst.SetProcessContext(want)
	inputs := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := inst.ProcessFloat(4, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if got := inst.ProcessContext(); got != want {
		t.Errorf("ProcessContext = %+v, want %+v", got, want)
	}
	inst.ClearProcessContext()
	if got := inst.ProcessContext(); got != (ProcessContext{}) {
		t.Errorf("ProcessContext after Clear = %+v, want zero", got)
	}
}

func TestSetStateFailureClearsPendingParameters(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		state State
	}{
		{"component", State{Component: []byte("not a PWC1 stream")}},
		{"controller", State{Controller: []byte("not a PWS1 stream")}},
	} {
		t.Run(test.name, func(t *testing.T) {
			inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer inst.Close()
			if err := inst.Activate(48000, 8, false); err != nil {
				t.Fatalf("Activate: %v", err)
			}

			if !inst.SetParameterValue(0, 0.9) {
				t.Fatal("SetParameterValue(0) = false")
			}
			if err := inst.SetState(test.state); err == nil {
				t.Fatal("SetState accepted a malformed state")
			}

			// The queued 0.9 must not reach the component after the failed
			// restore. The fixture's initial gain is 0.5, so an input of 2
			// becomes 1 when the pending automation was discarded.
			inputs := [][]float32{{2, 2, 2, 2}, {2, 2, 2, 2}}
			outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
			if _, err := inst.ProcessFloat(4, inputs, outputs, nil); err != nil {
				t.Fatalf("ProcessFloat: %v", err)
			}
			for channel := range outputs {
				if got := outputs[channel][0]; got != 1 {
					t.Errorf("output[%d][0] = %v, want 1 (pending automation was applied)", channel, got)
				}
			}
		})
	}
}

func TestSetStateEmptyIsNoOp(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "floatonly"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.SetState(State{}); err != nil {
		t.Errorf("SetState(empty) = %v, want nil", err)
	}
}
