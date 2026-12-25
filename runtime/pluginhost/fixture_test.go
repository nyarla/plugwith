package pluginhost

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/lib/vst2"
)

type nativeFixtureSpec struct {
	description     string
	output          string
	compilerKind    string
	compilerEnv     string
	defaultCompiler string
	compileArgs     []string
	tailArgs        []string
}

type nativeFixtureResult struct {
	once sync.Once
	path string
	err  error
}

var nativeFixtures = struct {
	mu      sync.Mutex
	entries map[string]*nativeFixtureResult
}{
	entries: make(map[string]*nativeFixtureResult),
}

var sharedFixtureDir string

func TestMain(m *testing.M) {
	flag.Parse()
	dir, err := os.MkdirTemp("", "plugwith-pluginhost-fixtures-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create fixture directory: %v\n", err)
		os.Exit(1)
	}
	sharedFixtureDir = dir
	if !testing.Short() && runtime.GOOS == "linux" && testFilterEmpty() {
		prewarmNativeFixtures()
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func testFilterEmpty() bool {
	filter := flag.Lookup("test.run")
	return filter == nil || filter.Value.String() == ""
}

func tracedCLAPFixtureSpec(extraFlags ...string) nativeFixtureSpec {
	compileArgs := []string{
		"-std=c11", "-shared", "-fPIC", "-Wall", "-Wextra", "-Werror",
		"-I", filepath.Join("..", "..", "lib", "clap", "include"),
		"-DPWCLAP_THREAD_TRACE=1",
	}
	compileArgs = append(compileArgs, extraFlags...)
	return nativeFixtureSpec{
		description:     "the traced CLAP fixture",
		output:          "gain.clap",
		compilerKind:    "C",
		defaultCompiler: "cc",
		compileArgs:     compileArgs,
		tailArgs: []string{
			filepath.Join("..", "..", "lib", "clap", "testdata", "gain.c"),
			"-lm",
		},
	}
}

func tracedVST3FixtureSpec() nativeFixtureSpec {
	return nativeFixtureSpec{
		description:     "the traced VST3 fixture",
		output:          "minimal.vst3",
		compilerKind:    "C++",
		defaultCompiler: "g++",
		compileArgs: []string{
			"-std=c++17", "-shared", "-fPIC",
			"-I", filepath.Join("..", "..", "lib", "vst3", "include"),
			"-DPW_VST3_THREAD_TRACE=1",
		},
		tailArgs: []string{
			filepath.Join("..", "..", "format", "vst3", "testdata", "minimal.cpp"),
		},
	}
}

func vst2HostedFixtureSpec() nativeFixtureSpec {
	return nativeFixtureSpec{
		description:     "fixture",
		output:          "plugin" + vst2.FileExtension,
		compilerKind:    "C",
		compilerEnv:     "CC",
		defaultCompiler: "cc",
		compileArgs: []string{
			"-shared", "-fPIC",
			"-I", filepath.Join("..", "..", "lib", "vst2", "include"),
		},
		tailArgs: []string{
			filepath.Join("..", "..", "lib", "vst2", "testdata", "plugin.c"),
		},
	}
}

func vst3HostedFixtureSpec(description, output string, extraFlags ...string) nativeFixtureSpec {
	compileArgs := []string{"-std=c++17", "-shared", "-fPIC"}
	compileArgs = append(compileArgs, extraFlags...)
	compileArgs = append(compileArgs, "-I", filepath.Join("..", "..", "lib", "vst3", "include"))
	return nativeFixtureSpec{
		description:     description,
		output:          output,
		compilerKind:    "C++",
		compilerEnv:     "CXX",
		defaultCompiler: "g++",
		compileArgs:     compileArgs,
		tailArgs: []string{
			filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		},
	}
}

func vst3HostedFixture() nativeFixtureSpec {
	return vst3HostedFixtureSpec("the VST3 fixture", "gain.vst3")
}

func vst3MultiBusFixtureSpec() nativeFixtureSpec {
	return vst3HostedFixtureSpec(
		"the multi-bus VST3 fixture",
		"gain-multibus.vst3",
		"-DPW_VST3_FIXTURE_MULTI_BUS=1",
	)
}

func vst3ProgramChangeFixtureSpec() nativeFixtureSpec {
	return vst3HostedFixtureSpec(
		"the VST3 program fixture",
		"gain-programchange.vst3",
		"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1",
	)
}

func buildTracedCLAPFixture(t *testing.T, extraFlags ...string) string {
	t.Helper()
	return buildFixtureForTest(t, tracedCLAPFixtureSpec(extraFlags...))
}

func buildTracedVST3Fixture(t *testing.T) string {
	t.Helper()
	return buildFixtureForTest(t, tracedVST3FixtureSpec())
}

func buildVST2HostedFixture(t *testing.T) string {
	t.Helper()
	return buildFixtureForTest(t, vst2HostedFixtureSpec())
}

func buildVST3HostedFixture(t *testing.T) string {
	t.Helper()
	return buildFixtureForTest(t, vst3HostedFixture())
}

func buildVST3MultiBusFixture(t *testing.T) string {
	t.Helper()
	return buildFixtureForTest(t, vst3MultiBusFixtureSpec())
}

func buildVST3ProgramChangeFixture(t *testing.T) string {
	t.Helper()
	return buildFixtureForTest(t, vst3ProgramChangeFixtureSpec())
}

func buildFixtureForTest(t *testing.T, spec nativeFixtureSpec) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	compiler, err := resolveFixtureCompiler(spec)
	if err != nil {
		t.Skipf("%s compiler not available: %v", spec.compilerKind, err)
	}
	path, err := sharedFixturePath(spec, compiler)
	if err != nil {
		t.Fatalf("failed to build %s: %v", spec.description, err)
	}
	return path
}

