package vst2

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPreflightAcceptsVST2Fixture(t *testing.T) {
	t.Parallel()
	path := buildFixture(t)
	if err := Preflight(path); err != nil {
		t.Fatalf("Preflight(%q): %v", path, err)
	}
}

func TestPreflightRejectsMissingFile(t *testing.T) {
	t.Parallel()
	err := Preflight(filepath.Join(t.TempDir(), "missing.so"))
	if err == nil {
		t.Fatal("Preflight accepted a missing file")
	}
	if !os.IsNotExist(err) {
		t.Fatalf("Preflight error = %v, want a not-exist error", err)
	}
}

func TestPreflightRejectsDirectoryOnLinux(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("directory handling is Linux-specific")
	}
	err := Preflight(t.TempDir())
	if err == nil {
		t.Fatal("Preflight accepted a directory")
	}
	if !strings.Contains(err.Error(), "directory") {
		t.Fatalf("Preflight error = %v, want a directory error", err)
	}
}

func TestPreflightRejectsInvalidELF(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "not-a-plugin.so")
	if err := os.WriteFile(path, []byte("not an ELF file"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Preflight(path)
	if err == nil {
		t.Fatal("Preflight accepted a non-ELF file")
	}
	if !strings.Contains(err.Error(), "not a VST2 plugin") {
		t.Fatalf("Preflight error = %v, want an ELF error", err)
	}
}

func TestPreflightRejectsSharedLibraryWithoutEntryPoint(t *testing.T) {
	t.Parallel()
	path := buildSharedLibrary(t, "noentry.c")
	err := Preflight(path)
	if err == nil {
		t.Fatal("Preflight accepted a library without VSTPluginMain")
	}
	if !strings.Contains(err.Error(), pluginEntryPoint) {
		t.Fatalf("Preflight error = %v, want a missing %s error", err, pluginEntryPoint)
	}
}

func TestPreflightAcceptsSharedLibraryWithNullMain(t *testing.T) {
	t.Parallel()
	path := buildSharedLibrary(t, "nullmain.c")
	if err := Preflight(path); err != nil {
		t.Fatalf("Preflight(%q): %v", path, err)
	}
}

func TestPlatformSupported(t *testing.T) {
	t.Parallel()
	if !platformSupported("linux") {
		t.Error("platformSupported(linux) = false")
	}
	for _, goos := range []string{"darwin", "windows", "freebsd"} {
		if platformSupported(goos) {
			t.Errorf("platformSupported(%s) = true, want false", goos)
		}
	}
}
