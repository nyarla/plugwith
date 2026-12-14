package vst3

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// The tests use native VST3 modules instead of mocks so that the adapter is
// exercised through the same lib/vst3 loader and C++ bridge that production
// uses. TestMain builds every fixture once; individual tests copy them into
// the bundle layout they need.
var (
	fixtureDir  string
	fixtureErr  error
	fixtureSkip string
)

type fixtureSpec struct {
	name    string
	source  string
	include string
	flags   []string
}

// The rich multi-class and controller variants reuse lib/vst3's fixture so the
// adapter and the library are exercised against the same plugin.
var fixtureSpecs = []fixtureSpec{
	{
		name:    "minimal",
		source:  filepath.Join("testdata", "minimal.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
	},
	{
		name:    "multi",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags:   []string{"-DPW_VST3_MULTI_CLASS=1"},
	},
	{
		name:    "multi-fail",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags: []string{
			"-DPW_VST3_MULTI_CLASS=1",
			"-DPW_VST3_FIXTURE_FAIL_SECOND_CLASS=1",
		},
	},
	{
		name:    "nox11",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
	},
	{
		name:    "floatonly",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags:   []string{"-DPW_VST3_FIXTURE_FLOAT_ONLY=1"},
	},
	{
		name:    "multibus",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags:   []string{"-DPW_VST3_FIXTURE_MULTI_BUS=1"},
	},
	{
		name:    "nocontroller",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags:   []string{"-DPW_VST3_FIXTURE_NO_CONTROLLER=1"},
	},
	{
		name:    "controlleronly",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "controlleronly.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
	},
	{
		name:    "programchange",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags:   []string{"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1"},
	},
	{
		name:    "emptyprogram",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "gain.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
		flags: []string{
			"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1",
			"-DPW_VST3_FIXTURE_EMPTY_PROGRAM_LIST=1",
		},
	},
	{
		name:    "noentry",
		source:  filepath.Join("..", "..", "lib", "vst3", "testdata", "noentry.cpp"),
		include: filepath.Join("..", "..", "lib", "vst3", "include"),
	},
}

func TestMain(m *testing.M) {
	// testing already parsed the flags it knows; call Parse so that custom
	// flags registered by other test files are accepted as well.
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		cxx := os.Getenv("CXX")
		if cxx == "" {
			cxx = "g++"
		}
		cxxPath, err := exec.LookPath(cxx)
		if err != nil {
			fixtureSkip = "C++ compiler not available: " + err.Error()
			return m.Run()
		}
		dir, err := os.MkdirTemp("", "plugwith-format-vst3-fixtures-")
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		defer os.RemoveAll(dir)
		fixtureDir = dir

		for _, spec := range fixtureSpecs {
			args := []string{
				"-std=c++17", "-shared", "-fPIC", "-O0",
				"-I", spec.include,
				"-o", filepath.Join(dir, spec.name+".so"),
			}
			args = append(args, spec.flags...)
			args = append(args, spec.source)
			cmd := exec.Command(cxxPath, args...)
			if output, buildErr := cmd.CombinedOutput(); buildErr != nil {
				fixtureErr = fmt.Errorf("build %s: %w\n%s", spec.name, buildErr, output)
				return m.Run()
			}
		}
		return m.Run()
	}()
	os.Exit(code)
}

// requireFixture skips tests that need a native module when the environment
// cannot provide one.
func requireFixture(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native VST3 fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native VST3 fixture is not available on %s", runtime.GOOS)
	}
	if fixtureSkip != "" {
		t.Skip(fixtureSkip)
	}
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if fixtureDir == "" {
		t.Fatal("VST3 fixture directory was not prepared")
	}
}

// fixtureModule returns the path of a compiled fixture module.
func fixtureModule(t *testing.T, name string) string {
	t.Helper()
	requireFixture(t)
	return filepath.Join(fixtureDir, name+".so")
}

// buildModule is kept as the name the older tests use for the minimal
// fixture.
func buildModule(t *testing.T) string {
	t.Helper()
	return fixtureModule(t, "minimal")
}

// buildBundle copies a fixture module into the Linux VST3 bundle layout and
// gives it a name that does not depend on the fixture variant.
func buildBundle(t *testing.T, module string) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "Gain.vst3")
	dir := filepath.Join(bundle, "Contents", machineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Gain.so"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	return bundle
}

// fixtureMachineName returns the VST3 bundle architecture directory name for
// the current platform. It mirrors lib/vst3's unexported helper.
func machineName() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i386"
	case "arm":
		return "armv7l"
	default:
		return runtime.GOARCH
	}
}
