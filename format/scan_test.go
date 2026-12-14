package format

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func writeScanFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("scan fixture"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestDiscoverPluginsMixedFormats(t *testing.T) {
	root := t.TempDir()
	vst2 := filepath.Join(root, "vst2", "gain.so")
	clap := filepath.Join(root, "clap", "gain.clap")
	nested := filepath.Join(root, "deep", "nested", "upper.SO")
	bundle := filepath.Join(root, "vst3", "Gain.vst3")
	inner := filepath.Join(bundle, "Contents", "x86_64-linux", "Gain.so")
	otherInner := filepath.Join(bundle, "Contents", "x86_64-linux", "Helper.so")
	ignored := filepath.Join(root, "README.txt")

	for _, path := range []string{vst2, clap, nested, inner, otherInner, ignored} {
		writeScanFile(t, path)
	}

	paths, warnings := DiscoverPlugins([]string{root})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	want := []string{clap, nested, vst2, bundle}
	sort.Strings(want)
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}
	// The module inside the bundle must not be reported a second time.
	for _, path := range paths {
		if path == inner || path == otherInner {
			t.Errorf("bundle module %q was discovered separately", path)
		}
	}
}

func TestDiscoverPluginsExplicitPathsAndCase(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "Gain.VST3")
	module := filepath.Join(bundle, "Contents", "x86_64-linux", "Gain.so")
	writeScanFile(t, module)
	clap := filepath.Join(dir, "gain.CLAP")
	writeScanFile(t, clap)
	explicit := filepath.Join(dir, "plugin-without-extension")
	writeScanFile(t, explicit)

	// An explicit bundle directory is one candidate and is not walked. An
	// explicit file is accepted regardless of its extension.
	paths, warnings := DiscoverPlugins([]string{bundle, explicit, clap, clap})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	want := []string{bundle, explicit, clap}
	sort.Strings(want)
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %v, want %v", paths, want)
	}
}

func TestDiscoverPluginsDeduplicatesRoots(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "gain.so")
	writeScanFile(t, path)

	paths, warnings := DiscoverPlugins([]string{dir, dir + string(filepath.Separator), path, path})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if !reflect.DeepEqual(paths, []string{path}) {
		t.Errorf("paths = %v, want [%s]", paths, path)
	}
}

func TestDiscoverPluginsVST3ModuleFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Gain.vst3")
	writeScanFile(t, path)

	paths, warnings := DiscoverPlugins([]string{dir})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if !reflect.DeepEqual(paths, []string{path}) {
		t.Errorf("paths = %v, want [%s]", paths, path)
	}
}

func TestDiscoverPluginsMissingRootDoesNotAbort(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "gain.so")
	writeScanFile(t, existing)
	missing := filepath.Join(dir, "missing")

	paths, warnings := DiscoverPlugins([]string{missing, existing})
	if !reflect.DeepEqual(paths, []string{existing}) {
		t.Errorf("paths = %v, want [%s]", paths, existing)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one", warnings)
	}
	if warnings[0].Path != missing {
		t.Errorf("warning path = %q, want %q", warnings[0].Path, missing)
	}
	if !errors.Is(warnings[0], os.ErrNotExist) {
		t.Errorf("warning does not wrap os.ErrNotExist: %v", warnings[0])
	}
}

func TestDiscoverPluginsExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "gain.so")
	writeScanFile(t, path)

	paths, warnings := DiscoverPlugins([]string{"~/gain.so"})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v, want none", warnings)
	}
	if !reflect.DeepEqual(paths, []string{path}) {
		t.Errorf("paths = %v, want [%s]", paths, path)
	}
}

func TestScanWarningError(t *testing.T) {
	base := errors.New("permission denied")
	warning := ScanWarning{Path: "/plugins/private", Err: base}
	if got, want := warning.Error(), "/plugins/private: permission denied"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if !errors.Is(warning, base) {
		t.Error("ScanWarning does not unwrap its error")
	}
}
