package format

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// Native stubs are enough for detection: the preflights only inspect the ELF
// dynamic symbol table, they do not call the entry points.
var detectModules = map[string][]string{
	"vst2":      {"VSTPluginMain"},
	"clap":      {"clap_entry"},
	"vst3":      {"GetPluginFactory"},
	"vst2-clap": {"VSTPluginMain", "clap_entry"},
	"clap-vst3": {"clap_entry", "GetPluginFactory"},
	"all":       {"VSTPluginMain", "clap_entry", "GetPluginFactory"},
	"none":      {"pw_unused"},
}

var detectFixtures struct {
	dir  string
	err  error
	skip string
}

func TestMain(m *testing.M) {
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			detectFixtures.skip = "native ELF fixtures are only built on Linux in non-short mode"
			return m.Run()
		}
		cc := os.Getenv("CC")
		if cc == "" {
			cc = "cc"
		}
		ccPath, err := exec.LookPath(cc)
		if err != nil {
			detectFixtures.skip = "C compiler not available: " + err.Error()
			return m.Run()
		}
		dir, err := os.MkdirTemp("", "plugwith-format-detect-")
		if err != nil {
			detectFixtures.err = err
			return m.Run()
		}
		defer os.RemoveAll(dir)
		detectFixtures.dir = dir

		names := make([]string, 0, len(detectModules))
		for name := range detectModules {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if err := buildStub(ccPath, filepath.Join(dir, name+".so"), detectModules[name]); err != nil {
				detectFixtures.err = fmt.Errorf("build %s: %w", name, err)
				return m.Run()
			}
		}
		return m.Run()
	}()
	os.Exit(code)
}

func buildStub(ccPath, out string, symbols []string) error {
	var source strings.Builder
	source.WriteString("/* generated format detection fixture */\n")
	for _, symbol := range symbols {
		fmt.Fprintf(&source, "void %s(void) {}\n", symbol)
	}
	src := strings.TrimSuffix(out, filepath.Ext(out)) + ".c"
	if err := os.WriteFile(src, []byte(source.String()), 0o644); err != nil {
		return err
	}
	cmd := exec.Command(ccPath, "-shared", "-fPIC", "-O0", "-o", out, src)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w\n%s", err, output)
	}
	return nil
}

func requireDetectionFixture(t *testing.T, name string) string {
	t.Helper()
	if detectFixtures.skip != "" {
		t.Skip(detectFixtures.skip)
	}
	if detectFixtures.err != nil {
		t.Fatal(detectFixtures.err)
	}
	path := filepath.Join(detectFixtures.dir, name+".so")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return path
}

func TestFormatString(t *testing.T) {
	cases := []struct {
		format Format
		want   string
	}{
		{Unknown, "unknown"},
		{VST2, "VST2"},
		{VST3, "VST3"},
		{CLAP, "CLAP"},
	}
	for _, tc := range cases {
		if got := tc.format.String(); got != tc.want {
			t.Errorf("%d.String() = %q, want %q", tc.format, got, tc.want)
		}
	}
}

func TestEvidenceString(t *testing.T) {
	cases := []struct {
		evidence Evidence
		want     string
	}{
		{EvidenceNone, "none"},
		{EvidenceExtension, "extension"},
		{EvidenceBundle, "bundle"},
		{EvidenceEntryPoint, "entry-point"},
	}
	for _, tc := range cases {
		if got := tc.evidence.String(); got != tc.want {
			t.Errorf("%d.String() = %q, want %q", tc.evidence, got, tc.want)
		}
	}
}

func TestDetectExtensionIsAuthoritative(t *testing.T) {
	// The paths do not exist: the extension alone decides the format and the
	// format-specific loader is responsible for the missing-file error.
	cases := []struct {
		name   string
		path   string
		format Format
		detail string
	}{
		{"clap", "/plugins/gain.clap", CLAP, ".clap"},
		{"clap upper", "/plugins/gain.CLAP", CLAP, ".clap"},
		{"vst3", "/plugins/gain.vst3", VST3, ".vst3"},
		{"vst3 upper", "/plugins/gain.VST3", VST3, ".vst3"},
		{"clap wins over vst3", "/plugins/gain.vst3.clap", CLAP, ".clap"},
		{"vst3 trailing separator", "/plugins/gain.vst3/", VST3, ".vst3"},
		{"clap trailing separator", "/plugins/gain.clap//", CLAP, ".clap"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect(tc.path)
			if err != nil {
				t.Fatalf("Detect(%q): %v", tc.path, err)
			}
			if got.Format != tc.format {
				t.Errorf("Format = %v, want %v", got.Format, tc.format)
			}
			if got.Evidence != EvidenceExtension {
				t.Errorf("Evidence = %v, want extension", got.Evidence)
			}
			if got.Detail != tc.detail {
				t.Errorf("Detail = %q, want %q", got.Detail, tc.detail)
			}
		})
	}
}

