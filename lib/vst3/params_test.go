package vst3

import (
	"math"
	"slices"
	"testing"
	"unicode/utf8"
)

func TestParameters(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if got := instance.ParameterCount(); got != 4 {
		t.Fatalf("ParameterCount = %d, want 4", got)
	}

	gain, ok := instance.Parameter(0)
	if !ok {
		t.Fatal("Parameter(0) failed")
	}
	if gain.ID != 0 || gain.Name != "Gain" || gain.ShortName != "G" || gain.Unit != "dB" {
		t.Errorf("gain = %+v", gain)
	}
	if gain.StepCount != 100 || gain.DefaultValue != 0.5 || gain.Value != 0.5 {
		t.Errorf("gain values = %+v", gain)
	}
	if !gain.CanAutomate() || gain.ReadOnly() || gain.IsList() || gain.IsHidden() {
		t.Errorf("gain flags = %+v", gain.Flags)
	}
	if got := gain.FlagNames(); !slices.Equal(got, []string{"canAutomate"}) {
		t.Errorf("gain FlagNames = %v", got)
	}
	if got := instance.ParameterString(gain.ID, 0.5); got != "+50.00" {
		t.Errorf("gain display = %q", got)
	}
	if got := instance.ParameterString(gain.ID, 0.25); got != "+25.00" {
		t.Errorf("gain display at 0.25 = %q", got)
	}
	if plain, ok := instance.ParameterToPlain(gain.ID, 0.25); !ok || plain != 25 {
		t.Errorf("ParameterToPlain = %v, %v", plain, ok)
	}
	if normalized, ok := instance.ParameterFromPlain(gain.ID, 25); !ok || normalized != 0.25 {
		t.Errorf("ParameterFromPlain = %v, %v", normalized, ok)
	}
	if _, ok := instance.ParameterToPlain(999, 0.25); ok {
		t.Error("ParameterToPlain(999) unexpectedly succeeded")
	}
	if _, ok := instance.ParameterFromPlain(999, 25); ok {
		t.Error("ParameterFromPlain(999) unexpectedly succeeded")
	}
	mode, ok := instance.Parameter(1)
	if !ok {
		t.Fatal("Parameter(1) failed")
	}
	if mode.Name != "Mode" || !mode.IsList() || mode.CanAutomate() || mode.Value != 1 {
		t.Errorf("mode = %+v", mode)
	}
	if got := instance.ParameterString(mode.ID, 0.1); got != "A" {
		t.Errorf("mode display A = %q", got)
	}
	if got := instance.ParameterString(mode.ID, 0.9); got != "B" {
		t.Errorf("mode display B = %q", got)
	}
	// Non-gain parameters use the identity conversion in the fixture.
	if plain, ok := instance.ParameterToPlain(mode.ID, 0.75); !ok || plain != 0.75 {
		t.Errorf("mode ParameterToPlain = %v, %v", plain, ok)
	}

	trigger, ok := instance.Parameter(2)
	if !ok {
		t.Fatal("Parameter(2) failed")
	}
	if trigger.Name != "Trigger" || trigger.DefaultValue != 0 || trigger.Value != 0 {
		t.Errorf("trigger = %+v", trigger)
	}

	readOnly, ok := instance.Parameter(3)
	if !ok {
		t.Fatal("Parameter(3) failed")
	}
	if readOnly.Name != "Read Only" || !readOnly.ReadOnly() || readOnly.CanAutomate() {
		t.Errorf("read-only parameter = %+v", readOnly)
	}
	if got := instance.ParameterString(readOnly.ID, 0.5); got != "locked" {
		t.Errorf("read-only display = %q", got)
	}
	if _, ok := instance.Parameter(4); ok {
		t.Error("Parameter(4) unexpectedly succeeded")
	}
	if _, ok := instance.Parameter(-1); ok {
		t.Error("Parameter(-1) unexpectedly succeeded")
	}

	byID, ok := instance.ParameterByID(1)
	if !ok || byID.Name != "Mode" {
		t.Errorf("ParameterByID = %+v, %v", byID, ok)
	}
	if _, ok := instance.ParameterByID(999); ok {
		t.Error("ParameterByID(999) unexpectedly succeeded")
	}
}

