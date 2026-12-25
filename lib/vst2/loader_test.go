package vst2

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unsafe"
)

func TestOpenFixture(t *testing.T) {
	t.Parallel()
	path := fixture(t, testFixtures.plugin)
	v, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer v.Close()

	if got := v.Path(); got != path {
		t.Fatalf("Path = %q, want %q", got, path)
	}
	if got := v.Name; got != "plugin" {
		t.Fatalf("Name = %q, want plugin", got)
	}
	if v.main == nil {
		t.Fatal("main entry point is nil")
	}
	if v.handle == nil {
		t.Fatal("library handle is nil")
	}
}

func TestOpenRelativePath(t *testing.T) {
	t.Parallel()
	path := fixture(t, testFixtures.plugin)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(wd, path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Open(rel)
	if err != nil {
		t.Fatalf("Open(%q): %v", rel, err)
	}
	defer v.Close()
	if got, want := v.Path(), path; got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
}

func TestOpenMissingFile(t *testing.T) {
	t.Parallel()
	_, err := Open(filepath.Join(t.TempDir(), "missing"+FileExtension))
	if err == nil {
		t.Fatal("Open returned no error")
	}
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("error type = %T, want *LoadError", err)
	}
	if loadErr.Op != "stat" {
		t.Fatalf("Op = %q, want stat", loadErr.Op)
	}
	if !strings.Contains(err.Error(), "missing"+FileExtension) {
		t.Fatalf("error %q does not mention the path", err)
	}
}

func TestOpenDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, err := Open(dir)
	if err == nil {
		t.Fatal("Open returned no error for a directory")
	}
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("error type = %T, want *LoadError", err)
	}
	if loadErr.Op != "dlopen" || !strings.Contains(loadErr.Message, "directory") {
		t.Fatalf("LoadError = %+v", loadErr)
	}
}

func TestOpenNotSharedLibrary(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "plain"+FileExtension)
	if err := os.WriteFile(path, []byte("not a shared library"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Open(path)
	if err == nil {
		t.Fatal("Open returned no error")
	}
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("error type = %T, want *LoadError", err)
	}
	if loadErr.Op != "dlopen" {
		t.Fatalf("Op = %q, want dlopen", loadErr.Op)
	}
}

func TestOpenMissingEntryPoint(t *testing.T) {
	t.Parallel()
	path := fixture(t, testFixtures.noentry)
	_, err := Open(path)
	if err == nil {
		t.Fatal("Open returned no error")
	}
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("error type = %T, want *LoadError", err)
	}
	if loadErr.Op != "dlsym" {
		t.Fatalf("Op = %q, want dlsym", loadErr.Op)
	}
	if !strings.Contains(loadErr.Message, "undefined symbol") && !strings.Contains(loadErr.Message, "VSTPluginMain") {
		t.Fatalf("unexpected dlsym error: %q", loadErr.Message)
	}
}

func TestOpenEntryPointReturnsNull(t *testing.T) {
	v, err := Open(fixture(t, testFixtures.nullmain))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer v.Close()
	if p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 }); p != nil {
		p.Close()
		t.Fatal("Plugin returned non-nil for a null AEffect")
	}
	if got := callbackCount(); got != 0 {
		t.Fatalf("callback entries after failed instantiation = %d, want 0", got)
	}
}

func TestVSTCloseIsIdempotent(t *testing.T) {
	t.Parallel()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if v.main != nil || v.handle != nil {
		t.Fatal("Close left the library handle open")
	}
	if p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 }); p != nil {
		p.Close()
		t.Fatal("Plugin succeeded after VST.Close")
	}
}

func TestVSTCloseRefusesWhilePluginIsOpen(t *testing.T) {
	t.Parallel()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 })
	if p == nil {
		t.Fatal("Plugin returned nil")
	}
	if err := v.Close(); !errors.Is(err, ErrPluginsOpen) {
		t.Fatalf("Close with an open plugin = %v, want ErrPluginsOpen", err)
	}
	if v.handle == nil || v.closed {
		t.Fatal("Close unloaded the library while a plugin instance was open")
	}
	if got := p.NumParams(); got != 2 {
		t.Fatalf("NumParams after refused Close = %d, want 2", got)
	}
	p.Close()
	if err := v.Close(); err != nil {
		t.Fatalf("Close after plugin Close: %v", err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("repeated Close after plugin Close: %v", err)
	}
}

