package vst3

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/host"
)

func TestProbe(t *testing.T) {
	t.Parallel()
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
	if info.UniqueID == "" || len(info.UniqueID) != 32 {
		t.Errorf("UniqueID = %q, want 32 hexadecimal digits", info.UniqueID)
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
	if info.Details.ClassFlags != 1 {
		t.Errorf("Details.ClassFlags = %d, want 1", info.Details.ClassFlags)
	}
	if got := strings.Join(info.Details.ClassFlagNames, ","); got != "distributable" {
		t.Errorf("Details.ClassFlagNames = %q", got)
	}
	if !strings.HasPrefix(info.Details.ModulePath, bundle) {
		t.Errorf("Details.ModulePath = %q, want a path inside %q", info.Details.ModulePath, bundle)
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
	if gain.Index != 0 || gain.ID != 0 {
		t.Errorf("gain index/id = %d/%d", gain.Index, gain.ID)
	}
	if gain.Name != "Gain" || gain.ShortName != "G" || gain.Unit != "dB" {
		t.Errorf("gain parameter = %+v", gain)
	}
	if gain.Value != 0.5 || gain.Plain != 50 || gain.Display != "+50.00" {
		t.Errorf("gain values = %+v", gain)
	}
	if gain.StepCount != 100 || gain.DefaultValue != 0.5 || !gain.CanAutomate() || gain.ReadOnly() {
		t.Errorf("gain flags = %+v", gain)
	}
	if got := strings.Join(gain.FlagNames, ","); got != "canAutomate" {
		t.Errorf("gain FlagNames = %q", got)
	}
	mode := info.Parameters[1]
	if mode.Index != 1 || mode.ID != 1 {
		t.Errorf("mode index/id = %d/%d", mode.Index, mode.ID)
	}
	if mode.Name != "Mode" || !mode.IsList() || mode.CanAutomate() {
		t.Errorf("mode parameter = %+v", mode)
	}
	if mode.Value != 1 || mode.Plain != 1 || mode.Display != "B" {
		t.Errorf("mode values = %+v", mode)
	}
	if got := strings.Join(mode.FlagNames, ","); got != "list" {
		t.Errorf("mode FlagNames = %q", got)
	}
	if got := strings.Join(info.Programs, ","); got != "Init,Loud" {
		t.Errorf("Programs = %q", got)
	}
	if len(info.ProgramLists) != 1 {
		t.Fatalf("ProgramLists = %+v", info.ProgramLists)
	}
	list := info.ProgramLists[0]
	if list.ID != 0 || list.Name != "Programs" || list.Count != 2 {
		t.Errorf("ProgramList = %+v", list)
	}
	if got := strings.Join(list.Programs, ","); got != "Init,Loud" {
		t.Errorf("ProgramList.Programs = %q", got)
	}
}

func TestProbeDebugAndOptions(t *testing.T) {
	t.Parallel()
	bundle := buildBundle(t, buildModule(t))

	var lines []string
	infos, err := ProbeWith(bundle, Options{
		Debug:            func(line string) { lines = append(lines, line) },
		KeepModuleLoaded: true,
	})
	if err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("ProbeWith returned %d plugins, want 1", len(infos))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "loaded module") {
		t.Errorf("debug lines do not mention the module load:\n%s", joined)
	}
	if !strings.Contains(joined, "opened instance") {
		t.Errorf("debug lines do not mention the instance open:\n%s", joined)
	}
	if !strings.Contains(joined, "closed instance") {
		t.Errorf("debug lines do not mention the instance close:\n%s", joined)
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
	if inst.Info.UniqueID == "" {
		t.Error("UniqueID is empty")
	}
	if inst.Info.Parameters != nil || inst.Info.ProgramLists != nil || inst.Info.Programs != nil {
		t.Errorf("Open collected parameter/program lists: %+v", inst.Info)
	}
	if inst.Info.NumParams != nil || inst.Info.NumPrograms != nil {
		t.Errorf("Open set parameter/program counts: params=%v programs=%v",
			inst.Info.NumParams, inst.Info.NumPrograms)
	}
	if !inst.Info.HasEditor || !inst.HasEditor() {
		t.Error("HasEditor = false")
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
	if inst.IsActive() {
		t.Error("IsActive = true before Activate")
	}
	if flags := inst.TakeRestartFlags(); flags != 0 {
		t.Errorf("TakeRestartFlags = %d, want 0", flags)
	}
	if err := inst.Activate(48000, 256, false); err != nil {
		t.Fatalf("Activate float: %v", err)
	}
	if !inst.IsActive() {
		t.Error("IsActive = false after Activate")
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
	if inst.IsActive() {
		t.Error("IsActive = true after Deactivate")
	}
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
	t.Parallel()
	module := fixtureModule(t, "minimal")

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
	if info.HasEditor {
		t.Error("Probe reported an editor")
	}
}

func TestProbeMultiClass(t *testing.T) {
	module := fixtureModule(t, "multi")

	infos, err := Probe(module)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("Probe returned %d plugins, want 2", len(infos))
	}
	if infos[0].UniqueID == infos[1].UniqueID {
		t.Errorf("classes share the unique ID %q", infos[0].UniqueID)
	}
	if infos[0].PluginName != "Gain" || infos[1].PluginName != "Gain Clone" {
		t.Errorf("class names = %q, %q", infos[0].PluginName, infos[1].PluginName)
	}
	if infos[1].Version != "2.0.0" {
		t.Errorf("second class version = %q", infos[1].Version)
	}
	if got := strings.Join(infos[1].Details.ClassFlagNames, ","); got != "simpleModeSupported" {
		t.Errorf("second class flags = %q", got)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, info := range infos {
		inst, err := Open(module, OpenOptions{PluginID: strings.ToLower(info.UniqueID)})
		if err != nil {
			t.Errorf("Open(%s): %v", info.UniqueID, err)
			continue
		}
		if inst.Info.PluginName != info.PluginName {
			t.Errorf("Open(%s).PluginName = %q, want %q",
				info.UniqueID, inst.Info.PluginName, info.PluginName)
		}
		if err := inst.Close(); err != nil {
			t.Errorf("Close(%s): %v", info.UniqueID, err)
		}
	}

	kept, err := ProbeWith(module, Options{KeepProbeAlive: true})
	if err != nil {
		t.Fatalf("ProbeWith(KeepProbeAlive): %v", err)
	}
	if len(kept) != 2 {
		t.Fatalf("ProbeWith(KeepProbeAlive) returned %d classes, want 2", len(kept))
	}
}

func TestProbeAndOpenWithoutController(t *testing.T) {
	module := fixtureModule(t, "nocontroller")

	infos, err := Probe(module)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want 1", len(infos))
	}
	info := infos[0]
	if info.HasEditor {
		t.Error("Probe reported an editor for a component without a controller")
	}
	if info.NumParams != nil {
		t.Errorf("NumParams = %v, want nil", info.NumParams)
	}
	if info.NumPrograms != nil {
		t.Errorf("NumPrograms = %v, want nil", info.NumPrograms)
	}
	if info.Parameters != nil || info.ProgramLists != nil || info.Programs != nil {
		t.Errorf("no-controller probe carries lists: %+v", info)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, err := Open(module, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.Info.HasEditor || inst.HasEditor() {
		t.Error("Open reported an editor for a component without a controller")
	}
	if inst.ParameterCount() != 0 {
		t.Errorf("ParameterCount = %d, want 0", inst.ParameterCount())
	}
	if _, ok := inst.Parameter(0); ok {
		t.Error("Parameter(0) succeeded without a controller")
	}
	if err := inst.Activate(48000, 16, false); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	in := [][]float32{{1, 2, 3, 4}, {5, 6, 7, 8}}
	out := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
}

func TestOpenRequiresPluginIDForMultiClassModule(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "multi")
	if _, err := Open(module, OpenOptions{}); err == nil {
		t.Fatal("Open selected a class from a multi-class module without a plugin ID")
	}
	if _, err := Open(module, OpenOptions{PluginID: "00000000000000000000000000000000"}); err == nil {
		t.Fatal("Open accepted an unknown plugin ID")
	}
}

func TestProbeMultiClassPartialFailure(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "multi-fail")

	infos, err := Probe(module)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want only the first class", len(infos))
	}
	if infos[0].PluginName != "Gain" {
		t.Errorf("PluginName = %q", infos[0].PluginName)
	}

	// KeepProbeAlive must retain the successfully opened class even when a
	// sibling class failed.
	kept, err := ProbeWith(module, Options{KeepProbeAlive: true})
	if err != nil {
		t.Fatalf("ProbeWith(KeepProbeAlive): %v", err)
	}
	if len(kept) != 1 || kept[0].PluginName != "Gain" {
		t.Fatalf("ProbeWith(KeepProbeAlive) = %+v", kept)
	}
}

func TestProbeControllerOnlyModule(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "controlleronly")

	if _, err := Probe(module); err == nil {
		t.Fatal("Probe accepted a module without an audio module class")
	} else if !strings.Contains(err.Error(), "no usable audio module classes") {
		t.Fatalf("Probe error = %v", err)
	}
	if _, err := Open(module, OpenOptions{}); err == nil {
		t.Fatal("Open accepted a module without an audio module class")
	}
}

func TestPreflightRejectsNonPlugin(t *testing.T) {
	t.Parallel()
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

func TestPreflightRejectsModuleWithoutEntryPoint(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "noentry")
	if err := Preflight(module); err == nil {
		t.Fatal("Preflight accepted a module without GetPluginFactory")
	}
	if LooksLikeVST3(module) {
		t.Fatal("LooksLikeVST3 accepted a module without GetPluginFactory")
	}
}

func TestModulePathMissingBundle(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "Empty.vst3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ModulePath(dir); err == nil {
		t.Fatal("ModulePath accepted an empty bundle")
	}
}