// copyFixtureForTest copies a compiled fixture so tests that exercise library
// loading or unloading state observe an isolated module path.
func copyFixtureForTest(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), filepath.Base(src))
	copyPluginFixture(t, src, dst)
	return dst
}

func resolveFixtureCompiler(spec nativeFixtureSpec) (string, error) {
	name := spec.defaultCompiler
	if spec.compilerEnv != "" {
		if override := os.Getenv(spec.compilerEnv); override != "" {
			name = override
		}
	}
	return exec.LookPath(name)
}

func sharedFixturePath(spec nativeFixtureSpec, compiler string) (string, error) {
	key := strings.Join([]string{
		compiler,
		spec.output,
		strings.Join(spec.compileArgs, "\x00"),
		strings.Join(spec.tailArgs, "\x00"),
	}, "\x01")
	nativeFixtures.mu.Lock()
	entry := nativeFixtures.entries[key]
	if entry == nil {
		entry = &nativeFixtureResult{}
		nativeFixtures.entries[key] = entry
	}
	nativeFixtures.mu.Unlock()
	entry.once.Do(func() {
		entry.path, entry.err = compileNativeFixture(spec, compiler, key)
	})
	return entry.path, entry.err
}

func compileNativeFixture(spec nativeFixtureSpec, compiler, key string) (string, error) {
	sum := sha256.Sum256([]byte(key))
	dir := filepath.Join(sharedFixtureDir, hex.EncodeToString(sum[:12]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create fixture directory: %w", err)
	}
	out := filepath.Join(dir, spec.output)
	args := make([]string, 0, len(spec.compileArgs)+2+len(spec.tailArgs))
	args = append(args, spec.compileArgs...)
	args = append(args, "-o", out)
	args = append(args, spec.tailArgs...)
	cmd := exec.Command(compiler, args...)
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w\n%s", err, output)
	}
	return out, nil
}

func prewarmNativeFixtures() {
	specs := []nativeFixtureSpec{
		vst2HostedFixtureSpec(),
		tracedCLAPFixtureSpec(),
		tracedCLAPFixtureSpec("-DPWCLAP_ENTRY_TRACE=1"),
		tracedCLAPFixtureSpec("-DPWCLAP_GUI_CLOSED_ON_SHOW=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=0"),
		tracedCLAPFixtureSpec("-DPWCLAP_GUI_CLOSED_ON_SHOW=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=1"),
		tracedCLAPFixtureSpec("-DPWCLAP_GUI_SHOW_FAIL=1"),
		tracedCLAPFixtureSpec("-DPWCLAP_GUI_SHOW_FAIL_TIMES=1"),
		tracedCLAPFixtureSpec("-DPWCLAP_GUI_CLOSED_ON_HIDE=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=1"),
		tracedCLAPFixtureSpec("-DPWCLAP_NO_GUI=1"),
		tracedVST3FixtureSpec(),
		vst3HostedFixture(),
		vst3MultiBusFixtureSpec(),
		vst3ProgramChangeFixtureSpec(),
	}
	var wg sync.WaitGroup
	for _, spec := range specs {
		spec := spec
		wg.Add(1)
		go func() {
			defer wg.Done()
			compiler, err := resolveFixtureCompiler(spec)
			if err != nil {
				return
			}
			_, _ = sharedFixturePath(spec, compiler)
		}()
	}
	wg.Wait()
}