func TestParameterValueAndSet(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if value, ok := instance.ParameterValue(0); !ok || value != 0.5 {
		t.Errorf("ParameterValue(0) = %v, %v", value, ok)
	}
	if _, ok := instance.ParameterValue(999); ok {
		t.Error("ParameterValue(999) unexpectedly succeeded")
	}
	if !instance.SetParameterValue(0, 0.25) {
		t.Fatal("SetParameterValue failed")
	}
	if value, _ := instance.ParameterValue(0); value != 0.25 {
		t.Errorf("value after set = %v", value)
	}
	// Read-only parameters cannot be changed from the host.
	if instance.SetParameterValue(3, 0.9) {
		t.Error("SetParameterValue changed a read-only parameter")
	}
	if value, _ := instance.ParameterValue(3); value != 0.5 {
		t.Errorf("read-only value = %v", value)
	}
	// Values are clamped to [0, 1].
	if !instance.SetParameterValue(0, 2.0) {
		t.Fatal("SetParameterValue(2.0) failed")
	}
	if value, _ := instance.ParameterValue(0); value != 1.0 {
		t.Errorf("clamped high value = %v", value)
	}
	if !instance.SetParameterValue(0, -2.0) {
		t.Fatal("SetParameterValue(-2.0) failed")
	}
	if value, _ := instance.ParameterValue(0); value != 0.0 {
		t.Errorf("clamped low value = %v", value)
	}
	if instance.SetParameterValue(999, 0.5) {
		t.Error("SetParameterValue(999) unexpectedly succeeded")
	}
	if got := instance.ParameterString(999, 0.5); got != "" {
		t.Errorf("ParameterString(999) = %q", got)
	}
}

func TestSetParameterValueIgnoresPluginResult(t *testing.T) {
	instance := openFixtureInstance(t)
	t.Setenv("PW_VST3_FIXTURE_PARAM_FALSE", "1")
	if !instance.SetParameterValue(0, 0.25) {
		t.Fatal("SetParameterValue returned false even though the value was queued")
	}
	if value, _ := instance.ParameterValue(0); value != 0.25 {
		t.Errorf("value = %v, want 0.25", value)
	}
}

func TestParameterChangesFromEditor(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if changes := instance.TakeParameterChanges(); changes != nil {
		t.Fatalf("initial parameter changes = %+v", changes)
	}
	// The fixture's Trigger parameter asks the editor side to emit a gain
	// performEdit and a restartComponent(kParamValuesChanged).
	if !instance.SetParameterValue(2, 1) {
		t.Fatal("SetParameterValue(trigger) failed")
	}
	changes := instance.TakeParameterChanges()
	if len(changes) != 1 {
		t.Fatalf("parameter changes = %+v", changes)
	}
	if changes[0].ID != 0 || changes[0].Value != 0.25 {
		t.Errorf("parameter change = %+v", changes[0])
	}
	if again := instance.TakeParameterChanges(); again != nil {
		t.Errorf("TakeParameterChanges did not clear: %+v", again)
	}
	flags := instance.TakeRestartFlags()
	if flags&RestartParamValuesChanged == 0 {
		t.Errorf("restart flags = %d, want RestartParamValuesChanged", flags)
	}
	if flags := instance.TakeRestartFlags(); flags != 0 {
		t.Errorf("restart flags were not cleared: %d", flags)
	}
}

func TestPrograms(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	lists := instance.ProgramLists()
	if len(lists) != 1 {
		t.Fatalf("ProgramLists = %+v", lists)
	}
	if lists[0].ID != 0 || lists[0].Name != "Programs" || lists[0].ProgramCount != 2 {
		t.Errorf("program list = %+v", lists[0])
	}
	if lists[0].UnitID != 0 {
		t.Errorf("program list unit = %d, want 0", lists[0].UnitID)
	}
	names := instance.ProgramNames(lists[0].ID)
	if !slices.Equal(names, []string{"Init", "Loud"}) {
		t.Errorf("ProgramNames = %v", names)
	}
	if name, ok := instance.ProgramName(lists[0].ID, 1); !ok || name != "Loud" {
		t.Errorf("ProgramName(1) = %q, %v", name, ok)
	}
	if _, ok := instance.ProgramName(lists[0].ID, 9); ok {
		t.Error("ProgramName(9) unexpectedly succeeded")
	}
	if names := instance.ProgramNames(99); names != nil {
		t.Errorf("ProgramNames(99) = %v", names)
	}
}

func TestProgramChangeParameter(t *testing.T) {
	t.Parallel()
	module, err := Open(fixtureBundle(t, "gain-programchange"), Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatalf("Open instance: %v", err)
	}
	defer instance.Close()

	lists := instance.ProgramLists()
	if len(lists) != 1 {
		t.Fatalf("ProgramLists = %+v", lists)
	}
	if lists[0].UnitID != 0 {
		t.Errorf("ProgramList.UnitID = %d, want 0", lists[0].UnitID)
	}
	parameter, ok := instance.Parameter(4)
	if !ok {
		t.Fatal("Parameter(4) failed")
	}
	if !parameter.IsProgramChange() || parameter.UnitID != 0 || parameter.StepCount != 1 {
		t.Errorf("program change parameter = %+v", parameter)
	}
}

