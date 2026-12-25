package vst3

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenModule(t *testing.T) {
	t.Parallel()
	bundle := fixtureBundle(t, "gain")
	module, err := Open(bundle, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()

	if module.Path() != bundle {
		t.Errorf("Path = %q, want %q", module.Path(), bundle)
	}
	if !strings.HasPrefix(module.ModulePath(), bundle) {
		t.Errorf("ModulePath = %q", module.ModulePath())
	}

	factory := module.FactoryInfo()
	if factory.Vendor != "nyarla" {
		t.Errorf("FactoryInfo.Vendor = %q", factory.Vendor)
	}
	if factory.URL == "" || factory.Email == "" {
		t.Errorf("FactoryInfo = %+v", factory)
	}

	classes := module.Classes()
	if len(classes) != 2 {
		t.Fatalf("Classes = %d, want 2", len(classes))
	}
	var processor, controller *ClassInfo
	for index := range classes {
		switch classes[index].Category {
		case CategoryAudioModuleClass:
			processor = &classes[index]
		case CategoryComponentControllerClass:
			controller = &classes[index]
		}
	}
	if processor == nil || controller == nil {
		t.Fatalf("Classes = %+v", classes)
	}
	if processor.Name != "Gain" || processor.Vendor != "nyarla" || processor.Version != "1.2.3" {
		t.Errorf("processor class = %+v", processor)
	}
	if processor.SDKVersion == "" {
		t.Error("SDKVersion is empty")
	}
	if got := strings.Join(processor.SubCategories(), ","); got != "Fx,Analyzer" {
		t.Errorf("SubCategories = %q", got)
	}
	if got := strings.Join(processor.ClassFlagNames(), ","); got != "distributable" {
		t.Errorf("ClassFlagNames = %q", got)
	}
	if processor.UniqueID == "" || len(processor.UniqueID) != 32 {
		t.Errorf("UniqueID = %q", processor.UniqueID)
	}
	if controller.UniqueID == processor.UniqueID {
		t.Error("controller and processor share a class ID")
	}

	audio := module.AudioClasses()
	if len(audio) != 1 || audio[0].UniqueID != processor.UniqueID {
		t.Errorf("AudioClasses = %+v", audio)
	}

	// Classes returns a copy.
	classes[0].Name = "mutated"
	if module.Classes()[0].Name == "mutated" {
		t.Error("Classes exposed the internal slice")
	}
}

func TestOpenModuleFile(t *testing.T) {
	t.Parallel()
	modulePath := fixtureModule(t, "gain")
	module, err := Open(modulePath, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()
	if module.Path() != modulePath {
		t.Errorf("Path = %q", module.Path())
	}
	if module.ModulePath() != modulePath {
		t.Errorf("ModulePath = %q, want %q", module.ModulePath(), modulePath)
	}
	if len(module.AudioClasses()) != 1 {
		t.Errorf("AudioClasses = %+v", module.AudioClasses())
	}
}

func TestProbe(t *testing.T) {
	t.Parallel()
	bundle := fixtureBundle(t, "gain")
	infos, err := Probe(bundle, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d infos, want 1", len(infos))
	}
	info := infos[0]
	if info.Path != bundle {
		t.Errorf("Path = %q", info.Path)
	}
	if info.FileName != "gain.vst3" {
		t.Errorf("FileName = %q", info.FileName)
	}
	if !strings.HasSuffix(info.ModulePath, "gain.so") {
		t.Errorf("ModulePath = %q", info.ModulePath)
	}
	if info.Class.Name != "Gain" || info.Class.UniqueID == "" {
		t.Errorf("Class = %+v", info.Class)
	}
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Errorf("I/O = %d/%d", info.Inputs, info.Outputs)
	}
	if info.MIDIInputChannels != 1 || info.MIDIOutputChannels != 1 {
		t.Errorf("MIDI channels = %d/%d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	if !info.FloatProcessing || !info.DoubleProcessing {
		t.Errorf("precision = float:%v double:%v", info.FloatProcessing, info.DoubleProcessing)
	}
	if info.LatencySamples != 7 || info.TailSamples != 0 {
		t.Errorf("latency/tail = %d/%d", info.LatencySamples, info.TailSamples)
	}
	if !info.HasEditor {
		t.Error("HasEditor = false")
	}
	if info.Kind() != KindAnalysis {
		t.Errorf("Kind = %q", info.Kind())
	}
	if info.IsInstrument() {
		t.Error("IsInstrument = true for a non-instrument")
	}
	if len(info.Buses) != 4 {
		t.Fatalf("Buses = %+v", info.Buses)
	}
	if len(info.Parameters) != 4 {
		t.Fatalf("Parameters = %d, want 4", len(info.Parameters))
	}
	if info.Parameters[0].Name != "Gain" || info.Parameters[0].Value != 0.5 {
		t.Errorf("first parameter = %+v", info.Parameters[0])
	}
	if len(info.ProgramLists) != 1 || info.ProgramLists[0].Name != "Programs" {
		t.Errorf("ProgramLists = %+v", info.ProgramLists)
	}
	if got := strings.Join(info.Programs, ","); got != "Init,Loud" {
		t.Errorf("Programs = %q", got)
	}
	if got := strings.Join(info.ProgramLists[0].Programs, ","); got != "Init,Loud" {
		t.Errorf("program names = %q", got)
	}
	wantBuses := []Bus{
		{MediaType: MediaAudio, Direction: BusInput, Type: BusMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: MediaAudio, Direction: BusOutput, Type: BusMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: MediaEvent, Direction: BusInput, Type: BusMain, Index: 0, Channels: 1, Name: "MIDI"},
		{MediaType: MediaEvent, Direction: BusOutput, Type: BusMain, Index: 0, Channels: 1, Name: "MIDI"},
	}
	for index := range wantBuses {
		got := info.Buses[index]
		if got != wantBuses[index] {
			t.Errorf("Bus[%d] = %+v, want %+v", index, got, wantBuses[index])
		}
	}

	// Info copies own their bus slices.
	instance, err := Open(bundle, Options{})
	if err != nil {
		t.Fatal(err)
	}
	opened, err := instance.Open("", OpenOptions{})
	if err != nil {
		_ = instance.Close()
		t.Fatal(err)
	}
	first := opened.Info()
	first.Buses[0].Name = "mutated"
	if opened.Info().Buses[0].Name == "mutated" {
		t.Error("Instance.Info exposed the internal bus slice")
	}
	_ = opened.Close()
	_ = instance.Close()
}

func TestProbeMultipleClasses(t *testing.T) {
	t.Parallel()
	modulePath := fixtureModule(t, "gain-multi")
	infos, err := Probe(modulePath, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("Probe returned %d infos, want 2", len(infos))
	}
	names := map[string]bool{}
	for _, info := range infos {
		names[info.Class.Name] = true
	}
	if !names["Gain"] || !names["Gain Clone"] {
		t.Errorf("Probe class names = %v", names)
	}

	module, err := Open(modulePath, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()
	if len(module.AudioClasses()) != 2 {
		t.Fatalf("AudioClasses = %d, want 2", len(module.AudioClasses()))
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrMultipleClasses) {
		t.Errorf("Open without a class ID = %v, want ErrMultipleClasses", err)
	}
	if _, err := module.Open("00000000000000000000000000000000", OpenOptions{}); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("Open with an unknown class ID = %v, want ErrClassNotFound", err)
	}
	// Class IDs are compared case-insensitively.
	class := module.AudioClasses()[0]
	instance, err := module.Open(strings.ToLower(class.UniqueID), OpenOptions{})
	if err != nil {
		t.Fatalf("Open with lower-case class ID: %v", err)
	}
	if instance.Class().UniqueID != class.UniqueID {
		t.Errorf("selected class = %q, want %q", instance.Class().UniqueID, class.UniqueID)
	}
	_ = instance.Close()
}

func TestModuleClose(t *testing.T) {
	t.Parallel()
	bundle := fixtureBundle(t, "gain")
	module, err := Open(bundle, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := module.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := module.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrClosed) {
		t.Errorf("Open after Close = %v, want ErrClosed", err)
	}
	if _, err := module.Probe(); !errors.Is(err, ErrClosed) {
		t.Errorf("Probe after Close = %v, want ErrClosed", err)
	}
	if module.Path() == "" || module.ModulePath() == "" {
		t.Error("Path accessors lost their value after Close")
	}
}

func TestModuleCloseWithLiveInstance(t *testing.T) {
	t.Parallel()
	bundle := fixtureBundle(t, "gain")
	module, err := Open(bundle, Options{})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		_ = module.Close()
		t.Fatal(err)
	}
	if err := module.Close(); err != nil {
		t.Fatalf("Close while an instance is live: %v", err)
	}
	// The C++ module cache keeps the library mapped for the instance.
	if err := instance.Activate(48000, 64, SampleFloat32); err != nil {
		t.Errorf("Activate after Module.Close: %v", err)
	}
	if _, err := instance.ProcessFloat(1, [][]float32{{0}, {0}}, [][]float32{{0}, {0}}, nil); err != nil {
		t.Errorf("Process after Module.Close: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Errorf("Instance.Close: %v", err)
	}
	_ = module.Close()
}

func TestOpenErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		path string
		want error
	}{
		{"missing", filepath.Join(t.TempDir(), "missing.vst3"), nil},
		{"noentry", fixtureModule(t, "noentry"), ErrNotVST3},
		{"badfactory", fixtureModule(t, "badfactory"), nil},
		{"badentry", fixtureModule(t, "badentry"), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Open(tc.path, Options{})
			if err == nil {
				t.Fatalf("Open(%q) returned no error", tc.path)
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("Open error = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestBadFactoryAndEntry(t *testing.T) {
	t.Parallel()
	if _, err := Open(fixtureModule(t, "badfactory"), Options{}); err == nil ||
		!strings.Contains(err.Error(), "nullptr") {
		t.Errorf("badfactory error = %v", err)
	}
	if _, err := Open(fixtureModule(t, "badentry"), Options{}); err == nil ||
		!strings.Contains(err.Error(), "ModuleEntry") {
		t.Errorf("badentry error = %v", err)
	}
}

func TestProbeErrors(t *testing.T) {
	t.Parallel()
	if _, err := Probe(fixtureModule(t, "noentry"), Options{}); !errors.Is(err, ErrNotVST3) {
		t.Errorf("Probe(noentry) = %v, want ErrNotVST3", err)
	}
	if _, err := Probe(fixtureModule(t, "badfactory"), Options{}); err == nil {
		t.Error("Probe(badfactory) returned no error")
	}
}

func TestModuleNil(t *testing.T) {
	t.Parallel()
	var module *Module
	if module.Path() != "" || module.ModulePath() != "" {
		t.Error("nil Module path accessors are not empty")
	}
	if module.FactoryInfo() != (FactoryInfo{}) {
		t.Error("nil Module FactoryInfo is not zero")
	}
	if module.Classes() != nil || module.AudioClasses() != nil {
		t.Error("nil Module class accessors are not nil")
	}
	if err := module.Close(); err != nil {
		t.Errorf("nil Module.Close = %v", err)
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrClosed) {
		t.Errorf("nil Module.Open = %v, want ErrClosed", err)
	}
	if _, err := module.Probe(); !errors.Is(err, ErrClosed) {
		t.Errorf("nil Module.Probe = %v, want ErrClosed", err)
	}
}

func TestProbeSkipsFailingClass(t *testing.T) {
	t.Parallel()
	modulePath := fixtureModule(t, "gain-multi-fail")
	infos, err := Probe(modulePath, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 || infos[0].Class.Name != "Gain" {
		t.Errorf("Probe infos = %+v", infos)
	}
	module, err := Open(modulePath, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	if _, err := module.Open("123456789ABCDEF00FEDCBA987654321", OpenOptions{}); err == nil {
		t.Error("Open of the failing class succeeded")
	}
}

func TestKeepModuleLoaded(t *testing.T) {
	t.Parallel()
	modulePath := fixtureModule(t, "gain")
	module, err := Open(modulePath, Options{KeepModuleLoaded: true})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := module.Open("", OpenOptions{})
	if err != nil {
		_ = module.Close()
		t.Fatal(err)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	if err := module.Close(); err != nil {
		t.Fatal(err)
	}
	// The C++ cache keeps the module mapped, so opening it again must
	// succeed even though every Go reference was dropped.
	again, err := Open(modulePath, Options{})
	if err != nil {
		t.Fatalf("reopen after KeepModuleLoaded: %v", err)
	}
	defer again.Close()
	if len(again.AudioClasses()) != 1 {
		t.Errorf("AudioClasses = %+v", again.AudioClasses())
	}
}

func TestNoAudioClassModule(t *testing.T) {
	t.Parallel()
	modulePath := fixtureModule(t, "controlleronly")
	module, err := Open(modulePath, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()
	if len(module.Classes()) != 1 {
		t.Errorf("Classes = %+v", module.Classes())
	}
	if len(module.AudioClasses()) != 0 {
		t.Errorf("AudioClasses = %+v", module.AudioClasses())
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrNotVST3) {
		t.Errorf("Open = %v, want ErrNotVST3", err)
	}
	if _, err := module.Probe(); !errors.Is(err, ErrNotVST3) {
		t.Errorf("Probe = %v, want ErrNotVST3", err)
	}
}

func TestOpenNormalizesRelativeModulePath(t *testing.T) {
	t.Parallel()
	bundle := fixtureBundle(t, "gain")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, bundle)
	if err != nil {
		t.Fatal(err)
	}
	module, err := Open(relative, Options{})
	if err != nil {
		t.Fatalf("Open(%q): %v", relative, err)
	}
	defer module.Close()

	abs, err := filepath.Abs(relative)
	if err != nil {
		t.Fatal(err)
	}
	abs = filepath.Clean(abs)
	if module.Path() != abs {
		t.Errorf("Path = %q, want %q", module.Path(), abs)
	}
	infos, err := module.Probe()
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 || infos[0].Path != abs {
		t.Errorf("Probe paths = %+v, want %q", infos, abs)
	}
}
