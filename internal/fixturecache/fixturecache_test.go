package fixturecache

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestBuildRejectsInvalidSpec(t *testing.T) {
	cases := []Spec{
		{},
		{Name: "..", Compiler: "cc", Sources: []string{"x.c"}},
		{Name: "out.so", Compiler: "cc"},
		{Name: "out.so", Sources: []string{"x.c"}},
	}
	for index, spec := range cases {
		if _, err := Build(spec); err == nil {
			t.Errorf("case %d: Build(%+v) succeeded, want error", index, spec)
		}
	}
}

func TestBuildReusesCacheAndInvalidates(t *testing.T) {
	requireCompiler(t)
	realCC, err := Compiler("CC", "cc")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	t.Setenv(EnvDir, cacheDir)
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(work, "fixture.c")
	headerDir := filepath.Join(work, "include")
	if err := os.MkdirAll(headerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	header := filepath.Join(headerDir, "fixture.h")
	writeTestFile(t, source, "#include \"fixture.h\"\nint fixture_value(void) { return FIXTURE_VALUE; }\n")
	writeTestFile(t, header, "#define FIXTURE_VALUE 1\n")

	logPath := filepath.Join(base, "compiler.log")
	versionPath := filepath.Join(base, "version.txt")
	writeTestFile(t, versionPath, "fake-cc 1\n")
	compiler := writeCompilerWrapper(t, base, "cc-wrapper", realCC, logPath, versionPath)
	secondCompiler := writeCompilerWrapper(t, base, "cc-wrapper-2", realCC, logPath, versionPath)

	spec := Spec{
		Name:     "fixture.so",
		Compiler: compiler,
		Flags:    []string{"-shared", "-fPIC", "-O0"},
		Includes: []string{headerDir},
		Sources:  []string{source},
	}
	first := buildFixture(t, spec)
	if !strings.HasPrefix(first, cacheDir+string(os.PathSeparator)) {
		t.Fatalf("fixture path = %q, want it under %q", first, cacheDir)
	}
	if got := compileCount(t, logPath); got != 1 {
		t.Fatalf("compile count after first build = %d, want 1", got)
	}
	again := buildFixture(t, spec)
	if again != first {
		t.Fatalf("second build path = %q, want cached %q", again, first)
	}
	if got := compileCount(t, logPath); got != 1 {
		t.Fatalf("compile count after cache hit = %d, want 1", got)
	}

	writeTestFile(t, source, "#include \"fixture.h\"\nint fixture_value(void) { return FIXTURE_VALUE + 1; }\n")
	sourceChanged := buildFixture(t, spec)
	if sourceChanged == first {
		t.Fatal("source change reused the stale cache entry")
	}
	if got := compileCount(t, logPath); got != 2 {
		t.Fatalf("compile count after source change = %d, want 2", got)
	}

	writeTestFile(t, header, "#define FIXTURE_VALUE 2\n")
	headerChanged := buildFixture(t, spec)
	if headerChanged == first || headerChanged == sourceChanged {
		t.Fatal("header change reused a stale cache entry")
	}
	if got := compileCount(t, logPath); got != 3 {
		t.Fatalf("compile count after header change = %d, want 3", got)
	}

	flagsSpec := spec
	flagsSpec.Flags = []string{"-shared", "-fPIC", "-O1"}
	flagsChanged := buildFixture(t, flagsSpec)
	if flagsChanged == first || flagsChanged == sourceChanged || flagsChanged == headerChanged {
		t.Fatal("flag change reused a stale cache entry")
	}
	if got := compileCount(t, logPath); got != 4 {
		t.Fatalf("compile count after flag change = %d, want 4", got)
	}

	compilerSpec := spec
	compilerSpec.Compiler = secondCompiler
	compilerChanged := buildFixture(t, compilerSpec)
	if compilerChanged == first || compilerChanged == sourceChanged || compilerChanged == headerChanged || compilerChanged == flagsChanged {
		t.Fatal("compiler path change reused a stale cache entry")
	}
	if got := compileCount(t, logPath); got != 5 {
		t.Fatalf("compile count after compiler path change = %d, want 5", got)
	}

	writeTestFile(t, versionPath, "fake-cc 2\n")
	compilerVersions.Delete(compiler)
	versionChanged := buildFixture(t, spec)
	if versionChanged == first || versionChanged == sourceChanged || versionChanged == headerChanged || versionChanged == flagsChanged || versionChanged == compilerChanged {
		t.Fatal("compiler version change reused a stale cache entry")
	}
	if got := compileCount(t, logPath); got != 6 {
		t.Fatalf("compile count after compiler version change = %d, want 6", got)
	}
}

func TestBuildConcurrentProcessesShareEntry(t *testing.T) {
	requireCompiler(t)
	realCC, err := Compiler("CC", "cc")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	cacheDir := filepath.Join(base, "cache")
	t.Setenv(EnvDir, cacheDir)
	source := filepath.Join(base, "fixture.c")
	writeTestFile(t, source, "int fixture_value(void) { return 1; }\n")
	logPath := filepath.Join(base, "compiler.log")
	versionPath := filepath.Join(base, "version.txt")
	writeTestFile(t, versionPath, "fake-cc 1\n")
	compiler := writeCompilerWrapper(t, base, "cc-wrapper", realCC, logPath, versionPath)
	spec := Spec{
		Name:     "concurrent.so",
		Compiler: compiler,
		Flags:    []string{"-shared", "-fPIC", "-O0"},
		Sources:  []string{source},
	}

	const workers = 4
	paths := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for index := 0; index < workers; index++ {
		index := index
		wg.Add(1)
		go func() {
			defer wg.Done()
			paths[index], errs[index] = Build(spec)
		}()
	}
	wg.Wait()
	for index, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: %v", index, err)
		}
		if paths[index] != paths[0] {
			t.Fatalf("worker %d path = %q, want %q", index, paths[index], paths[0])
		}
	}
	if got := compileCount(t, logPath); got != 1 {
		t.Fatalf("concurrent compile count = %d, want 1", got)
	}
}

