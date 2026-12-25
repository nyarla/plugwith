package clap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenModule(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer module.Close()

	if module.Path() != path {
		t.Errorf("Path = %q, want %q", module.Path(), path)
	}
	abs, _ := filepath.Abs(path)
	if module.ModulePath() != abs {
		t.Errorf("ModulePath = %q, want %q", module.ModulePath(), abs)
	}
	if module.CLAPVersion().String() != "1.2.10" {
		t.Errorf("CLAPVersion = %s", module.CLAPVersion())
	}
	if module.PluginCount() != 1 {
		t.Fatalf("PluginCount = %d", module.PluginCount())
	}
	plugins := module.Plugins()
	if len(plugins) != 1 {
		t.Fatalf("Plugins = %d", len(plugins))
	}
	info := plugins[0]
	if info.ID != "jp.nyarla.plugwith.gain" || info.Name != "Gain" {
		t.Errorf("descriptor = %+v", info)
	}
	if info.Vendor != "nyarla" || info.Version != "1.2.3" {
		t.Errorf("vendor/version = %q/%q", info.Vendor, info.Version)
	}
	if info.URL == "" || info.ManualURL == "" || info.SupportURL == "" {
		t.Errorf("descriptor URLs are incomplete: %+v", info)
	}
	if info.Kind != KindEffect {
		t.Errorf("Kind = %q", info.Kind)
	}
	if info.CLAPVersion.String() != "1.2.10" {
		t.Errorf("descriptor CLAPVersion = %s", info.CLAPVersion)
	}
	if len(info.Features) < 2 || info.Features[0] != "audio-effect" {
		t.Errorf("Features = %v", info.Features)
	}
	if info.HasEditor || info.Inputs != 0 {
		t.Errorf("descriptor-only Info should not have capabilities: %+v", info)
	}

	// Plugins returns a copy.
	plugins[0].Name = "mutated"
	if module.Plugins()[0].Name != "Gain" {
		t.Fatal("Plugins returned a shared slice")
	}

	if err := module.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := module.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if module.Plugins() != nil || module.PluginCount() != 0 {
		t.Fatal("closed module still exposes plugins")
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Open after Close = %v, want ErrClosed", err)
	}
	if _, err := module.Probe(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Probe after Close = %v, want ErrClosed", err)
	}
}

func TestOpenPluginByID(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	module, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	inst, err := module.Open("jp.nyarla.plugwith.gain", OpenOptions{})
	if err != nil {
		t.Fatalf("Module.Open: %v", err)
	}
	if inst.PluginID() != "jp.nyarla.plugwith.gain" {
		t.Errorf("PluginID = %q", inst.PluginID())
	}
	if inst.PluginName() != "Gain" {
		t.Errorf("PluginName = %q", inst.PluginName())
	}
	if inst.Path() != path {
		t.Errorf("Path = %q", inst.Path())
	}
	_ = inst.Close()
	if _, err := module.Open("does.not.exist", OpenOptions{}); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("missing plugin = %v, want ErrPluginNotFound", err)
	}
}

func TestOpenBundledModule(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain-bundled")
	module, err := Open(path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	if module.PluginCount() != 2 {
		t.Fatalf("PluginCount = %d", module.PluginCount())
	}
	plugins := module.Plugins()
	if plugins[0].Kind != KindEffect || plugins[1].Kind != KindInstrument {
		t.Fatalf("kinds = %q/%q", plugins[0].Kind, plugins[1].Kind)
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrMultiplePlugins) {
		t.Fatalf("empty selection = %v, want ErrMultiplePlugins", err)
	}
	for index, plugin := range plugins {
		inst, err := module.OpenIndex(index, OpenOptions{})
		if err != nil {
			t.Fatalf("OpenIndex(%d): %v", index, err)
		}
		if inst.PluginID() != plugin.ID {
			t.Errorf("OpenIndex(%d) = %q, want %q", index, inst.PluginID(), plugin.ID)
		}
		_ = inst.Close()
	}
	if _, err := module.OpenIndex(2, OpenOptions{}); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("OpenIndex(2) = %v", err)
	}
	if _, err := module.OpenIndex(-1, OpenOptions{}); !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("OpenIndex(-1) = %v", err)
	}
}

