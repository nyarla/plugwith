package clap

import (
	"errors"
	"math"
	"testing"
)

func TestParameters(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if got := inst.ParameterCount(); got != 10 {
		t.Fatalf("ParameterCount = %d", got)
	}
	params := inst.Parameters()
	if len(params) != 10 {
		t.Fatalf("Parameters = %d", len(params))
	}
	gain := params[0]
	if gain.ID != 1 || gain.Name != "Gain" || gain.Module != "Main" {
		t.Fatalf("gain parameter = %+v", gain)
	}
	if gain.Min != -20 || gain.Max != 20 || gain.Default != 0 {
		t.Fatalf("gain range = %v..%v default %v", gain.Min, gain.Max, gain.Default)
	}
	if !gain.Automatable() || gain.Stepped() || gain.ReadOnly() {
		t.Fatalf("gain flags = %#x", gain.Flags)
	}
	mode := params[1]
	if !mode.Stepped() || !mode.Enum() || !mode.Automatable() {
		t.Fatalf("mode flags = %#x", mode.Flags)
	}
	if !params[2].ReadOnly() {
		t.Fatalf("readonly flags = %#x", params[2].Flags)
	}
	if !params[3].Bypass() || !params[3].Stepped() {
		t.Fatalf("bypass flags = %#x", params[3].Flags)
	}
	if !params[4].Hidden() || !params[4].ReadOnly() {
		t.Fatalf("ticks flags = %#x", params[4].Flags)
	}
	if names := gain.FlagNames(); len(names) != 1 || names[0] != "automatable" {
		t.Fatalf("gain flag names = %v", names)
	}
	byID, ok := inst.ParameterByID(4)
	if !ok || byID.Name != "Bypass" {
		t.Fatalf("ParameterByID(4) = %+v, %v", byID, ok)
	}
	if _, ok := inst.ParameterByID(999); ok {
		t.Fatal("ParameterByID found an unknown ID")
	}
	if _, ok := inst.Parameter(99); ok {
		t.Fatal("Parameter(99) succeeded")
	}
	if _, ok := inst.Parameter(-1); ok {
		t.Fatal("Parameter(-1) succeeded")
	}
}

func TestParameterText(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if got := inst.ParameterText(1, -6); got != "-6.00 dB" {
		t.Fatalf("gain text = %q", got)
	}
	if got := inst.ParameterText(2, 0); got != "Off" {
		t.Fatalf("mode text = %q", got)
	}
	if got := inst.ParameterText(2, 1); got != "On" {
		t.Fatalf("mode text = %q", got)
	}
	if got := inst.ParameterText(3, 1); got != "Locked" {
		t.Fatalf("readonly text = %q", got)
	}
	if got := inst.ParameterText(999, 0); got != "" {
		t.Fatalf("unknown text = %q", got)
	}
	value, ok := inst.ParameterFromText(2, "Alternative")
	if !ok || value != 2 {
		t.Fatalf("mode parse = %v, %v", value, ok)
	}
	value, ok = inst.ParameterFromText(1, "3.5")
	if !ok || value != 3.5 {
		t.Fatalf("gain parse = %v, %v", value, ok)
	}
	if _, ok := inst.ParameterFromText(2, "nonsense"); ok {
		t.Fatal("invalid mode text was accepted")
	}
	if _, ok := inst.ParameterFromText(1, "not-a-number"); ok {
		t.Fatal("invalid numeric text was accepted")
	}
}

func TestParameterNormalize(t *testing.T) {
	t.Parallel()
	p := Parameter{Min: -20, Max: 20}
	if got := p.Normalize(0); got != 0.5 {
		t.Fatalf("Normalize(0) = %v", got)
	}
	if got := p.Normalize(-100); got != 0 {
		t.Fatalf("Normalize below range = %v", got)
	}
	if got := p.Normalize(100); got != 1 {
		t.Fatalf("Normalize above range = %v", got)
	}
	if got := p.Denormalize(0.5); got != 0 {
		t.Fatalf("Denormalize(0.5) = %v", got)
	}
	if got := p.Denormalize(-1); got != -20 {
		t.Fatalf("Denormalize below range = %v", got)
	}
	if got := p.Denormalize(2); got != 20 {
		t.Fatalf("Denormalize above range = %v", got)
	}
	empty := Parameter{Min: 1, Max: 1}
	if empty.Normalize(1) != 0 || empty.Denormalize(1) != 1 {
		t.Fatal("zero-width range normalization is wrong")
	}
	if p.Normalize(math.NaN()) != 0 || p.Denormalize(math.Inf(1)) != p.Min {
		t.Fatal("non-finite values were not rejected")
	}
}