func TestBuildFallsBackToTemporaryDirectory(t *testing.T) {
	requireCompiler(t)
	t.Setenv(EnvDir, "")
	realCC, err := Compiler("CC", "cc")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	source := filepath.Join(base, "fallback.c")
	writeTestFile(t, source, "int fixture_value(void) { return 1; }\n")
	path, err := Build(Spec{
		Name:     "fallback-" + filepath.Base(base) + ".so",
		Compiler: realCC,
		Flags:    []string{"-shared", "-fPIC", "-O0"},
		Sources:  []string{source},
	})
	if err != nil {
		t.Fatal(err)
	}
	tempDir, err := filepath.Abs(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(tempDir, path)
	if err != nil {
		t.Fatal(err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		t.Fatalf("fallback fixture path = %q, want it under %q", path, tempDir)
	}
}

func TestBuildResolvesRelativeCacheDirectoryFromRepoRoot(t *testing.T) {
	requireCompiler(t)
	realCC, err := Compiler("CC", "cc")
	if err != nil {
		t.Fatal(err)
	}
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	cacheDir := filepath.Join(base, "relative-cache")
	relCache, err := filepath.Rel(root, cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvDir, relCache)
	source := filepath.Join(base, "relative.c")
	writeTestFile(t, source, "int fixture_value(void) { return 1; }\n")
	path, err := Build(Spec{
		Name:     "relative.so",
		Compiler: realCC,
		Flags:    []string{"-shared", "-fPIC", "-O0"},
		Sources:  []string{source},
	})
	if err != nil {
		t.Fatal(err)
	}
	relPath, err := filepath.Rel(cacheDir, path)
	if err != nil {
		t.Fatal(err)
	}
	if relPath == ".." || strings.HasPrefix(relPath, ".."+string(os.PathSeparator)) {
		t.Fatalf("fixture path = %q, want it under %q", path, cacheDir)
	}
}

func requireCompiler(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native fixture cache test in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	if _, err := Compiler("CC", "cc"); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func writeCompilerWrapper(t *testing.T, dir, name, realCC, logPath, versionPath string) string {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = "--version" ]; then
  cat %s
  exit 0
fi
printf '%%s\n' "$*" >> %s
exec %s "$@"
`, shellQuote(versionPath), shellQuote(logPath), shellQuote(realCC))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write compiler wrapper: %v", err)
	}
	return path
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func buildFixture(t *testing.T, spec Spec) string {
	t.Helper()
	path, err := Build(spec)
	if err != nil {
		t.Fatalf("Build(%s): %v", spec.Name, err)
	}
	return path
}

func compileCount(t *testing.T, logPath string) int {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read compiler log: %v", err)
	}
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}
