package clap

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/host"
)

// buildFixture compiles testdata/minimal.c into a native CLAP plugin and
// returns its path. A native plugin keeps the test close to how real
// plugins are loaded.
func buildFixture(t *testing.T, extra ...string) string {
	t.Helper()
	return buildSource(t, filepath.Join("testdata", "minimal.c"), extra...)
}

// buildSource compiles one of the C fixtures into a native CLAP library and
// returns its path.
func buildSource(t *testing.T, source string, extra ...string) string {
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
	name := strings.TrimSuffix(filepath.Base(source), ".c") + ".clap"
	out := filepath.Join(t.TempDir(), name)
	args := []string{
		"-shared", "-fPIC",
		"-I", filepath.Join("..", "..", "include"),
		"-o", out,
	}
	args = append(args, extra...)
	args = append(args, source)
	cmd := exec.Command(ccPath, args...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build fixture: %v\n%s", err, b)
	}
	return out
}

func TestProbe(t *testing.T) {
	path := buildFixture(t)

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
	if info.FileName != "minimal.clap" {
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
	if info.Kind != host.KindEffect {
		t.Errorf("Kind = %q, want %q", info.Kind, host.KindEffect)
	}
	if info.Details.ID != "jp.nyarla.plugwith.test" {
		t.Errorf("Details.ID = %q", info.Details.ID)
	}
	if info.Details.Description != "plugwith test plugin" {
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
	if got := strings.Join(info.Details.Features, ","); got != "audio-effect,stereo" {
		t.Errorf("Details.Features = %q", got)
	}
	if info.Inputs != nil || info.Outputs != nil {
		t.Errorf("I/O = %v/%v, want unknown", info.Inputs, info.Outputs)
	}
	if info.NumParams != nil {
		t.Errorf("NumParams = %v, want unknown", *info.NumParams)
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
}

func TestPreflightRejectsMissingEntry(t *testing.T) {
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	if runtime.GOOS != "linux" {
		t.Skipf("ELF fixture is not available on %s", runtime.GOOS)
	}
	out := filepath.Join(t.TempDir(), "not-clap.so")
	cmd := exec.Command(ccPath,
		"-shared", "-fPIC",
		"-o", out,
		filepath.Join("..", "vst2", "testdata", "gain.c"),
	)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build fixture: %v\n%s", err, b)
	}
	err = Preflight(out)
	if err == nil {
		t.Fatal("Preflight accepted a shared library without clap_entry")
	}
	if !strings.Contains(err.Error(), entrySymbol) {
		t.Errorf("error = %v, want mention of %s", err, entrySymbol)
	}
}

func TestProbeBundled(t *testing.T) {
	path := buildFixture(t, "-DPLUGWITH_BUNDLED")

	infos, err := Probe(path)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 2 {
		t.Fatalf("Probe returned %d plugins, want 2", len(infos))
	}
	if infos[0].Details.ID != "jp.nyarla.plugwith.test" || infos[0].Kind != host.KindEffect {
		t.Errorf("first plugin = %q (%q)", infos[0].Details.ID, infos[0].Kind)
	}
	if infos[1].Details.ID != "jp.nyarla.plugwith.synth" || infos[1].Kind != host.KindInstrument {
		t.Errorf("second plugin = %q (%q)", infos[1].Details.ID, infos[1].Kind)
	}
	for _, info := range infos {
		if info.Path != path {
			t.Errorf("Path = %q, want %q", info.Path, path)
		}
	}
}
