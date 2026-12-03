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
	if info.MIDIInputChannels != 1 || info.MIDIOutputChannels != 0 {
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
