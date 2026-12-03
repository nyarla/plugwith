package vst3

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/host"
)

// buildModule compiles testdata/minimal.cpp into a native VST3 module. A real
// module keeps the test close to how plugins are loaded.
func buildModule(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	sdk := os.Getenv("VST3SDK_DIR")
	if sdk == "" {
		sdk = filepath.Join("..", "..", "include", "vst3")
	}
	if _, err := os.Stat(sdk); err != nil {
		t.Fatalf("vendored VST3 headers not available: %v", err)
	}
	cxx := os.Getenv("CXX")
	if cxx == "" {
		cxx = "g++"
	}
	cxxPath, err := exec.LookPath(cxx)
	if err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}

	out := filepath.Join(t.TempDir(), "minimal.so")
	cmd := exec.Command(cxxPath,
		"-std=c++17", "-shared", "-fPIC",
		"-I", sdk,
		"-o", out,
		filepath.Join("testdata", "minimal.cpp"),
	)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build fixture: %v\n%s", err, b)
	}
	return out
}

// buildBundle arranges a module in the Linux VST3 bundle layout.
func buildBundle(t *testing.T, module string) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "Gain.vst3")
	dir := filepath.Join(bundle, "Contents", machineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "Gain.so")
	if err := os.Rename(module, target); err != nil {
		data, readErr := os.ReadFile(module)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if writeErr := os.WriteFile(target, data, 0o755); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	return bundle
}

func TestProbe(t *testing.T) {
	bundle := buildBundle(t, buildModule(t))

	infos, err := Probe(bundle)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want 1", len(infos))
	}
	info := infos[0]

	if info.Path != bundle {
		t.Errorf("Path = %q, want %q", info.Path, bundle)
	}
	if info.FileName != "Gain.vst3" {
		t.Errorf("FileName = %q", info.FileName)
	}
	if info.Format != Format {
		t.Errorf("Format = %q", info.Format)
	}
	if info.PluginName != "Gain" {
		t.Errorf("PluginName = %q", info.PluginName)
	}
	if info.Vendor != "nyarla" {
		t.Errorf("Vendor = %q", info.Vendor)
	}
	if info.Version != "1.2.3" {
		t.Errorf("Version = %q", info.Version)
	}
	if info.Kind != host.KindAnalysis {
		t.Errorf("Kind = %q, want %q", info.Kind, host.KindAnalysis)
	}
	if info.UniqueID == "" {
		t.Error("UniqueID is empty")
	}
	if info.Details.SDKVersion == "" {
		t.Error("Details.SDKVersion is empty")
	}
	if info.Details.Category != "Audio Module Class" {
		t.Errorf("Details.Category = %q", info.Details.Category)
	}
	if got := strings.Join(info.Details.SubCategories, ","); got != "Fx,Analyzer" {
		t.Errorf("Details.SubCategories = %q", got)
	}
	if got := strings.Join(info.Details.ClassFlagNames, ","); got != "distributable" {
		t.Errorf("Details.ClassFlagNames = %q", got)
	}
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Errorf("I/O = %d/%d", info.Inputs, info.Outputs)
	}
	if info.MIDIInputChannels != 1 || info.MIDIOutputChannels != 1 {
		t.Errorf("MIDI channels = %d/%d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	if info.NumParams == nil || *info.NumParams != 2 {
		t.Errorf("NumParams = %v, want 2", info.NumParams)
	}
	if info.NumPrograms == nil || *info.NumPrograms != 2 {
		t.Errorf("NumPrograms = %v, want 2", info.NumPrograms)
	}
	if !info.FloatProcessing || !info.DoubleProcessing {
		t.Errorf("precision = float:%v double:%v", info.FloatProcessing, info.DoubleProcessing)
	}
	if info.LatencySamples == nil || *info.LatencySamples != 7 {
		t.Errorf("LatencySamples = %v, want 7", info.LatencySamples)
	}
	if info.TailSamples == nil || *info.TailSamples != 0 {
		t.Errorf("TailSamples = %v, want 0", info.TailSamples)
	}
	if info.HasEditor {
		t.Error("HasEditor = true, want false")
	}

	if len(info.Parameters) != 2 {
		t.Fatalf("parameters = %d, want 2", len(info.Parameters))
	}
	gain := info.Parameters[0]
	if gain.Name != "Gain" || gain.ShortName != "G" || gain.Unit != "dB" {
		t.Errorf("gain parameter = %+v", gain)
	}
	if gain.Value != 0.5 || gain.Plain != 50 || gain.Display != "+50.00" {
		t.Errorf("gain values = %+v", gain)
	}
	if gain.StepCount != 100 || !gain.CanAutomate() || gain.ReadOnly() {
		t.Errorf("gain flags = %+v", gain)
	}
	mode := info.Parameters[1]
	if mode.Name != "Mode" || !mode.IsList() || mode.CanAutomate() {
		t.Errorf("mode parameter = %+v", mode)
	}
	if got := strings.Join(info.Programs, ","); got != "Init,Loud" {
		t.Errorf("Programs = %q", got)
	}
	if len(info.ProgramLists) != 1 || info.ProgramLists[0].Name != "Programs" {
		t.Errorf("ProgramLists = %+v", info.ProgramLists)
	}
}

