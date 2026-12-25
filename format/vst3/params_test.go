package vst3

import (
	"math"
	"strings"
	"testing"

	core "github.com/nyarla/plugwith/lib/vst3"
)

func TestInstanceParameters(t *testing.T) {
	t.Parallel()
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
	if gain.Value != 0.5 || gain.Plain != 50 || gain.StepCount != 100 || !gain.CanAutomate() {
		t.Errorf("gain values = %+v", gain)
	}
	if gain.Display != "+50.00" {
		t.Errorf("gain display = %q", gain.Display)
	}
	if got := strings.Join(gain.FlagNames, ","); got != "canAutomate" {
		t.Errorf("gain FlagNames = %q", got)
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

func TestParameterFlags(t *testing.T) {
	t.Parallel()
	table := []struct {
		flag   int32
		name   string
		method func(Parameter) bool
	}{
		{core.ParameterCanAutomate, "canAutomate", Parameter.CanAutomate},
		{core.ParameterReadOnly, "readOnly", Parameter.ReadOnly},
		{core.ParameterWrapAround, "wrapAround", Parameter.WrapAround},
		{core.ParameterIsList, "list", Parameter.IsList},
		{core.ParameterHidden, "hidden", Parameter.IsHidden},
		{core.ParameterProgramChange, "programChange", Parameter.IsProgramChange},
		{core.ParameterIsBypass, "bypass", Parameter.IsBypass},
	}
	for _, tc := range table {
		parameter := Parameter{Flags: tc.flag}
		if !tc.method(parameter) {
			t.Errorf("%s flag method returned false", tc.name)
		}

		other := Parameter{Flags: 1 << 20}
		if tc.method(other) {
			t.Errorf("%s flag method returned true for an unrelated flag", tc.name)
		}
	}
}

func TestParameterOutOfRange(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if _, ok := inst.Parameter(-1); ok {
		t.Error("Parameter(-1) succeeded")
	}
	if _, ok := inst.Parameter(2); ok {
		t.Error("Parameter(2) succeeded")
	}
	if _, ok := inst.Parameter(100); ok {
		t.Error("Parameter(100) succeeded")
	}
	if got := inst.ParameterString(99, 0); got != "" {
		t.Errorf("ParameterString(unknown) = %q", got)
	}
	if _, ok := inst.ParameterValue(99); ok {
		t.Error("ParameterValue(unknown) succeeded")
	}
}

func TestSetParameterValueValidation(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if !inst.SetParameterValue(0, 0) {
		t.Error("SetParameterValue(0, 0) = false")
	}
	if !inst.SetParameterValue(0, 1) {
		t.Error("SetParameterValue(0, 1) = false")
	}
	if !inst.SetParameterValue(0, 2) {
		t.Error("SetParameterValue(0, 2) = false; the host must clamp")
	}
	if !inst.SetParameterValue(0, -1) {
		t.Error("SetParameterValue(0, -1) = false; the host must clamp")
	}
	if inst.SetParameterValue(99, 0.5) {
		t.Error("SetParameterValue(unknown) = true")
	}
	if inst.SetParameterValue(0, math.NaN()) {
		t.Error("SetParameterValue(NaN) = true")
	}
	if inst.SetParameterValue(0, math.Inf(1)) {
		t.Error("SetParameterValue(+Inf) = true")
	}
}

func TestSetParameterValuePersists(t *testing.T) {
	t.Parallel()
	info, module := probeMulti(t)
	inst, err := Open(module, OpenOptions{PluginID: info.UniqueID})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if got := inst.ParameterCount(); got != 4 {
		t.Fatalf("ParameterCount = %d, want 4", got)
	}
	if !inst.SetParameterValue(0, 0.25) {
		t.Fatal("SetParameterValue(0, 0.25) = false")
	}
	value, ok := inst.ParameterValue(0)
	if !ok || value != 0.25 {
		t.Errorf("ParameterValue(0) = %v, %v; want 0.25", value, ok)
	}
	parameter, ok := inst.Parameter(0)
	if !ok {
		t.Fatal("Parameter(0) is missing")
	}
	if parameter.Value != 0.25 || parameter.Plain != 25 || parameter.Display != "+25.00" {
		t.Errorf("Parameter(0) = %+v", parameter)
	}

	readOnly, ok := inst.Parameter(3)
	if !ok || !readOnly.ReadOnly() {
		t.Fatalf("Parameter(3) = %+v, want a read-only parameter", readOnly)
	}
	if inst.SetParameterValue(readOnly.ID, 0.9) {
		t.Error("SetParameterValue accepted a read-only parameter")
	}
	if value, _ := inst.ParameterValue(readOnly.ID); value != 0.5 {
		t.Errorf("read-only value changed to %v", value)
	}
}

func TestParameterMethodsAfterClose(t *testing.T) {
	t.Parallel()
	module := buildModule(t)
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if got := inst.ParameterCount(); got != 0 {
		t.Errorf("ParameterCount after Close = %d", got)
	}
	if _, ok := inst.Parameter(0); ok {
		t.Error("Parameter after Close succeeded")
	}
	if _, ok := inst.ParameterValue(0); ok {
		t.Error("ParameterValue after Close succeeded")
	}
	if inst.SetParameterValue(0, 0.5) {
		t.Error("SetParameterValue after Close succeeded")
	}
	if got := inst.ParameterString(0, 0.5); got != "" {
		t.Errorf("ParameterString after Close = %q", got)
	}
}

// probeMulti returns the first audio class and the module path of the
// multi-class fixture. The multi-class fixture is also the richest controller
// fixture (four parameters including a read-only one).
func probeMulti(t *testing.T) (Info, string) {
	t.Helper()
	module := fixtureModule(t, "multi")
	infos, err := Probe(module)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) == 0 {
		t.Fatal("Probe returned no classes")
	}
	return infos[0], module
}
