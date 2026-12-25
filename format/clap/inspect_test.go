package clap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	core "github.com/nyarla/plugwith/lib/clap"
)

func TestProbeDescriptorOnly(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain")
	infos, err := Probe(path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want 1", len(infos))
	}
	info := infos[0]

	if info.Path != path {
		t.Errorf("Path = %q, want %q", info.Path, path)
	}
	if info.FileName != "gain.clap" {
		t.Errorf("FileName = %q", info.FileName)
	}
	if info.Format != Format {
		t.Errorf("Format = %q", info.Format)
	}
	if info.PluginName != "Gain" {
		t.Errorf("PluginName = %q", info.PluginName)
	}
	if info.ProductName != "" {
		t.Errorf("ProductName = %q, want empty", info.ProductName)
	}
	if info.Vendor != "nyarla" {
		t.Errorf("Vendor = %q", info.Vendor)
	}
	if info.Version != "1.2.3" {
		t.Errorf("Version = %q", info.Version)
	}
	if info.Details.ID != "jp.nyarla.plugwith.gain" {
		t.Errorf("Details.ID = %q", info.Details.ID)
	}
	if info.Details.Description != "plugwith CLAP test plugin" {
		t.Errorf("Details.Description = %q", info.Details.Description)
	}
	if info.Details.URL != "https://example.com/plugwith" {
		t.Errorf("Details.URL = %q", info.Details.URL)
	}
	if info.Details.ManualURL != "https://example.com/plugwith/manual" {
		t.Errorf("Details.ManualURL = %q", info.Details.ManualURL)
	}
	if info.Details.SupportURL != "https://example.com/plugwith/support" {
		t.Errorf("Details.SupportURL = %q", info.Details.SupportURL)
	}
	if info.Details.CLAPVersion != "1.2.10" {
		t.Errorf("Details.CLAPVersion = %q", info.Details.CLAPVersion)
	}
	if got := strings.Join(info.Details.Features, ","); got != "audio-effect,stereo,utility" {
		t.Errorf("Details.Features = %q", got)
	}
	if info.Kind != hostKindOf(core.KindEffect) {
		t.Errorf("Kind = %q", info.Kind)
	}
	if info.Inputs != nil || info.Outputs != nil ||
		info.MIDIInputChannels != nil || info.MIDIOutputChannels != nil ||
		info.NumParams != nil || info.NumPrograms != nil {
		t.Errorf("Probe returned instance capabilities: %+v", info)
	}
	if info.HasEditor {
		t.Error("Probe reports an editor without opening an instance")
	}
}

func TestProbeBundled(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain-bundled")
	infos, err := Probe(path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("Probe returned %d plugins, want 2", len(infos))
	}
	if infos[0].Details.ID != "jp.nyarla.plugwith.gain" {
		t.Errorf("first ID = %q", infos[0].Details.ID)
	}
	if infos[0].Kind != hostKindOf(core.KindEffect) {
		t.Errorf("first Kind = %q", infos[0].Kind)
	}
	if infos[1].Details.ID != "jp.nyarla.plugwith.synth" {
		t.Errorf("second ID = %q", infos[1].Details.ID)
	}
	if infos[1].Kind != hostKindOf(core.KindInstrument) {
		t.Errorf("second Kind = %q", infos[1].Kind)
	}
	if infos[1].PluginName != "Synth" {
		t.Errorf("second plugin name = %q", infos[1].PluginName)
	}
	for _, info := range infos {
		if info.Path != path {
			t.Errorf("Path = %q, want %q", info.Path, path)
		}
	}
}

func TestProbeReportsBrokenBundledDescriptor(t *testing.T) {
	t.Parallel()
	path := fixtureModule(t, "gain-bundled-broken")
	infos, err := Probe(path)
	if err == nil {
		t.Fatal("Probe hid the broken descriptor")
	}
	if !strings.Contains(err.Error(), "plugin 1") {
		t.Errorf("Probe error = %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want the one valid descriptor", len(infos))
	}
	if infos[0].Details.ID != "jp.nyarla.plugwith.gain" {
		t.Errorf("ID = %q", infos[0].Details.ID)
	}
}