func TestVSTPluginAndCloseConcurrently(t *testing.T) {
	t.Parallel()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	callback := func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 }

	const goroutines = 8
	const iterations = 25
	var wg sync.WaitGroup
	stop := make(chan struct{})
	closerDone := make(chan struct{})
	go func() {
		defer close(closerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			err := v.Close()
			if err != nil && !errors.Is(err, ErrPluginsOpen) {
				t.Errorf("concurrent Close: %v", err)
				return
			}
			runtime.Gosched()
		}
	}()
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				p := v.Plugin(callback)
				if p == nil {
					return
				}
				p.Start()
				p.Close()
			}
		}()
	}
	wg.Wait()
	close(stop)
	<-closerDone
	if err := v.Close(); err != nil {
		t.Fatalf("final Close: %v", err)
	}
}

func TestScanPathsReturnsCopy(t *testing.T) {
	t.Parallel()
	first := ScanPaths()
	if len(first) == 0 {
		t.Fatal("ScanPaths returned no paths")
	}
	original := first[0]
	first[0] = "changed-by-test"
	second := ScanPaths()
	if len(second) == 0 {
		t.Fatal("second ScanPaths returned no paths")
	}
	if second[0] == "changed-by-test" {
		t.Fatal("ScanPaths exposed its internal slice")
	}
	if second[0] != original {
		t.Fatalf("ScanPaths changed from %q to %q", original, second[0])
	}
}

func TestOpenWithKeepLoaded(t *testing.T) {
	t.Parallel()
	v, err := OpenWithOptions(fixture(t, testFixtures.plugin), OpenOptions{KeepLoaded: true})
	if err != nil {
		t.Fatalf("OpenWithOptions: %v", err)
	}
	if !v.keepLoaded {
		t.Fatal("KeepLoaded was not recorded")
	}
	if err := v.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := v.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if v.handle != nil || v.main != nil {
		t.Fatal("Close left the entry point available after closing")
	}
	if p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 }); p != nil {
		p.Close()
		t.Fatal("Plugin succeeded after VST.Close with KeepLoaded")
	}
}

func TestOpenRepeatedFailuresKeepLoaderUsable(t *testing.T) {
	t.Parallel()
	plain := filepath.Join(t.TempDir(), "plain"+FileExtension)
	if err := os.WriteFile(plain, []byte("not a shared library"), 0o644); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing"+FileExtension)
	directory := t.TempDir()
	noEntry := fixture(t, testFixtures.noentry)
	valid := fixture(t, testFixtures.plugin)

	failures := []struct {
		path string
		op   string
	}{
		{missing, "stat"},
		{directory, "dlopen"},
		{plain, "dlopen"},
		{noEntry, "dlsym"},
	}
	for round := 0; round < 25; round++ {
		for _, failure := range failures {
			_, err := Open(failure.path)
			if err == nil {
				t.Fatalf("round %d: Open(%q) succeeded", round, failure.path)
			}
			var loadErr *LoadError
			if !errors.As(err, &loadErr) {
				t.Fatalf("round %d: Open(%q) error type = %T, want *LoadError", round, failure.path, err)
			}
			if loadErr.Op != failure.op {
				t.Fatalf("round %d: Open(%q) op = %q, want %q", round, failure.path, loadErr.Op, failure.op)
			}
		}
		v, err := Open(valid)
		if err != nil {
			t.Fatalf("round %d: Open(valid) after failures: %v", round, err)
		}
		if err := v.Close(); err != nil {
			t.Fatalf("round %d: Close(valid): %v", round, err)
		}
	}
}

func TestOpenEmptyPathFails(t *testing.T) {
	t.Parallel()
	_, err := Open("")
	if err == nil {
		t.Fatal("Open(\"\") succeeded")
	}
	var loadErr *LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("Open(\"\") error type = %T, want *LoadError", err)
	}
}
