package clap

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
)

func TestStateRoundTrip(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if !inst.HasState() {
		t.Fatal("fixture has no state extension")
	}
	if !inst.SetParameterValue(1, -12) || !inst.SetParameterValue(2, 2) {
		t.Fatal("SetParameterValue failed")
	}
	if _, err := inst.FlushParameters(nil); err != nil {
		t.Fatal(err)
	}
	state, err := inst.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(state.Data) != 40 {
		t.Fatalf("state size = %d, want 40", len(state.Data))
	}
	if string(state.Data[:4]) != "PWC1" {
		t.Fatalf("state magic = %q", state.Data[:4])
	}
	if got := binary.LittleEndian.Uint32(state.Data[4:8]); got != 1 {
		t.Fatalf("state version = %d", got)
	}
	if got := math.Float64frombits(binary.LittleEndian.Uint64(state.Data[8:])); got != -12 {
		t.Fatalf("saved gain = %v", got)
	}

	restored := openFixture(t, "gain", OpenOptions{})
	if err := restored.SetState(state); err != nil {
		t.Fatalf("SetState: %v", err)
	}
	if value, _ := restored.ParameterValue(1); value != -12 {
		t.Fatalf("restored gain = %v", value)
	}
	if value, _ := restored.ParameterValue(2); value != 2 {
		t.Fatalf("restored mode = %v", value)
	}

	data, err := restored.StateData()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, state.Data) {
		t.Fatalf("state data changed after restore")
	}
}

func TestStateErrors(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if err := inst.SetStateData([]byte("nope")); err == nil {
		t.Fatal("short state was accepted")
	}
	if err := inst.SetStateData(nil); err == nil {
		t.Fatal("empty state was accepted")
	}
	if err := inst.SetStateData(make([]byte, MaxStateSize+1)); err == nil {
		t.Fatal("oversized state was accepted")
	}
	if err := inst.SetState(State{Data: []byte("bad")}); err == nil {
		t.Fatal("bad State value was accepted")
	}
}

func TestStateUnsupported(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-nostate", OpenOptions{})
	if inst.HasState() {
		t.Fatal("HasState = true")
	}
	if _, err := inst.State(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("State = %v, want ErrUnsupported", err)
	}
	if _, err := inst.StateData(); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("StateData = %v, want ErrUnsupported", err)
	}
	if err := inst.SetStateData([]byte("x")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("SetStateData = %v, want ErrUnsupported", err)
	}
}

func TestStatePluginFailure(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-statefail", OpenOptions{})
	if !inst.HasState() {
		t.Fatal("state-fail fixture lost clap.state")
	}
	if _, err := inst.State(); err == nil {
		t.Fatal("State succeeded")
	}
	if err := inst.SetStateData([]byte("x")); err == nil {
		t.Fatal("SetStateData succeeded")
	}
}

func TestStateAfterClose(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	_ = inst.Close()
	if _, err := inst.State(); !errors.Is(err, ErrClosed) {
		t.Fatalf("State after Close = %v", err)
	}
	if err := inst.SetStateData([]byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("SetStateData after Close = %v", err)
	}
	var nilInstance *Instance
	if _, err := nilInstance.State(); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil State = %v", err)
	}
	if err := nilInstance.SetStateData(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil SetStateData = %v", err)
	}
}