func TestOpenProcess(t *testing.T) {
	bundle := buildBundle(t, buildModule(t))

	// VST3 expects create/activate/process/close to happen on one thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	inst, err := Open(bundle, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if inst.Info.PluginName != "Gain" {
		t.Errorf("PluginName = %q", inst.Info.PluginName)
	}
	if !inst.SupportsFloat() || !inst.SupportsDouble() {
		t.Errorf("precision = float:%v double:%v", inst.SupportsFloat(), inst.SupportsDouble())
	}
	if inst.AudioInputs() != 2 || inst.AudioOutputs() != 2 {
		t.Errorf("audio I/O = %d/%d", inst.AudioInputs(), inst.AudioOutputs())
	}
	if !inst.HasMIDIInput() || !inst.HasMIDIOutput() {
		t.Errorf("MIDI I/O = %v/%v", inst.HasMIDIInput(), inst.HasMIDIOutput())
	}
	if err := inst.Activate(48000, 256, false); err != nil {
		t.Fatalf("Activate float: %v", err)
	}

	in := [][]float32{
		{0.25, -0.5, 0.75, -1.0},
		{1.0, 0.5, -0.25, 0.0},
	}
	out := [][]float32{make([]float32, 4), make([]float32, 4)}
	events := []MIDIEvent{{Frame: 1, Data: []byte{0x90, 60, 100}}}
	processed, err := inst.ProcessFloat(4, in, out, events)
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	for ch := range in {
		for frame := range in[ch] {
			if out[ch][frame] != in[ch][frame] {
				t.Fatalf("float output[%d][%d] = %v, want %v", ch, frame,
					out[ch][frame], in[ch][frame])
			}
		}
	}
	if len(processed) != 1 {
		t.Fatalf("float output events = %d, want 1", len(processed))
	}
	if processed[0].Frame != 1 || len(processed[0].Data) != 3 ||
		processed[0].Data[0] != 0x90 || processed[0].Data[1] != 60 ||
		processed[0].Data[2] != 100 {
		t.Errorf("float output event = %+v", processed[0])
	}

	inst.Deactivate()
	if err := inst.Activate(44100, 128, true); err != nil {
		t.Fatalf("Activate double: %v", err)
	}
	inDouble := [][]float64{
		{0.25, -0.5, 0.75, -1.0},
		{1.0, 0.5, -0.25, 0.0},
	}
	outDouble := [][]float64{make([]float64, 4), make([]float64, 4)}
	processed, err = inst.ProcessDouble(4, inDouble, outDouble, nil)
	if err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	for ch := range inDouble {
		for frame := range inDouble[ch] {
			if outDouble[ch][frame] != inDouble[ch][frame] {
				t.Fatalf("double output[%d][%d] = %v, want %v", ch, frame,
					outDouble[ch][frame], inDouble[ch][frame])
			}
		}
	}
	if len(processed) != 0 {
		t.Errorf("double output events = %d, want 0", len(processed))
	}
}

