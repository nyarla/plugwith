package vst2

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/host"
	"pipelined.dev/audio/vst2"
)

// buildFixture compiles testdata/gain.c into a native VST2 plugin and
// returns its path. Building a native plugin (instead of using a Go one)
// keeps the test close to how real plugins are loaded.
func buildFixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	dir, err := os.MkdirTemp("", "plugwith-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	out := filepath.Join(dir, "gain"+vst2.FileExtension)
	cmd := exec.Command(ccPath, "-shared", "-fPIC", "-o", out, filepath.Join("testdata", "gain.c"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build fixture: %v\n%s", err, b)
	}
	return out
}

func TestProbe(t *testing.T) {
	path := buildFixture(t)

	info, err := Probe(path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.Path != path {
		t.Errorf("Path = %q, want %q", info.Path, path)
	}
	if info.FileName != "gain"+vst2.FileExtension {
		t.Errorf("FileName = %q", info.FileName)
	}
	if info.PluginName != "Gain" {
		t.Errorf("PluginName = %q", info.PluginName)
	}
	if info.ProductName != "plugwith test plugin" {
		t.Errorf("ProductName = %q", info.ProductName)
	}
	if info.Vendor != "nyarla" {
		t.Errorf("Vendor = %q", info.Vendor)
	}
	if info.VendorVersion != 1234 {
		t.Errorf("VendorVersion = %d", info.VendorVersion)
	}
	if info.VSTVersion != 2400 {
		t.Errorf("VSTVersion = %d", info.VSTVersion)
	}
	if info.Category != vst2.PluginCategoryEffect || info.CategoryName != "Effect" {
		t.Errorf("Category = %v (%q)", info.Category, info.CategoryName)
	}
	if info.Kind != host.KindEffect || info.Kind.IsInstrument() {
		t.Errorf("Kind = %q", info.Kind)
	}
	if !info.HeaderAvailable {
		t.Fatal("HeaderAvailable = false")
	}
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Errorf("I/O = %d/%d", info.Inputs, info.Outputs)
	}
	if info.UniqueID != "tset" || info.UniqueIDValue != 0x74736574 {
		t.Errorf("UniqueID = %q (%#x)", info.UniqueID, info.UniqueIDValue)
	}
	if info.Version != 1000 {
		t.Errorf("Version = %d", info.Version)
	}
	if info.HasEditor {
		t.Error("HasEditor = true, want false")
	}
	if info.NumParams != 2 || info.NumPrograms != 2 {
		t.Errorf("params/programs = %d/%d", info.NumParams, info.NumPrograms)
	}
	if info.MIDIInputChannels != 0 || info.MIDIOutputChannels != 0 {
		t.Errorf("MIDI channels = %d/%d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	if info.CurrentProgram != "Init" {
		t.Errorf("CurrentProgram = %q", info.CurrentProgram)
	}
	if !info.FloatProcessing || info.DoubleProcessing {
		t.Errorf("precision = float:%v double:%v", info.FloatProcessing, info.DoubleProcessing)
	}

	if len(info.Parameters) != 2 {
		t.Fatalf("parameters = %d, want 2", len(info.Parameters))
	}
	gain := info.Parameters[0]
	if gain.Name != "Gain" || gain.Unit != "db" || gain.Display != "+0.50" {
		t.Errorf("gain parameter = %+v", gain)
	}
	if !gain.Automated {
		t.Error("gain.Automated = false")
	}
	if !gain.HasProperties || !gain.IntegerRange || gain.Min != 0 || gain.Max != 100 {
		t.Errorf("gain properties = %+v", gain)
	}
	mode := info.Parameters[1]
	if !mode.HasProperties || !mode.Switch || mode.ShortLabel != "Mode" {
		t.Errorf("mode properties = %+v", mode)
	}
	if mode.Automated {
		t.Error("mode.Automated = true, want false")
	}

	if strings.Join(info.Programs, ",") != "Init,Loud" {
		t.Errorf("Programs = %v", info.Programs)
	}

	want := map[string]int8{"supportsDouble": 1, "bypass": -1, "receiveVstMidiEvent": 0}
	for _, c := range info.Capabilities {
		if expected, ok := want[c.Name]; ok {
			if c.Answer != expected {
				t.Errorf("capability %s = %d, want %d", c.Name, c.Answer, expected)
			}
			if c.Supported() != (expected > 0) {
				t.Errorf("capability %s Supported() mismatch", c.Name)
			}
		}
	}
}

func TestProbeDebug(t *testing.T) {
	path := buildFixture(t)
	var lines []string
	_, err := ProbeWith(path, Options{Debug: func(line string) { lines = append(lines, line) }})
	if err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	if len(lines) == 0 {
		t.Fatal("debug callback received no lines")
	}
	var hostCallbacks, dispatches int
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "host callback:"):
			hostCallbacks++
		case strings.HasPrefix(line, "plugin dispatch:"):
			dispatches++
		}
	}
	if dispatches == 0 {
		t.Error("no plugin dispatch was logged")
	}
}

func TestProbeMissingFile(t *testing.T) {
	if _, err := Probe(filepath.Join(t.TempDir(), "missing.so")); err == nil {
		t.Fatal("Probe returned no error for a missing plugin")
	}
}

func TestScan(t *testing.T) {
	path := buildFixture(t)
	dir := filepath.Dir(path)

	// A library that is not a plugin must not abort the scan.
	if err := os.WriteFile(filepath.Join(dir, "not-a-plugin"+vst2.FileExtension), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := Scan([]string{dir}, Options{})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	var found, failed int
	for _, r := range results {
		if r.Err != nil {
			failed++
			continue
		}
		found++
		if r.Info.PluginName != "Gain" {
			t.Errorf("PluginName = %q", r.Info.PluginName)
		}
	}
	if found != 1 || failed != 1 {
		t.Errorf("found/failed = %d/%d, want 1/1", found, failed)
	}
}

func TestPluginPaths(t *testing.T) {
	path := buildFixture(t)
	dir := filepath.Dir(path)

	other := filepath.Join(dir, "ok"+vst2.FileExtension)
	if err := os.WriteFile(other, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Duplicated directories and explicit paths are reported once, and
	// files with another extension are ignored.
	paths, err := PluginPaths([]string{dir, dir, path, other})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("paths = %v, want the plugin and the other library", paths)
	}

	if _, err := PluginPaths([]string{filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("PluginPaths returned no error for a missing directory")
	}

	existing := ExistingDirs([]string{dir, filepath.Join(dir, "missing")})
	if len(existing) != 1 || existing[0] != dir {
		t.Errorf("ExistingDirs = %v, want [%s]", existing, dir)
	}
}