func TestProbe(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	infos, err := Probe(path, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d infos", len(infos))
	}
	info := infos[0]
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Errorf("channels = %d/%d", info.Inputs, info.Outputs)
	}
	if len(info.AudioInputs) != 1 || len(info.AudioOutputs) != 1 {
		t.Errorf("audio ports = %d/%d", len(info.AudioInputs), len(info.AudioOutputs))
	}
	if info.AudioInputs[0].ChannelCount != 2 || info.AudioInputs[0].PortType != PortStereo {
		t.Errorf("input port = %+v", info.AudioInputs[0])
	}
	if !info.AudioInputs[0].IsMain() || !info.AudioInputs[0].Supports64Bit() {
		t.Errorf("input flags = %#x", info.AudioInputs[0].Flags)
	}
	if len(info.NoteInputs) != 1 || len(info.NoteOutputs) != 1 {
		t.Errorf("note ports = %d/%d", len(info.NoteInputs), len(info.NoteOutputs))
	}
	if info.NoteInputs[0].PreferredDialect != NoteDialectMIDI {
		t.Errorf("preferred dialect = %#x", info.NoteInputs[0].PreferredDialect)
	}
	if !info.NoteInputs[0].SupportsDialect(NoteDialectCLAP) ||
		!info.NoteInputs[0].SupportsDialect(NoteDialectMIDI2) {
		t.Errorf("dialects = %#x", info.NoteInputs[0].SupportedDialects)
	}
	if !info.DoubleProcessing || !info.FloatProcessing {
		t.Errorf("processing formats = %v/%v", info.FloatProcessing, info.DoubleProcessing)
	}
	if info.LatencySamples != 64 || info.TailSamples != 128 {
		t.Errorf("latency/tail = %d/%d", info.LatencySamples, info.TailSamples)
	}
	if !info.HasEditor {
		t.Error("HasEditor = false")
	}
	if len(info.Parameters) != 10 {
		t.Fatalf("Parameters = %d", len(info.Parameters))
	}
	if info.Parameters[0].Name != "Gain" || info.Parameters[0].ID != 1 {
		t.Errorf("parameter[0] = %+v", info.Parameters[0])
	}
	if info.MIDIInputChannels != 1 || info.MIDIOutputChannels != 1 {
		t.Errorf("MIDI channels = %d/%d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
}

func TestProbeBundledPartialFailure(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain-bundled-fail")
	infos, err := Probe(path, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 || infos[0].ID != "jp.nyarla.plugwith.gain" {
		t.Fatalf("Probe = %+v", infos)
	}

	broken := fixtureModule(t, "gain-bundled-broken")
	infos, err = Probe(broken, Options{})
	if err != nil {
		t.Fatalf("Probe(broken): %v", err)
	}
	if len(infos) != 1 || infos[0].ID != "jp.nyarla.plugwith.gain" {
		t.Fatalf("Probe(broken) = %+v", infos)
	}
}

func TestProbeAllFail(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "nullcreate")
	infos, err := Probe(path, Options{})
	if err == nil {
		t.Fatalf("Probe = %+v, want error", infos)
	}
	if errors.Is(err, ErrClosed) {
		t.Fatalf("error = %v, want a probe failure", err)
	}
}

func TestOpenErrors(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"badfactory", "noentry"} {
		_, err := Open(fixtureModule(t, name), Options{})
		if err == nil {
			t.Fatalf("Open(%s) succeeded", name)
		}
		if !errors.Is(err, ErrNotCLAP) {
			t.Fatalf("Open(%s) = %v, want ErrNotCLAP", name, err)
		}
	}
	if _, err := Open(fixtureModule(t, "gain-badentry"), Options{}); err == nil {
		t.Fatal("Open(gain-badentry) succeeded")
	}
	badinit, err := Open(fixtureModule(t, "gain-badinit"), Options{})
	if err != nil {
		t.Fatalf("Open(gain-badinit): %v", err)
	}
	defer badinit.Close()
	if _, err := badinit.Open("", OpenOptions{}); err == nil {
		t.Fatal("Open(gain-badinit) instance succeeded")
	}
	module, err := Open(fixtureModule(t, "nullcreate"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	if _, err := module.Open("", OpenOptions{}); err == nil || !errors.Is(err, ErrPluginNotFound) {
		t.Fatalf("nullcreate Open = %v", err)
	}
}

func TestOpenPluginConvenience(t *testing.T) {
	t.Parallel()
	inst, err := OpenPluginIndex(fixtureModule(t, "gain-bundled"), 1, OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPluginIndex: %v", err)
	}
	defer inst.Close()
	if inst.PluginID() != "jp.nyarla.plugwith.synth" {
		t.Fatalf("PluginID = %q", inst.PluginID())
	}
	inst2, err := OpenPlugin(fixtureModule(t, "gain"), "", OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPlugin: %v", err)
	}
	defer inst2.Close()
}

func TestModuleNilAndProbeNil(t *testing.T) {
	t.Parallel()
	var module *Module
	if module.Path() != "" || module.PluginCount() != 0 || module.Plugins() != nil {
		t.Fatal("nil Module methods returned data")
	}
	if err := module.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := module.Open("", OpenOptions{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil Open = %v", err)
	}
	if _, err := module.Probe(); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil Probe = %v", err)
	}
}

func TestModuleDebugCallback(t *testing.T) {
	t.Parallel()
	var lines []string
	// KeepModuleLoaded entries from earlier tests or -count runs must not
	// suppress the load trace, so this test owns a fresh copy of the library.
	path := uniqueFixtureModule(t, "gain")
	module, err := Open(path, Options{Debug: func(line string) { lines = append(lines, line) }})
	if err != nil {
		t.Fatal(err)
	}
	defer module.Close()
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "clap factory") || !strings.Contains(joined, "loaded CLAP library") {
		t.Fatalf("debug lines = %q", joined)
	}
}

func TestRepeatedOpenClose(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	for i := 0; i < 8; i++ {
		module, err := Open(path, Options{})
		if err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		inst, err := module.Open("", OpenOptions{})
		if err != nil {
			t.Fatalf("iteration %d open instance: %v", i, err)
		}
		if err := inst.Close(); err != nil {
			t.Fatalf("iteration %d instance close: %v", i, err)
		}
		if err := module.Close(); err != nil {
			t.Fatalf("iteration %d module close: %v", i, err)
		}
	}
}

func TestKeepModuleLoaded(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	for i := 0; i < 3; i++ {
		module, err := Open(path, Options{KeepModuleLoaded: true})
		if err != nil {
			t.Fatal(err)
		}
		inst, err := module.Open("", OpenOptions{KeepModuleLoaded: true})
		if err != nil {
			t.Fatal(err)
		}
		_ = inst.Close()
		_ = module.Close()
	}
}

func TestInstanceSurvivesModuleClose(t *testing.T) {
	t.Parallel()
	module, err := Open(fixtureModule(t, "gain"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	inst, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	if err := module.Close(); err != nil {
		t.Fatal(err)
	}
	if err := module.Close(); err != nil {
		t.Fatal(err)
	}
	if err := inst.Activate(44100, 1, 64); err != nil {
		t.Fatalf("Activate after Module.Close: %v", err)
	}
	in := [][]float32{{1, 2}, {3, 4}}
	out := [][]float32{{0, 0}, {0, 0}}
	if _, err := inst.ProcessFloat(2, in, out, nil); err != nil {
		t.Fatalf("Process after Module.Close: %v", err)
	}
	if _, err := inst.StateData(); err != nil {
		t.Fatalf("StateData after Module.Close: %v", err)
	}
	if err := inst.CreateGUI(GUIApiX11, false); err != nil {
		t.Fatalf("CreateGUI after Module.Close: %v", err)
	}
}

func TestOpenNormalizesRelativeModulePath(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(cwd, path)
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
	plugins := module.Plugins()
	if len(plugins) != 1 || plugins[0].Path != abs {
		t.Errorf("descriptor paths = %+v, want %q", plugins, abs)
	}
	inst, err := module.Open("", OpenOptions{})
	if err != nil {
		t.Fatalf("module.Open: %v", err)
	}
	defer inst.Close()
	if inst.Path() != abs || inst.Info().Path != abs {
		t.Errorf("instance paths = %q/%q, want %q", inst.Path(), inst.Info().Path, abs)
	}
}

func FuzzDescriptorInfo(f *testing.F) {
	f.Add("jp.example.gain", "Gain", "nyarla", "1.2.3", []byte("audio-effect\x00instrument"))
	f.Add("", "Gain", "", "", []byte(nil))
	f.Add("id", "", "vendor", "", []byte("unknown\x00"))
	f.Fuzz(func(t *testing.T, id, name, vendor, version string, rawFeatures []byte) {
		features := strings.Split(string(rawFeatures), "\x00")
		info, err := descriptorInfo("/tmp/test.clap", descriptorFields{
			ID:          id,
			Name:        name,
			Vendor:      vendor,
			Version:     version,
			Description: string(rawFeatures),
			CLAPVersion: Version{Major: 1, Minor: 2, Revision: 10},
			Features:    features,
		})
		if id == "" || name == "" {
			if err == nil {
				t.Fatal("descriptor with an empty mandatory field was accepted")
			}
			return
		}
		if err != nil {
			t.Fatalf("valid descriptor rejected: %v", err)
		}
		if info.ID != id || info.Name != name || info.Vendor != vendor || info.Version != version {
			t.Fatalf("descriptor fields changed: %+v", info)
		}
		if info.Path != "/tmp/test.clap" || info.FileName != "test.clap" || info.Format != Format {
			t.Fatalf("descriptor path fields = %+v", info)
		}
		if info.Kind != KindOf(features) || len(info.Features) != len(features) {
			t.Fatalf("descriptor features = %+v, kind = %s", info.Features, info.Kind)
		}
		if info.Kind != KindOf(info.Features) {
			t.Fatalf("Kind is not stable for %q", info.Features)
		}
	})
}
