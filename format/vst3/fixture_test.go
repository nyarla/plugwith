package vst3

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nyarla/plugwith/internal/vst3fixture"
)

// The tests use native VST3 modules instead of mocks so that the adapter is
// exercised through the same lib/vst3 loader and C++ bridge that production
// uses. The shared fixture definitions live in internal/vst3fixture;
// individual tests copy them into the bundle layout they need.
var (
	fixturePaths = make(map[string]string)
	fixtureErr   error
	fixtureSkip  string
)

var fixtureSpecs = []struct {
	name    string
	variant string
}{
	{name: "minimal", variant: "minimal"},
	{name: "multi", variant: "gain-multi"},
	{name: "multi-fail", variant: "gain-multi-fail"},
	{name: "nox11", variant: "gain"},
	{name: "floatonly", variant: "gain-floatonly"},
	{name: "multibus", variant: "gain-multibus"},
	{name: "nocontroller", variant: "gain-nocontroller"},
	{name: "controlleronly", variant: "controlleronly"},
	{name: "programchange", variant: "gain-programchange"},
	{name: "emptyprogram", variant: "gain-programchange-empty"},
	{name: "noentry", variant: "noentry"},
}

func TestMain(m *testing.M) {
	// testing already parsed the flags it knows; call Parse so that custom
	// flags registered by other test files are accepted as well.
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		if _, err := vst3fixture.Compiler(); err != nil {
			fixtureSkip = "C++ compiler not available: " + err.Error()
			return m.Run()
		}
		for _, spec := range fixtureSpecs {
			path, err := vst3fixture.BuildVariant(spec.variant)
			if err != nil {
				fixtureErr = err
				return m.Run()
			}
			fixturePaths[spec.name] = path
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
	if len(fixturePaths) == 0 {
		t.Fatal("VST3 fixture directory was not prepared")
	}
}

// fixtureModule returns the path of a compiled fixture module.
func fixtureModule(t *testing.T, name string) string {
	t.Helper()
	requireFixture(t)
	path := fixturePaths[name]
	if path == "" {
		t.Fatalf("VST3 fixture %q was not prepared", name)
	}
	return path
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