func TestDetectExtensionDoesNotInspectContents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-plugin.clap")
	if err := os.WriteFile(path, []byte("this is not an ELF file"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Detect(path)
	if err != nil {
		t.Fatalf("Detect(%q): %v", path, err)
	}
	if got.Format != CLAP || got.Evidence != EvidenceExtension {
		t.Errorf("result = %+v, want CLAP by extension", got)
	}
}

func TestDetectEntryPointOrder(t *testing.T) {
	cases := []struct {
		name   string
		module string
		format Format
		detail string
	}{
		{"vst2", "vst2", VST2, "VSTPluginMain"},
		{"clap", "clap", CLAP, "clap_entry"},
		{"vst3", "vst3", VST3, "GetPluginFactory"},
		{"vst2 before clap", "vst2-clap", VST2, "VSTPluginMain"},
		{"clap before vst3", "clap-vst3", CLAP, "clap_entry"},
		{"vst2 before all", "all", VST2, "VSTPluginMain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := requireDetectionFixture(t, tc.module)
			got, err := Detect(path)
			if err != nil {
				t.Fatalf("Detect(%q): %v", path, err)
			}
			if got.Format != tc.format {
				t.Errorf("Format = %v, want %v", got.Format, tc.format)
			}
			if got.Evidence != EvidenceEntryPoint {
				t.Errorf("Evidence = %v, want entry-point", got.Evidence)
			}
			if got.Detail != tc.detail {
				t.Errorf("Detail = %q, want %q", got.Detail, tc.detail)
			}
		})
	}
}

func TestDetectVST3BundleWithoutExtension(t *testing.T) {
	module := requireDetectionFixture(t, "vst3")
	bundle := filepath.Join(t.TempDir(), "gain")
	dir := filepath.Join(bundle, "Contents", testMachineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gain.so"), data, 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := Detect(bundle)
	if err != nil {
		t.Fatalf("Detect(%q): %v", bundle, err)
	}
	if got.Format != VST3 {
		t.Errorf("Format = %v, want VST3", got.Format)
	}
	if got.Evidence != EvidenceBundle {
		t.Errorf("Evidence = %v, want bundle", got.Evidence)
	}
	if got.Detail != bundle {
		t.Errorf("Detail = %q, want %q", got.Detail, bundle)
	}

	// A shell completing a directory often appends a separator. The
	// extension-independent fallback must still recognize the bundle.
	trailing, err := Detect(bundle + string(os.PathSeparator))
	if err != nil {
		t.Fatalf("Detect(%q): %v", bundle+string(os.PathSeparator), err)
	}
	if trailing.Format != VST3 {
		t.Errorf("Format with trailing separator = %v, want VST3", trailing.Format)
	}
	if trailing.Evidence != EvidenceBundle {
		t.Errorf("Evidence with trailing separator = %v, want bundle", trailing.Evidence)
	}
}

func TestDetectRejectsNonPlugins(t *testing.T) {
	text := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(text, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		path string
	}{
		{"empty", ""},
		{"missing", filepath.Join(t.TempDir(), "missing.so")},
		{"text", text},
		{"plain directory", t.TempDir()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Detect(tc.path)
			if err == nil {
				t.Fatalf("Detect(%q) returned no error (result %+v)", tc.path, got)
			}
			if !errors.Is(err, ErrNotPlugin) {
				t.Errorf("error = %v, want ErrNotPlugin", err)
			}
			if got != (Result{}) {
				t.Errorf("result = %+v, want zero value", got)
			}
		})
	}
}

func TestDetectErrorListsEveryProbe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.so")
	if err := os.WriteFile(path, []byte("not an ELF file"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Detect(path)
	if err == nil {
		t.Fatal("Detect accepted a text file")
	}
	for _, want := range []string{"VST2:", "CLAP:", "VST3:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not mention %q", err, path)
	}
}

func testMachineName() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i386"
	case "arm":
		return "armv7l"
	default:
		return runtime.GOARCH
	}
}
