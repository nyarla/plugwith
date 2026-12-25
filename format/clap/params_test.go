package clap

import (
	"math"
	"testing"
)

func TestParameters(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if got := inst.ParameterCount(); got != 10 {
		t.Fatalf("ParameterCount = %d, want 10", got)
	}
	gain, ok := inst.ParameterInfo(0)
	if !ok {
		t.Fatal("ParameterInfo(0) is missing")
	}
	if gain.ID != 1 || gain.Name != "Gain" || gain.Module != "Main" {
		t.Errorf("gain = %+v", gain)
	}
	if gain.Min != -20 || gain.Max != 20 || gain.Default != 0 {
		t.Errorf("gain range = %v..%v (%v)", gain.Min, gain.Max, gain.Default)
	}
	if !gain.Automatable() || gain.ReadOnly() || gain.Stepped() || gain.IsBypass() {
		t.Errorf("gain flags = %#x", gain.Flags)
	}

	mode, ok := inst.ParameterInfo(1)
	if !ok {
		t.Fatal("ParameterInfo(1) is missing")
	}
	if !mode.Stepped() || !mode.Enum() || mode.Min != 0 || mode.Max != 2 {
		t.Errorf("mode = %+v", mode)
	}
	readonly, ok := inst.ParameterInfo(2)
	if !ok || !readonly.ReadOnly() || readonly.Automatable() {
		t.Errorf("readonly = %+v (%v)", readonly, ok)
	}
	bypass, ok := inst.ParameterInfo(3)
	if !ok || !bypass.IsBypass() || !bypass.Stepped() {
		t.Errorf("bypass = %+v (%v)", bypass, ok)
	}
	hidden, ok := inst.ParameterInfo(4)
	if !ok || !hidden.Hidden() {
		t.Errorf("hidden = %+v (%v)", hidden, ok)
	}
	if _, ok := inst.ParameterInfo(-1); ok {
		t.Error("ParameterInfo(-1) succeeded")
	}
	if _, ok := inst.ParameterInfo(10); ok {
		t.Error("ParameterInfo(10) succeeded")
	}
	if _, ok := inst.ParameterInfo(1000); ok {
		t.Error("ParameterInfo(1000) succeeded")
	}

	if value, ok := inst.ParameterValue(1); !ok || value != 0 {
		t.Errorf("ParameterValue(1) = %v (%v)", value, ok)
	}
	if _, ok := inst.ParameterValue(999); ok {
		t.Error("ParameterValue(999) succeeded")
	}
	if _, ok := inst.ParameterValue(0); ok {
		t.Error("ParameterValue(0) succeeded")
	}
}

func TestParameterText(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	tests := []struct {
		id    uint32
		value float64
		want  string
	}{
		{1, -10, "-10.00 dB"},
		{1, 0, "+0.00 dB"},
		{2, 0, "Off"},
		{2, 1, "On"},
		{2, 2, "Alternative"},
		{3, 0, "Unlocked"},
		{3, 1, "Locked"},
		{4, 0.5, "Bypassed"},
		{5, 3, "3"},
		{999, 0, ""},
	}
	for _, test := range tests {
		if got := inst.ParameterText(test.id, test.value); got != test.want {
			t.Errorf("ParameterText(%d, %v) = %q, want %q", test.id, test.value, got, test.want)
		}
	}
}

func TestParameterNormalize(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	gain, ok := inst.ParameterInfo(0)
	if !ok {
		t.Fatal("ParameterInfo(0) is missing")
	}
	if got := gain.Normalize(0); math.Abs(got-0.5) > 1e-9 {
		t.Errorf("Normalize(0) = %v, want 0.5", got)
	}
	if got := gain.Normalize(-1000); got != 0 {
		t.Errorf("Normalize below range = %v", got)
	}
	if got := gain.Normalize(1000); got != 1 {
		t.Errorf("Normalize above range = %v", got)
	}
	if got := gain.Denormalize(0.5); math.Abs(got) > 1e-9 {
		t.Errorf("Denormalize(0.5) = %v, want 0", got)
	}
	if got := gain.Denormalize(2); got != gain.Max {
		t.Errorf("Denormalize above range = %v", got)
	}
	if got := gain.Denormalize(-1); got != gain.Min {
		t.Errorf("Denormalize below range = %v", got)
	}
}