func TestProbeDebug(t *testing.T) {
	t.Parallel()
	path := uniqueFixtureModule(t, "gain")
	var lines []string
	infos, err := ProbeWith(path, Options{Debug: func(line string) {
		lines = append(lines, line)
	}})
	if err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("ProbeWith returned %d plugins", len(infos))
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"loaded CLAP library", "clap factory"} {
		if !strings.Contains(joined, want) {
			t.Errorf("debug output does not contain %q:\n%s", want, joined)
		}
	}
}

func TestProbeFilesystemErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path string
		kind error
	}{
		{name: "missing file", path: filepath.Join(t.TempDir(), "missing.clap")},
		{name: "not a shared library", path: writeTextFile(t, "not a plugin")},
		{name: "directory", path: t.TempDir(), kind: core.ErrNotCLAP},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Probe(test.path)
			if err == nil {
				t.Fatal("Probe succeeded")
			}
			if test.kind != nil && !errors.Is(err, test.kind) {
				t.Errorf("error = %v, want %v", err, test.kind)
			}
		})
	}
}

func TestProbeFixtureErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		path string
		kind error
	}{
		{name: "no entry symbol", path: fixtureModule(t, "noentry"), kind: core.ErrNotCLAP},
		{name: "no factory", path: fixtureModule(t, "badfactory"), kind: core.ErrNotCLAP},
		{name: "bad entry init", path: fixtureModule(t, "gain-badentry")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Probe(test.path)
			if err == nil {
				t.Fatal("Probe succeeded")
			}
			if test.kind != nil && !errors.Is(err, test.kind) {
				t.Errorf("error = %v, want %v", err, test.kind)
			}
		})
	}
}

func TestProbeDescriptorOnlyPluginFailures(t *testing.T) {
	t.Parallel()
	// Probe never creates a plugin instance, so a broken create or init
	// callback must not hide the descriptor.
	for _, name := range []string{"nullcreate", "gain-badinit"} {
		t.Run(name, func(t *testing.T) {
			infos, err := Probe(fixtureModule(t, name))
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if len(infos) != 1 {
				t.Fatalf("Probe returned %d plugins", len(infos))
			}
		})
	}
}

func TestPreflightFilesystem(t *testing.T) {
	t.Parallel()
	if err := Preflight(""); err == nil {
		t.Error("Preflight accepted an empty path")
	}
	if err := Preflight(t.TempDir()); err == nil {
		t.Error("Preflight accepted a directory")
	}
	if err := Preflight(filepath.Join(t.TempDir(), "missing.clap")); err == nil {
		t.Error("Preflight accepted a missing file")
	}
	text := writeTextFile(t, "not a plugin")
	if err := Preflight(text); err == nil {
		t.Error("Preflight accepted a text file")
	}
}

func TestPreflightFixtures(t *testing.T) {
	t.Parallel()
	if err := Preflight(fixtureModule(t, "gain")); err != nil {
		t.Errorf("Preflight(valid): %v", err)
	}
	if err := Preflight(fixtureModule(t, "badfactory")); err != nil {
		t.Errorf("Preflight(bad factory): %v", err)
	}
	err := Preflight(fixtureModule(t, "noentry"))
	if err == nil {
		t.Fatal("Preflight accepted a library without clap_entry")
	}
	if !strings.Contains(err.Error(), core.EntrySymbol) {
		t.Errorf("error = %v, want mention of %s", err, core.EntrySymbol)
	}
}

func TestPreflightReturnsCoreError(t *testing.T) {
	t.Parallel()
	err := Preflight(fixtureModule(t, "noentry"))
	var coreErr *core.Error
	if !errors.As(err, &coreErr) {
		t.Fatalf("error type = %T, want *core.Error", err)
	}
	if coreErr.Path == "" || coreErr.Op != "preflight" {
		t.Errorf("core error = %+v", coreErr)
	}
}

func TestVersionAlias(t *testing.T) {
	t.Parallel()
	v := Version{Major: 1, Minor: 2, Revision: 10}
	if !v.IsCompatible() || v.String() != "1.2.10" {
		t.Errorf("version = %s (%v)", v, v.IsCompatible())
	}
	if (Version{Major: 0, Minor: 9}).IsCompatible() {
		t.Error("CLAP 0.9 reported as compatible")
	}
}

func writeTextFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProbeNormalizesRelativePath(t *testing.T) {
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