func TestView(t *testing.T) {
	bundle := buildBundle(t, buildModule(t))

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	inst, err := Open(bundle, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if !inst.Info.HasEditor || !inst.HasEditor() {
		t.Fatal("plugin editor was not detected")
	}
	if err := inst.CreateView(); err != nil {
		t.Fatalf("CreateView: %v", err)
	}
	defer inst.DestroyView()

	if width, height, ok := inst.ViewSize(); !ok || width != 320 || height != 240 {
		t.Errorf("ViewSize = %dx%d, %v", width, height, ok)
	}
	if !inst.ViewCanResize() {
		t.Error("ViewCanResize = false")
	}
	if width, height, ok := inst.CheckViewSize(50, 50); !ok || width != 100 || height != 80 {
		t.Errorf("CheckViewSize = %dx%d, %v", width, height, ok)
	}
	if err := inst.AttachView(0x1234); err != nil {
		t.Fatalf("AttachView: %v", err)
	}
	if width, height, ok := inst.TakeViewResize(); !ok || width != 400 || height != 300 {
		t.Errorf("TakeViewResize = %dx%d, %v", width, height, ok)
	}
	if err := inst.OnViewSize(400, 300); err != nil {
		t.Errorf("OnViewSize: %v", err)
	}
	if width, height, ok := inst.ViewSize(); !ok || width != 400 || height != 300 {
		t.Errorf("ViewSize after resize = %dx%d, %v", width, height, ok)
	}
	inst.SetViewFocus(true)
	inst.SetViewFocus(false)
	if fds := inst.RunLoopFDs(); len(fds) != 1 || fds[0] != 7 {
		t.Errorf("RunLoopFDs = %v, want [7]", fds)
	}
	inst.DispatchRunLoopFD(7)
	inst.PumpRunLoopTimers()

	if err := inst.CreateView(); err != nil {
		t.Errorf("second CreateView: %v", err)
	}
	inst.DestroyView()
	if _, _, ok := inst.ViewSize(); ok {
		t.Error("ViewSize succeeded after DestroyView")
	}
	if fds := inst.RunLoopFDs(); len(fds) != 0 {
		t.Errorf("RunLoopFDs after DestroyView = %v, want none", fds)
	}
}

func TestActivateToleratesNotImplementedSetProcessing(t *testing.T) {
	t.Setenv("PW_VST3_FIXTURE_SETPROCESSING_NOTIMPLEMENTED", "1")
	bundle := buildBundle(t, buildModule(t))

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	inst, err := Open(bundle, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if err := inst.Activate(48000, 256, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inst.Deactivate()
}

func TestProbeModuleFile(t *testing.T) {
	module := buildModule(t)

	infos, err := Probe(module)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want 1", len(infos))
	}
	info := infos[0]
	if info.Path != module {
		t.Errorf("Path = %q, want %q", info.Path, module)
	}
	if info.Details.ModulePath != module {
		t.Errorf("Details.ModulePath = %q, want %q", info.Details.ModulePath, module)
	}
	if info.PluginName != "Gain" {
		t.Errorf("PluginName = %q", info.PluginName)
	}
}

func TestPreflightRejectsNonPlugin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Preflight(path); err == nil {
		t.Fatal("Preflight accepted a text file")
	}
	if LooksLikeVST3(path) {
		t.Fatal("LooksLikeVST3 accepted a text file")
	}
}

func TestModulePathMissingBundle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Empty.vst3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ModulePath(dir); err == nil {
		t.Fatal("ModulePath accepted an empty bundle")
	}
}

func TestKindOf(t *testing.T) {
	for _, tc := range []struct {
		subs []string
		want host.Kind
	}{
		{[]string{"Fx"}, host.KindEffect},
		{[]string{"Fx", "Analyzer"}, host.KindAnalysis},
		{[]string{"Instrument", "Synth"}, host.KindInstrument},
		{[]string{"Fx", "Instrument"}, host.KindInstrument},
		{[]string{"Fx", "Mastering"}, host.KindMastering},
		{[]string{"Fx", "Surround"}, host.KindSurroundFx},
		{[]string{"Fx", "Spatial"}, host.KindSpacializer},
		{[]string{"Fx", "Restoration"}, host.KindRestoration},
		{[]string{"Fx", "Generator"}, host.KindGenerator},
		{[]string{"OnlyOfflineProcess"}, host.KindOfflineProcess},
		{nil, host.KindUnknown},
	} {
		if got := kindOf(tc.subs); got != tc.want {
			t.Errorf("kindOf(%v) = %q, want %q", tc.subs, got, tc.want)
		}
	}
}

func TestSelectInfo(t *testing.T) {
	infos := []Info{
		{UniqueID: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},
		{UniqueID: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"},
	}
	if _, err := selectInfo(nil, ""); err == nil {
		t.Fatal("selectInfo accepted an empty list")
	}
	if _, err := selectInfo(infos, ""); err == nil {
		t.Fatal("selectInfo accepted an ambiguous list")
	}
	info, err := selectInfo(infos, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	if err != nil {
		t.Fatalf("selectInfo: %v", err)
	}
	if info.UniqueID != infos[1].UniqueID {
		t.Errorf("selectInfo returned %q, want %q", info.UniqueID, infos[1].UniqueID)
	}
	if _, err := selectInfo(infos, "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC"); err == nil {
		t.Fatal("selectInfo accepted an unknown ID")
	}
}

func TestKeepModuleLoaded(t *testing.T) {
	bundle := buildBundle(t, buildModule(t))

	infos, err := ProbeWith(bundle, Options{KeepModuleLoaded: true})
	if err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("ProbeWith returned %d plugins, want 1", len(infos))
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, err := Open(bundle, OpenOptions{KeepModuleLoaded: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestProbeKeepProbeAlive(t *testing.T) {
	bundle := buildBundle(t, buildModule(t))
	infos, err := ProbeWith(bundle, Options{KeepProbeAlive: true})
	if err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	if len(infos) != 1 || infos[0].PluginName != "Gain" {
		t.Fatalf("ProbeWith = %+v", infos)
	}
}
