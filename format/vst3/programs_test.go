package vst3

import (
	"math"
	"runtime"
	"testing"
)

func openProgramChangeInstance(t *testing.T) *Instance {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	inst, err := Open(fixtureModule(t, "programchange"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	return inst
}

func TestProgramListsAndNames(t *testing.T) {
	inst := openProgramChangeInstance(t)

	lists := inst.ProgramLists()
	if len(lists) != 1 {
		t.Fatalf("ProgramLists = %+v", lists)
	}
	if lists[0].ID != 0 || lists[0].Name != "Programs" || lists[0].Count != 2 {
		t.Errorf("ProgramList = %+v", lists[0])
	}
	if lists[0].Programs != nil {
		t.Errorf("ProgramLists fetched names eagerly: %v", lists[0].Programs)
	}
	names := inst.ProgramNames(0)
	if len(names) != 2 || names[0] != "Init" || names[1] != "Loud" {
		t.Errorf("ProgramNames = %v", names)
	}
	if name, ok := inst.ProgramName(0, 1); !ok || name != "Loud" {
		t.Errorf("ProgramName(1) = %q, %v", name, ok)
	}
	if name, ok := inst.ProgramName(0, 9); ok || name != "" {
		t.Errorf("ProgramName(9) = %q, %v", name, ok)
	}
	if names := inst.ProgramNames(99); names != nil {
		t.Errorf("ProgramNames(99) = %v", names)
	}
}

func TestCurrentProgramAndSetProgram(t *testing.T) {
	inst := openProgramChangeInstance(t)

	if index, ok := inst.CurrentProgram(0); !ok || index != 0 {
		t.Errorf("initial CurrentProgram = %d, %v", index, ok)
	}
	if !inst.SetProgram(0, 1) {
		t.Fatal("SetProgram(1) failed")
	}
	if index, ok := inst.CurrentProgram(0); !ok || index != 1 {
		t.Errorf("CurrentProgram after SetProgram = %d, %v", index, ok)
	}
	if value, ok := inst.ParameterValue(4); !ok || value != 1 {
		t.Errorf("program change parameter = %v, %v", value, ok)
	}
	if !inst.SetProgram(0, 0) {
		t.Fatal("SetProgram(0) failed")
	}
	if index, ok := inst.CurrentProgram(0); !ok || index != 0 {
		t.Errorf("CurrentProgram after selecting 0 = %d, %v", index, ok)
	}

	for _, index := range []int{-1, 2, 99} {
		if inst.SetProgram(0, index) {
			t.Errorf("SetProgram(%d) succeeded", index)
		}
	}
	if inst.SetProgram(99, 0) {
		t.Error("SetProgram on an unknown list succeeded")
	}
	if _, ok := inst.CurrentProgram(99); ok {
		t.Error("CurrentProgram on an unknown list succeeded")
	}
}

func TestEmptyProgramList(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "emptyprogram"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	lists := inst.ProgramLists()
	if len(lists) != 1 || lists[0].Count != 0 {
		t.Fatalf("ProgramLists = %+v", lists)
	}
	if names := inst.ProgramNames(lists[0].ID); names != nil {
		t.Errorf("ProgramNames = %v, want nil", names)
	}
	if name, ok := inst.ProgramName(lists[0].ID, 0); ok || name != "" {
		t.Errorf("ProgramName(0) = %q, %v; want empty, false", name, ok)
	}
	if index, ok := inst.CurrentProgram(lists[0].ID); ok || index != 0 {
		t.Errorf("CurrentProgram = %d, %v; want unknown", index, ok)
	}
	if inst.SetProgram(lists[0].ID, 0) {
		t.Error("SetProgram on an empty list succeeded")
	}
}

func TestProgramWithoutProgramChangeParameter(t *testing.T) {
	t.Parallel()
	// The minimal fixture exposes a program list but no program change
	// parameter. The names are still available, but the current program is
	// unknown and switching is unsupported.
	inst, err := Open(buildModule(t), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	lists := inst.ProgramLists()
	if len(lists) != 1 || lists[0].Count != 2 {
		t.Fatalf("ProgramLists = %+v", lists)
	}
	if names := inst.ProgramNames(0); len(names) != 2 || names[0] != "Init" || names[1] != "Loud" {
		t.Errorf("ProgramNames = %v", names)
	}
	if index, ok := inst.CurrentProgram(0); ok || index != 0 {
		t.Errorf("CurrentProgram = %d, %v; want unknown", index, ok)
	}
	if inst.SetProgram(0, 1) {
		t.Error("SetProgram succeeded without a program change parameter")
	}
}

func TestProgramMethodsAfterClose(t *testing.T) {
	inst := openProgramChangeInstance(t)
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if lists := inst.ProgramLists(); lists != nil {
		t.Errorf("ProgramLists after Close = %+v", lists)
	}
	if names := inst.ProgramNames(0); names != nil {
		t.Errorf("ProgramNames after Close = %v", names)
	}
	if _, ok := inst.ProgramName(0, 0); ok {
		t.Error("ProgramName after Close succeeded")
	}
	if _, ok := inst.CurrentProgram(0); ok {
		t.Error("CurrentProgram after Close succeeded")
	}
	if inst.SetProgram(0, 1) {
		t.Error("SetProgram after Close succeeded")
	}
}

func TestProgramIndexMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		value        float64
		stepCount    int32
		programCount int
		want         int
		ok           bool
	}{
		{"zero", 0, 1, 2, 0, true},
		{"one", 1, 1, 2, 1, true},
		{"negative clamps", -1, 1, 2, 0, true},
		{"above one clamps", 2, 1, 2, 1, true},
		{"rounds to nearest", 0.25, 2, 3, 1, true},
		{"rounds half away from zero", 0.5, 1, 2, 1, true},
		{"rejects above program count", 1, 2, 2, 0, false},
		{"rejects continuous", 0.5, 0, 2, 0, false},
		{"rejects negative steps", 0.5, -1, 2, 0, false},
		{"rejects NaN", math.NaN(), 1, 2, 0, false},
		{"rejects positive infinity", math.Inf(1), 1, 2, 0, false},
		{"rejects negative infinity", math.Inf(-1), 1, 2, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := programIndex(test.value, test.stepCount, test.programCount)
			if got != test.want || ok != test.ok {
				t.Errorf("programIndex(%v, %d, %d) = %d, %v; want %d, %v",
					test.value, test.stepCount, test.programCount, got, ok, test.want, test.ok)
			}
		})
	}
}

func TestNormalizedProgramValueMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		index        int
		stepCount    int32
		programCount int
		want         float64
		ok           bool
	}{
		{"first", 0, 1, 2, 0, true},
		{"second", 1, 1, 2, 1, true},
		{"third", 2, 2, 3, 1, true},
		{"rejects negative index", -1, 1, 2, 0, false},
		{"rejects empty list", 0, 1, 0, 0, false},
		{"rejects index at count", 2, 2, 2, 0, false},
		{"rejects continuous", 0, 0, 1, 0, false},
		{"rejects negative steps", 0, -1, 1, 0, false},
		{"rejects index above steps", 2, 1, 3, 0, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := normalizedProgramValue(test.index, test.stepCount, test.programCount)
			if got != test.want || ok != test.ok {
				t.Errorf("normalizedProgramValue(%d, %d, %d) = %v, %v; want %v, %v",
					test.index, test.stepCount, test.programCount, got, ok, test.want, test.ok)
			}
		})
	}
}
