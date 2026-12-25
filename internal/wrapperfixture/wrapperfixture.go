// Package wrapperfixture builds the c-shared VST2 and VST3 test wrappers
// once per test process and resolves prebuilt wrappers supplied through the
// environment.
package wrapperfixture

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

// Environment variables that point to prebuilt c-shared wrapper libraries.
// CI can build each wrapper once and pass its path to the test packages.
const (
	VST2Env = "PLUGWITH_TEST_VST2_WRAPPER"
	VST3Env = "PLUGWITH_TEST_VST3_WRAPPER"
)

// ErrGoToolUnavailable reports that the go command needed to build a wrapper
// is not available.
var ErrGoToolUnavailable = errors.New("go tool not available")

type spec struct {
	envVar string
	output string
	target string
}

var (
	vst2Spec = spec{
		envVar: VST2Env,
		output: "plugwith-vst2.so",
		target: filepath.Join("cmd", "plugwith-vst2"),
	}
	vst3Spec = spec{
		envVar: VST3Env,
		output: "plugwith-vst3.so",
		target: filepath.Join("cmd", "plugwith-vst3"),
	}

	mu        sync.Mutex
	sharedDir string
	builds    = make(map[string]*buildResult)
)

type buildResult struct {
	once sync.Once
	path string
	err  error
}

// BuildVST2 returns the path to the VST2 wrapper shared library, reusing the
// prebuilt library named by PLUGWITH_TEST_VST2_WRAPPER when it exists and
// otherwise building it once for the current test process.
func BuildVST2() (string, error) {
	return build(vst2Spec)
}

// BuildVST3 returns the path to the VST3 wrapper shared library, reusing the
// prebuilt library named by PLUGWITH_TEST_VST3_WRAPPER when it exists and
// otherwise building it once for the current test process.
func BuildVST3() (string, error) {
	return build(vst3Spec)
}

// Copy copies src into dir and returns the copied path. Callers use it to
// give each test an isolated wrapper path for sidecar files and library state.
func Copy(src, dir string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("read wrapper %s: %w", src, err)
	}
	dst := filepath.Join(dir, filepath.Base(src))
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		return "", fmt.Errorf("copy wrapper to %s: %w", dst, err)
	}
	return dst, nil
}

// Cleanup removes the shared build directory created by BuildVST2 or BuildVST3
// and clears the per-process build cache.
func Cleanup() {
	mu.Lock()
	dir := sharedDir
	sharedDir = ""
	builds = make(map[string]*buildResult)
	mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func build(s spec) (string, error) {
	if path, ok := prebuilt(s.envVar); ok {
		return path, nil
	}
	mu.Lock()
	entry := builds[s.output]
	if entry == nil {
		entry = &buildResult{}
		builds[s.output] = entry
	}
	mu.Unlock()
	entry.once.Do(func() {
		entry.path, entry.err = compile(s)
	})
	return entry.path, entry.err
}

func prebuilt(envVar string) (string, bool) {
	raw := os.Getenv(envVar)
	if raw == "" {
		return "", false
	}
	path, err := filepath.Abs(raw)
	if err != nil {
		path = filepath.Clean(raw)
	}
	// A configured regular file is trusted as the prebuilt wrapper. Missing
	// paths and non-regular files fall back to building locally so an absent
	// CI artifact does not fail the test.
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return path, true
}

func compile(s spec) (string, error) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrGoToolUnavailable, err)
	}
	root, err := repoRoot()
	if err != nil {
		return "", err
	}
	dir, err := fixtureDir()
	if err != nil {
		return "", err
	}
	out := filepath.Join(dir, s.output)
	cmd := exec.Command(goTool, "build", "-buildmode=c-shared", "-o", out,
		filepath.Join(root, s.target))
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("c-shared build: %w\n%s", err, output)
	}
	return out, nil
}

func fixtureDir() (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if sharedDir != "" {
		return sharedDir, nil
	}
	dir, err := os.MkdirTemp("", "plugwith-wrapper-fixtures-")
	if err != nil {
		return "", fmt.Errorf("create wrapper fixture directory: %w", err)
	}
	sharedDir = dir
	return dir, nil
}

func repoRoot() (string, error) {
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if isRepoRoot(root) {
			return root, nil
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("locate repository root: %w", err)
	}
	for {
		if isRepoRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", errors.New("cannot locate repository root for wrapper fixtures")
}

func isRepoRoot(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "cmd", "plugwith-vst2", "main.go")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "cmd", "plugwith-vst3", "main.go")); err != nil {
		return false
	}
	return true
}
