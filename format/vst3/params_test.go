package vst3

import "testing"

func TestInstanceParameters(t *testing.T) {
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if got := inst.ParameterCount(); got != 2 {
		t.Fatalf("ParameterCount = %d, want 2", got)
	}
	gain, ok := inst.Parameter(0)
	if !ok {
		t.Fatal("Parameter(0) is missing")
	}
	if gain.Name != "Gain" || gain.ShortName != "G" || gain.Unit != "dB" {
		t.Errorf("gain parameter = %+v", gain)
	}
	if gain.Value != 0.5 || gain.StepCount != 100 || !gain.CanAutomate() {
		t.Errorf("gain values = %+v", gain)
	}
	if gain.Display != "+50.00" {
		t.Errorf("gain display = %q", gain.Display)
	}
	if got := inst.ParameterString(0, 0.25); got != "+25.00" {
		t.Errorf("ParameterString = %q, want +25.00", got)
	}
	if !inst.SetParameterValue(0, 0.25) {
		t.Error("SetParameterValue returned false")
	}
	// The fixture's controller does not persist setParamNormalized, so only
	// verify that the call reaches the controller without an error.
	if got := inst.ParameterString(1, 0.75); got != "B" {
		t.Errorf("ParameterString(1) = %q, want B", got)
	}
}