func TestFlushParameters(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	events, err := inst.FlushParameters([]Event{ParamValueEvent(1, -3)})
	if err != nil {
		t.Fatalf("FlushParameters: %v", err)
	}
	if value, ok := inst.ParameterValue(1); !ok || math.Abs(value-(-3)) > 1e-9 {
		t.Fatalf("gain after flush = %v, %v", value, ok)
	}
	found := false
	for _, event := range events {
		if event.Type == EventParamValue && event.ParamID == 1 && event.Value == -3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("flush output events = %+v", events)
	}

	// Pending SetParameterValue changes are included and cleared.
	if !inst.SetParameterValue(1, -9) {
		t.Fatal("SetParameterValue failed")
	}
	events, err = inst.FlushParameters(nil)
	if err != nil {
		t.Fatal(err)
	}
	if value, _ := inst.ParameterValue(1); value != -9 {
		t.Fatalf("pending parameter was not flushed: %v", value)
	}
	if inst.PendingParameterCount() != 0 {
		t.Fatal("pending parameter was not cleared")
	}
	found = false
	for _, event := range events {
		if event.Type == EventParamValue && event.ParamID == 1 && event.Value == -9 {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending parameter was not echoed: %+v", events)
	}
}

func TestFlushParametersErrors(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-noparams", OpenOptions{})
	if _, err := inst.FlushParameters(nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("FlushParameters without clap.params = %v", err)
	}
	gain := openFixture(t, "gain", OpenOptions{})
	_ = gain.Close()
	if _, err := gain.FlushParameters(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("FlushParameters after Close = %v", err)
	}
	var nilInstance *Instance
	if _, err := nilInstance.FlushParameters(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil FlushParameters = %v", err)
	}
}

func TestNoParams(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-noparams", OpenOptions{})
	if inst.ParameterCount() != 0 {
		t.Fatalf("ParameterCount = %d", inst.ParameterCount())
	}
	if inst.Parameters() != nil {
		t.Fatal("Parameters returned data")
	}
	if _, ok := inst.Parameter(0); ok {
		t.Fatal("Parameter(0) succeeded")
	}
	if _, ok := inst.ParameterByID(1); ok {
		t.Fatal("ParameterByID succeeded")
	}
	if _, ok := inst.ParameterValue(1); ok {
		t.Fatal("ParameterValue succeeded")
	}
	if inst.SetParameterValue(1, 0) {
		t.Fatal("SetParameterValue succeeded")
	}
	if inst.ParameterText(1, 0) != "" {
		t.Fatal("ParameterText returned text")
	}
	if _, ok := inst.ParameterFromText(1, "0"); ok {
		t.Fatal("ParameterFromText succeeded")
	}
}

func TestFlushParametersDoesNotAliasCallerSlice(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	backing := make([]Event, 3)
	backing[0] = ParamValueEvent(1, 0)
	backing[1] = MIDIEvent(7, 0, []byte{0x90, 1, 2})
	beforeType := backing[1].Type
	beforeTime := backing[1].Time
	if !inst.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue failed")
	}
	if _, err := inst.FlushParameters(backing[:1]); err != nil {
		t.Fatal(err)
	}
	if backing[1].Type != beforeType || backing[1].Time != beforeTime {
		t.Fatalf("FlushParameters modified caller-owned capacity: before=%s after=%s",
			beforeType, backing[1].Type)
	}
}

func TestFlushParametersOverflowKeepsPending(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if !inst.SetParameterValue(1, -6) {
		t.Fatal("SetParameterValue failed")
	}
	events := make([]Event, MaxEventsPerBlock+1)
	for index := range events {
		events[index] = MIDIEvent(0, 0, []byte{0x90, 60, 1})
	}
	if _, err := inst.FlushParameters(events); err == nil {
		t.Fatal("FlushParameters accepted too many events")
	}
	if inst.PendingParameterCount() != 1 {
		t.Fatalf("pending parameter was lost: %d", inst.PendingParameterCount())
	}
}

func TestClearPendingParameters(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	defer inst.Close()

	if !inst.SetParameterValue(1, -6) {
		t.Fatal("SetParameterValue failed")
	}
	if got := inst.PendingParameterCount(); got != 1 {
		t.Fatalf("PendingParameterCount = %d, want 1", got)
	}
	inst.ClearPendingParameters()
	if got := inst.PendingParameterCount(); got != 0 {
		t.Fatalf("PendingParameterCount after clear = %d, want 0", got)
	}
}
