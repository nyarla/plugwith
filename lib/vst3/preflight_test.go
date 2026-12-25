package vst3

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModulePathFile(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	got, err := ModulePath(module)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Errorf("ModulePath returned a relative path %q", got)
	}
	if got != module {
		t.Errorf("ModulePath = %q, want %q", got, module)
	}
}

func TestModulePathBundle(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := fixtureBundle(t, "gain")
	got, err := ModulePath(bundle)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	if !strings.HasPrefix(got, bundle+string(os.PathSeparator)) {
		t.Errorf("ModulePath = %q, want a file inside %q", got, bundle)
	}
	if filepath.Base(got) != "gain.so" {
		t.Errorf("ModulePath base = %q, want gain.so", filepath.Base(got))
	}
	st, err := os.Stat(got)
	if err != nil || st.IsDir() {
		t.Errorf("ModulePath returned a non-file: %v", err)
	}
	_ = module
}

func TestModulePathErrors(t *testing.T) {
	t.Parallel()
	if _, err := ModulePath(""); err == nil {
		t.Error("ModulePath(\"\") returned no error")
	}
	if _, err := ModulePath(filepath.Join(t.TempDir(), "missing.vst3")); err == nil {
		t.Error("ModulePath of a missing path returned no error")
	}
	dir := t.TempDir()
	if _, err := ModulePath(dir); err == nil {
		t.Error("ModulePath of an empty directory returned no error")
	}
}

func TestLooksLikeVST3(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := fixtureBundle(t, "gain")
	noentry := fixtureModule(t, "noentry")
	text := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(text, []byte("not a module"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
		want bool
	}{
		{"bundle", bundle, true},
		{"module", module, true},
		{"noentry", noentry, false},
		{"text", text, false},
		{"missing", filepath.Join(t.TempDir(), "missing.vst3"), true}, // extension is enough
		{"empty directory", t.TempDir(), false},
		{"empty string", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LooksLikeVST3(tc.path); got != tc.want {
				t.Errorf("LooksLikeVST3(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestPreflight(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := fixtureBundle(t, "gain")
	for _, path := range []string{module, bundle} {
		if err := Preflight(path); err != nil {
			t.Errorf("Preflight(%q): %v", path, err)
		}
	}
}

func TestPreflightRejects(t *testing.T) {
	t.Parallel()
	noentry := fixtureModule(t, "noentry")
	text := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(text, []byte("not a module"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad.vst3")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"noentry", noentry},
		{"text", text},
		{"empty bundle", bad},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Preflight(tc.path)
			if err == nil {
				t.Fatalf("Preflight(%q) returned no error", tc.path)
			}
			if !errors.Is(err, ErrNotVST3) {
				t.Errorf("Preflight error = %v, want ErrNotVST3", err)
			}
		})
	}
}

func TestBadFactoryPassesPreflight(t *testing.T) {
	t.Parallel()
	// The entry symbol exists, so preflight must let the module through and
	// leave the failure to the dynamic loader path.
	if err := Preflight(fixtureModule(t, "badfactory")); err != nil {
		t.Fatalf("Preflight(badfactory): %v", err)
	}
}

func TestMachineName(t *testing.T) {
	t.Parallel()
	name := machineName()
	if name == "" {
		t.Fatal("machineName returned an empty string")
	}
	if strings.Contains(name, "/") || strings.Contains(name, "\\") {
		t.Errorf("machineName = %q", name)
	}
}

func TestModulePathGlobCharacters(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := filepath.Join(t.TempDir(), "Gain[1].vst3")
	dir := filepath.Join(bundle, "Contents", machineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Other.so", "Gain[1].so"} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ModulePath(bundle)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	if filepath.Base(got) != "Gain[1].so" {
		t.Errorf("ModulePath = %q, want the module named after the bundle", got)
	}
}

func TestModulePathPrefersMachineDirectory(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := filepath.Join(t.TempDir(), "Gain.vst3")
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"other-linux", machineName() + "-linux"} {
		dir := filepath.Join(bundle, "Contents", arch)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Gain.so"), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ModulePath(bundle)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	want := filepath.Join(bundle, "Contents", machineName()+"-linux", "Gain.so")
	if got != want {
		t.Errorf("ModulePath = %q, want %q", got, want)
	}
}

func TestModulePathRejectsOtherArchitecture(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := filepath.Join(t.TempDir(), "OtherArch.vst3")
	dir := filepath.Join(bundle, "Contents", "other-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "OtherArch.so"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ModulePath(bundle); err == nil {
		t.Fatal("ModulePath accepted a bundle without the host architecture")
	}
}

func TestModulePathRejectsAmbiguousModules(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "gain")
	bundle := filepath.Join(t.TempDir(), "Ambiguous.vst3")
	dir := filepath.Join(bundle, "Contents", machineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Helper.so", "Plugin.so"} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ModulePath(bundle); err == nil {
		t.Fatal("ModulePath chose one of two unrelated .so files")
	}
}
