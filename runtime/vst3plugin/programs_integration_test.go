package vst3plugin_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

// TestVST3WrapperExposesVST3Programs loads the real c-shared VST3 wrapper with
// an inner VST3 plugin that has a program list and a program change parameter.
// It checks the complete path: Hosted program cache -> wrapper IUnitInfo ->
// outer VST3 host program selection through the program change parameter.
func TestVST3WrapperExposesVST3Programs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping c-shared and native fixture builds in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	cxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skipf("go tool not available: %v", err)
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	inner := filepath.Join(dir, "programs.vst3")
	build(t, cxx,
		"-std=c++17", "-shared", "-fPIC",
		"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1",
		"-I", filepath.Join(root, "lib", "vst3", "include"),
		"-o", inner,
		filepath.Join(root, "lib", "vst3", "testdata", "gain.cpp"),
	)

	wrapper := filepath.Join(dir, "plugwith-vst3.so")
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", wrapper,
		filepath.Join(root, "cmd", "plugwith-vst3"))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("c-shared build: %v\n%s", err, output)
	}

	t.Setenv("PLUGWITH_VST3_PLUGIN", inner)
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")
	t.Setenv("PLUGWITH_VST3_NAME", "")
	t.Setenv("PLUGWITH_VST3_VENDOR", "")
	t.Setenv("PLUGWITH_VST3_PRODUCT", "")

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	infos, err := vst3host.Probe(wrapper)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d classes, want 1", len(infos))
	}
	if infos[0].NumPrograms == nil || *infos[0].NumPrograms != 2 {
		t.Fatalf("Probe NumPrograms = %v, want 2", infos[0].NumPrograms)
	}
	if len(infos[0].Programs) != 2 || infos[0].Programs[0] != "Init" || infos[0].Programs[1] != "Loud" {
		t.Fatalf("Probe programs = %v", infos[0].Programs)
	}

	inst, err := vst3host.Open(wrapper, vst3host.OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	lists := inst.ProgramLists()
	if len(lists) != 1 || lists[0].Count != 2 {
		t.Fatalf("ProgramLists = %+v", lists)
	}
	if names := inst.ProgramNames(lists[0].ID); len(names) != 2 || names[1] != "Loud" {
		t.Fatalf("ProgramNames = %v", names)
	}
	var selectorFound bool
	for index := 0; index < inst.ParameterCount(); index++ {
		parameter, ok := inst.Parameter(index)
		if !ok {
			continue
		}
		if parameter.IsProgramChange() {
			selectorFound = true
			break
		}
	}
	if !selectorFound {
		t.Fatal("the wrapper exposes no program change parameter")
	}
	if index, ok := inst.CurrentProgram(lists[0].ID); !ok || index != 0 {
		t.Fatalf("initial CurrentProgram = %d, %v", index, ok)
	}
	if !inst.SetProgram(lists[0].ID, 1) {
		t.Fatal("SetProgram(1) failed")
	}
	if index, ok := inst.CurrentProgram(lists[0].ID); !ok || index != 1 {
		t.Errorf("CurrentProgram after SetProgram = %d, %v", index, ok)
	}
}