func TestLongUTF8Names(t *testing.T) {
	t.Parallel()
	module, err := Open(fixtureBundle(t, "gain-longname"), Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatalf("Open instance: %v", err)
	}
	defer instance.Close()

	parameter, ok := instance.Parameter(0)
	if !ok {
		t.Fatal("Parameter(0) failed")
	}
	if !utf8.ValidString(parameter.Name) {
		t.Errorf("parameter name is not valid UTF-8: %q", parameter.Name)
	}
	if parameter.Name == "" {
		t.Error("parameter name is empty")
	}
	if len(parameter.Name) != 253 {
		t.Errorf("parameter name length = %d, want 253", len(parameter.Name))
	}
	runes := []rune(parameter.Name)
	if len(runes) == 0 || runes[0] != 'a' {
		t.Errorf("parameter name prefix = %q", parameter.Name)
	}
	for _, r := range runes[1:] {
		if r != 'ゲ' {
			t.Errorf("parameter name contains %q, want U+30B2 after the first rune", r)
			break
		}
	}
	if parameter.ShortName != "x😀y" {
		t.Errorf("short name = %q, want x😀y", parameter.ShortName)
	}
	if !utf8.ValidString(instance.ParameterString(parameter.ID, 0.5)) {
		t.Error("display string is not valid UTF-8")
	}
}

func TestParameterFlagHelpers(t *testing.T) {
	t.Parallel()
	parameter := Parameter{Flags: ParameterCanAutomate | ParameterReadOnly | ParameterWrapAround |
		ParameterIsList | ParameterHidden | ParameterProgramChange | ParameterIsBypass}
	if !parameter.CanAutomate() || !parameter.ReadOnly() || !parameter.WrapAround() ||
		!parameter.IsList() || !parameter.IsHidden() || !parameter.IsProgramChange() ||
		!parameter.IsBypass() {
		t.Errorf("flag helpers failed for %+v", parameter.Flags)
	}
	want := []string{"canAutomate", "readOnly", "wrapAround", "list", "hidden", "programChange", "bypass"}
	if got := parameter.FlagNames(); !slices.Equal(got, want) {
		t.Errorf("FlagNames = %v, want %v", got, want)
	}
}

func TestSetParameterValueRejectsNaN(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if instance.SetParameterValue(0, math.NaN()) {
		t.Error("SetParameterValue accepted NaN")
	}
	if instance.SetParameterValue(0, math.Inf(1)) {
		t.Error("SetParameterValue accepted +Inf")
	}
	if instance.SetParameterValue(0, math.Inf(-1)) {
		t.Error("SetParameterValue accepted -Inf")
	}
	if value, _ := instance.ParameterValue(0); value != 0.5 {
		t.Errorf("value changed after rejected inputs: %v", value)
	}
}

func TestRestartFlagValues(t *testing.T) {
	t.Parallel()
	// The values are kReloadComponent .. kParamIDMappingChanged from
	// pluginterfaces/vst/ivsteditcontroller.h. A bit that drifts here would
	// classify the wrong restart action.
	want := []struct {
		name string
		got  int32
		bit  uint
	}{
		{"ReloadComponent", RestartReloadComponent, 0},
		{"IOChanged", RestartIOChanged, 1},
		{"ParamValuesChanged", RestartParamValuesChanged, 2},
		{"LatencyChanged", RestartLatencyChanged, 3},
		{"ParamTitlesChanged", RestartParamTitlesChanged, 4},
		{"MIDICCAssignmentChanged", RestartMIDICCAssignmentChanged, 5},
		{"NoteExpressionChanged", RestartNoteExpressionChanged, 6},
		{"IOTitlesChanged", RestartIOTitlesChanged, 7},
		{"PrefetchableSupportChanged", RestartPrefetchableSupportChanged, 8},
		{"RoutingInfoChanged", RestartRoutingInfoChanged, 9},
		{"KeyswitchChanged", RestartKeyswitchChanged, 10},
		{"ParamIDMappingChanged", RestartParamIDMappingChanged, 11},
	}
	for _, test := range want {
		if test.got != 1<<test.bit {
			t.Errorf("%s = %#x, want %#x", test.name, test.got, 1<<test.bit)
		}
	}
}
