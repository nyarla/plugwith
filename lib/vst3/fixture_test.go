package vst3

import (
	"encoding/binary"
	"flag"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nyarla/plugwith/internal/vst3fixture"
)

var (
	fixturePaths = make(map[string]string)
	fixtureErr   error
	fixtureSkip  string
)

var fixtureModuleNames = []string{
	"gain",
	"gain-multi",
	"gain-multi-fail",
	"gain-longname",
	"gain-floatonly",
	"gain-nocontroller",
	"gain-multibus",
	"gain-programchange",
	"badfactory",
	"badentry",
	"noentry",
	"controlleronly",
}

func TestMain(m *testing.M) {
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		if _, err := vst3fixture.Compiler(); err != nil {
			fixtureSkip = "C++ compiler not available: " + err.Error()
			return m.Run()
		}
		for _, name := range fixtureModuleNames {
			path, err := vst3fixture.BuildVariant(name)
			if err != nil {
				fixtureErr = err
				return m.Run()
			}
			fixturePaths[name] = path
		}
		return m.Run()
	}()
	os.Exit(code)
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

// fixtureBundle copies a fixture module into a Linux .vst3 bundle.
func fixtureBundle(t *testing.T, name string) string {
	t.Helper()
	module := fixtureModule(t, name)
	bundle := filepath.Join(t.TempDir(), name+".vst3")
	dir := filepath.Join(bundle, "Contents", machineName()+"-linux")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(module)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".so"), data, 0o755); err != nil {
		t.Fatal(err)
	}
	return bundle
}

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

type fixtureComponentState struct {
	Gain        float64
	ProjectTime int64
	Tempo       float64
	State       uint32
}

func parseComponentState(t *testing.T, data []byte) fixtureComponentState {
	t.Helper()
	const size = 4 + 8 + 8 + 8 + 4
	if len(data) != size {
		t.Fatalf("component state size = %d, want %d (%x)", len(data), size, data)
	}
	if string(data[:4]) != "PWC1" {
		t.Fatalf("component state magic = %q", data[:4])
	}
	var state fixtureComponentState
	state.Gain = math.Float64frombits(binary.LittleEndian.Uint64(data[4:]))
	state.ProjectTime = int64(binary.LittleEndian.Uint64(data[12:]))
	state.Tempo = math.Float64frombits(binary.LittleEndian.Uint64(data[20:]))
	state.State = binary.LittleEndian.Uint32(data[28:])
	return state
}

func parseControllerState(t *testing.T, data []byte) [4]float64 {
	t.Helper()
	if len(data) != 4+4*8 {
		t.Fatalf("controller state size = %d, want %d", len(data), 4+4*8)
	}
	if string(data[:4]) != "PWS1" {
		t.Fatalf("controller state magic = %q", data[:4])
	}
	var values [4]float64
	for index := range values {
		values[index] = math.Float64frombits(binary.LittleEndian.Uint64(data[4+index*8:]))
	}
	return values
}
