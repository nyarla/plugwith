package pluginhost

import (
	"runtime"
	"testing"
)

func TestHostedVST3Programs(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	host, err := newVST3Hosted(buildVST3ProgramChangeFixture(t), "", OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
	})
	if err != nil {
		t.Fatalf("newVST3Hosted: %v", err)
	}
	defer host.Close()

	if got := host.NumPrograms(); got != 2 {
		t.Fatalf("NumPrograms = %d, want 2", got)
	}
	if got := host.ProgramName(0); got != "Init" {
		t.Errorf("ProgramName(0) = %q", got)
	}
	if got := host.ProgramName(1); got != "Loud" {
		t.Errorf("ProgramName(1) = %q", got)
	}
	if got := host.ProgramName(9); got != "" {
		t.Errorf("ProgramName(9) = %q, want empty", got)
	}
	if got := host.Program(); got != 0 {
		t.Errorf("Program = %d, want 0", got)
	}
	if got := host.CurrentProgramName(); got != "Init" {
		t.Errorf("CurrentProgramName = %q", got)
	}
	if info := host.ParamInfo(4); !info.ProgramChange {
		t.Errorf("ParamInfo(4).ProgramChange = false")
	}

	host.SetProgram(1)
	if got := host.Program(); got != 1 {
		t.Errorf("Program after SetProgram = %d, want 1", got)
	}
	if got := host.CurrentProgramName(); got != "Loud" {
		t.Errorf("CurrentProgramName after SetProgram = %q", got)
	}

	host.SetProgram(99)
	if got := host.Program(); got != 1 {
		t.Errorf("Program after invalid SetProgram = %d, want 1", got)
	}
	host.SetCurrentProgramName("Renamed")
	if got := host.CurrentProgramName(); got != "Loud" {
		t.Errorf("CurrentProgramName after rename = %q, want Loud", got)
	}
}

func TestHostedVST3ProgramsWithoutSelector(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	host, err := newVST3Hosted(buildVST3HostedFixture(t), "", OpenOptions{
		SampleRate: 48000,
		BlockSize:  64,
	})
	if err != nil {
		t.Fatalf("newVST3Hosted: %v", err)
	}
	defer host.Close()

	// A program list without a program change parameter still has names,
	// but the current program is unknown and cannot be changed.
	if got := host.NumPrograms(); got != 2 {
		t.Errorf("NumPrograms = %d, want 2", got)
	}
	if got := host.ProgramName(1); got != "Loud" {
		t.Errorf("ProgramName(1) = %q", got)
	}
	if got := host.Program(); got != 0 {
		t.Errorf("Program = %d, want 0", got)
	}
	host.SetProgram(1)
	if got := host.Program(); got != 0 {
		t.Errorf("Program after SetProgram = %d, want 0", got)
	}
}
