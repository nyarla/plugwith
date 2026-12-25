package wrapperfixture

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrebuiltUsesRegularFileFromEnvironment(t *testing.T) {
	for _, envVar := range []string{VST2Env, VST3Env} {
		path := filepath.Join(t.TempDir(), filepath.Base(envVar)+".so")
		if err := os.WriteFile(path, []byte("wrapper"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv(envVar, path)
		got, ok := prebuilt(envVar)
		if !ok {
			t.Fatalf("%s: existing file was not accepted", envVar)
		}
		if got != path {
			t.Errorf("%s: prebuilt path = %q, want %q", envVar, got, path)
		}
	}
}

func TestPrebuiltIgnoresMissingPathAndDirectory(t *testing.T) {
	for _, envVar := range []string{VST2Env, VST3Env} {
		dir := t.TempDir()
		t.Setenv(envVar, filepath.Join(dir, "missing.so"))
		if got, ok := prebuilt(envVar); ok {
			t.Errorf("%s: missing path was accepted: %q", envVar, got)
		}
		t.Setenv(envVar, dir)
		if got, ok := prebuilt(envVar); ok {
			t.Errorf("%s: directory was accepted: %q", envVar, got)
		}
	}
}

func TestCleanupRemovesSharedDirectoryAndBuildCache(t *testing.T) {
	dir, err := os.MkdirTemp("", "wrapperfixture-cleanup-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	mu.Lock()
	sharedDir = dir
	builds["stale"] = &buildResult{path: "stale.so"}
	mu.Unlock()

	Cleanup()

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("shared directory still exists: stat error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if sharedDir != "" {
		t.Errorf("sharedDir = %q after Cleanup, want empty", sharedDir)
	}
	if len(builds) != 0 {
		t.Errorf("build cache has %d entries after Cleanup, want 0", len(builds))
	}
}

func TestCopyUsesSearchDirectoryAndPreservesContents(t *testing.T) {
	src := filepath.Join(t.TempDir(), "plugwith-vst2.so")
	content := []byte("shared wrapper bytes")
	if err := os.WriteFile(src, content, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	dst, err := Copy(src, dir)
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if filepath.Dir(dst) != dir || filepath.Base(dst) != filepath.Base(src) {
		t.Fatalf("copied path = %q, want %s inside %s", dst, filepath.Base(src), dir)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Errorf("copied contents = %q, want %q", got, content)
	}
}
