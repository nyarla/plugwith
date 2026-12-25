package vst3

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModulePathResolvesBundle(t *testing.T) {
	t.Parallel()
	bundle := buildBundle(t, buildModule(t))
	module, err := ModulePath(bundle)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	if !filepath.IsAbs(module) {
		t.Errorf("ModulePath returned a relative path: %q", module)
	}
	want := filepath.Join(bundle, "Contents", machineName()+"-linux", "Gain.so")
	if module != want {
		t.Errorf("ModulePath = %q, want %q", module, want)
	}
}

func TestModulePathReturnsAbsoluteModule(t *testing.T) {
	t.Parallel()
	module := fixtureModule(t, "minimal")
	workDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(workDir, module)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := ModulePath(relative)
	if err != nil {
		t.Fatalf("ModulePath(%q): %v", relative, err)
	}
	if !filepath.IsAbs(resolved) {
		t.Errorf("ModulePath returned a relative path: %q", resolved)
	}
	if filepath.Base(resolved) != filepath.Base(module) {
		t.Errorf("ModulePath = %q, want base %q", resolved, filepath.Base(module))
	}
}

func TestModulePathRejectsMissingPath(t *testing.T) {
	t.Parallel()
	if _, err := ModulePath(""); err == nil {
		t.Error("ModulePath accepted an empty path")
	}
	if _, err := ModulePath(filepath.Join(t.TempDir(), "missing.vst3")); err == nil {
		t.Error("ModulePath accepted a missing path")
	}
	dir := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ModulePath(dir); err == nil {
		t.Error("ModulePath accepted a directory without Contents")
	}
}

func TestModulePathPrefersBundleName(t *testing.T) {
	t.Parallel()
	bundle := filepath.Join(t.TempDir(), "Foo.vst3")
	dir := filepath.Join(bundle, "Contents", machineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A.so", "Foo.so", "Z.so"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("module"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	module, err := ModulePath(bundle)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	if filepath.Base(module) != "Foo.so" {
		t.Errorf("ModulePath chose %q, want Foo.so", filepath.Base(module))
	}
}

func TestModulePathPrefersCurrentArchitecture(t *testing.T) {
	t.Parallel()
	bundle := filepath.Join(t.TempDir(), "Foo.vst3")
	preferred := filepath.Join(bundle, "Contents", machineName()+"-linux")
	foreign := filepath.Join(bundle, "Contents", "other-linux")
	for _, dir := range []string{preferred, foreign} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Foo.so"), []byte("module"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	module, err := ModulePath(bundle)
	if err != nil {
		t.Fatalf("ModulePath: %v", err)
	}
	if filepath.Dir(module) != preferred {
		t.Errorf("ModulePath chose %q, want a module in %q", module, preferred)
	}
}

func TestLooksLikeVST3(t *testing.T) {
	t.Parallel()
	text := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(text, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(t.TempDir(), "Empty.vst3")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	plainDir := filepath.Join(t.TempDir(), "plain")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		path string
		want bool
	}{
		{"bundle", buildBundle(t, buildModule(t)), true},
		{"module", fixtureModule(t, "minimal"), true},
		{"text", text, false},
		{"empty bundle", empty, true},
		{"plain directory", plainDir, false},
		{"missing", filepath.Join(t.TempDir(), "missing.vst3"), true},
		{"missing module", filepath.Join(t.TempDir(), "missing.so"), false},
		{"no entry point", fixtureModule(t, "noentry"), false},
	} {
		if got := LooksLikeVST3(tc.path); got != tc.want {
			t.Errorf("%s: LooksLikeVST3(%q) = %v, want %v", tc.name, tc.path, got, tc.want)
		}
	}
}

func TestPreflightAcceptsBundleAndModule(t *testing.T) {
	t.Parallel()
	bundle := buildBundle(t, buildModule(t))
	if err := Preflight(bundle); err != nil {
		t.Errorf("Preflight(bundle): %v", err)
	}
	module := fixtureModule(t, "minimal")
	if err := Preflight(module); err != nil {
		t.Errorf("Preflight(module): %v", err)
	}
}

func TestPreflightErrorsMentionTheReason(t *testing.T) {
	t.Parallel()
	text := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(text, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Preflight(text)
	if err == nil {
		t.Fatal("Preflight accepted a text file")
	}
	if !strings.Contains(err.Error(), "ELF") && !strings.Contains(err.Error(), "entry point") {
		t.Errorf("Preflight error does not explain the failure: %v", err)
	}
}
