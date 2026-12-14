package clap

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPreflightValidFixture(t *testing.T) {
	path := fixtureModule(t, "gain")
	if err := Preflight(path); err != nil {
		t.Fatalf("Preflight: %v", err)
	}
	if !LooksLikeCLAP(path) {
		t.Fatal("LooksLikeCLAP rejected a valid fixture")
	}
}

func TestPreflightMissingFile(t *testing.T) {
	if err := Preflight(filepath.Join(t.TempDir(), "missing.clap")); err == nil {
		t.Fatal("Preflight accepted a missing file")
	}
}

func TestPreflightDirectory(t *testing.T) {
	err := Preflight(t.TempDir())
	if err == nil {
		t.Fatal("Preflight accepted a directory")
	}
	if !errors.Is(err, ErrNotCLAP) {
		t.Fatalf("error = %v, want ErrNotCLAP", err)
	}
}

func TestPreflightNonELF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.clap")
	if err := os.WriteFile(path, []byte("not an ELF file"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Preflight(path)
	if err == nil {
		t.Fatal("Preflight accepted a non-ELF file")
	}
	if !errors.Is(err, ErrNotCLAP) {
		t.Fatalf("error = %v, want ErrNotCLAP", err)
	}
}

func TestPreflightMissingEntrySymbol(t *testing.T) {
	path := fixtureModule(t, "noentry")
	err := Preflight(path)
	if err == nil {
		t.Fatal("Preflight accepted a library without clap_entry")
	}
	if !errors.Is(err, ErrNotCLAP) {
		t.Fatalf("error = %v, want ErrNotCLAP", err)
	}
	if LooksLikeCLAP(path) {
		t.Fatal("LooksLikeCLAP accepted a library without clap_entry")
	}
}

func TestPreflightEmptyPath(t *testing.T) {
	err := Preflight("")
	if err == nil || !errors.Is(err, ErrNotCLAP) {
		t.Fatalf("error = %v, want ErrNotCLAP", err)
	}
}

func TestPlatformSupported(t *testing.T) {
	if !platformSupported("linux") {
		t.Error("platformSupported(linux) = false")
	}
	for _, goos := range []string{"darwin", "windows", "freebsd"} {
		if platformSupported(goos) {
			t.Errorf("platformSupported(%s) = true, want false", goos)
		}
	}
}