func TestKindOf(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	bundle := buildBundle(t, buildModule(t))
	infos, err := ProbeWith(bundle, Options{KeepProbeAlive: true})
	if err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	if len(infos) != 1 || infos[0].PluginName != "Gain" {
		t.Fatalf("ProbeWith = %+v", infos)
	}

	// A second probe of the same bundle must still work while the first one
	// is intentionally retained.
	again, err := ProbeWith(bundle, Options{KeepProbeAlive: true})
	if err != nil {
		t.Fatalf("second ProbeWith: %v", err)
	}
	if len(again) != 1 {
		t.Fatalf("second ProbeWith returned %d plugins", len(again))
	}
}

func TestProbeNormalizesRelativePath(t *testing.T) {
	t.Parallel()
	path := buildBundle(t, buildModule(t))
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, path)
	if err != nil {
		t.Fatal(err)
	}
	infos, err := Probe(relative)
	if err != nil {
		t.Fatalf("Probe(%q): %v", relative, err)
	}
	abs, err := filepath.Abs(relative)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Path != filepath.Clean(abs) {
		t.Errorf("Probe paths = %+v, want %q", infos, filepath.Clean(abs))
	}
}

func TestKeepLoadedAlias(t *testing.T) {
	bundle := buildBundle(t, buildModule(t))

	if _, err := ProbeWith(bundle, Options{KeepLoaded: true}); err != nil {
		t.Fatalf("ProbeWith(KeepLoaded): %v", err)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, err := Open(bundle, OpenOptions{KeepLoaded: true})
	if err != nil {
		t.Fatalf("Open(KeepLoaded): %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
