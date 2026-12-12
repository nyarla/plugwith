package vst3

import (
	"encoding/binary"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var (
	fixtureDir  string
	fixtureErr  error
	fixtureSkip string
)

var fixtureModules = []struct {
	name  string
	flags []string
}{
	{name: "gain"},
	{name: "gain-multi", flags: []string{"-DPW_VST3_MULTI_CLASS=1"}},
	{name: "gain-multi-fail", flags: []string{"-DPW_VST3_MULTI_CLASS=1", "-DPW_VST3_FIXTURE_FAIL_SECOND_CLASS=1"}},
	{name: "gain-longname", flags: []string{"-DPW_VST3_FIXTURE_LONG_NAMES=1"}},
	{name: "gain-floatonly", flags: []string{"-DPW_VST3_FIXTURE_FLOAT_ONLY=1"}},
	{name: "gain-nocontroller", flags: []string{"-DPW_VST3_FIXTURE_NO_CONTROLLER=1"}},
	{name: "gain-multibus", flags: []string{"-DPW_VST3_FIXTURE_MULTI_BUS=1"}},
	{name: "gain-programchange", flags: []string{"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1"}},
	{name: "badfactory"},
	{name: "badentry"},
	{name: "noentry"},
	{name: "controlleronly"},
}

func TestMain(m *testing.M) {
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
		dir, err := os.MkdirTemp("", "plugwith-lib-vst3-fixtures-")
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		defer os.RemoveAll(dir)
		fixtureDir = dir

		for _, fixture := range fixtureModules {
			sourceName := fixture.name
			if strings.HasPrefix(sourceName, "gain") {
				sourceName = "gain"
			}
			args := []string{
				"-std=c++17", "-shared", "-fPIC", "-O0",
				"-I", "include",
				"-o", filepath.Join(dir, fixture.name+".so"),
			}
			args = append(args, fixture.flags...)
			args = append(args, filepath.Join("testdata", sourceName+".cpp"))
			cmd := exec.Command(cxxPath, args...)
			if output, buildErr := cmd.CombinedOutput(); buildErr != nil {
				fixtureErr = fmt.Errorf("build %s: %w\n%s", fixture.name, buildErr, output)
				return m.Run()
			}
		}
		return m.Run()
	}()
	os.Exit(code)
}

// fixtureModule returns the path of a compiled fixture module.
func fixtureModule(t *testing.T, name string) string {
	t.Helper()
	requireFixture(t)
	return filepath.Join(fixtureDir, name+".so")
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
	if fixtureDir == "" {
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
