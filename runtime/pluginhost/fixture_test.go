package pluginhost

import (
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
)

func TestMain(m *testing.M) {
	flag.Parse()
	if !testing.Short() && runtime.GOOS == "linux" && testFilterEmpty() {
		prewarmNativeFixtures()
	}
	os.Exit(m.Run())
}

func testFilterEmpty() bool {
	filter := flag.Lookup("test.run")
	return filter == nil || filter.Value.String() == ""
}

func buildTracedCLAPFixture(t *testing.T, extraFlags ...string) string {
	t.Helper()
	requireNativeFixture(t, "C")
	path, err := clapfixture.Build(clapfixture.TracedSpec(extraFlags...))
	if err != nil {
		t.Fatalf("failed to build the traced CLAP fixture: %v", err)
	}
	return path
}

func buildTracedVST3Fixture(t *testing.T) string {
	t.Helper()
	requireNativeFixture(t, "C++")
	path, err := vst3fixture.BuildVariant("minimal-traced")
	if err != nil {
		t.Fatalf("failed to build the traced VST3 fixture: %v", err)
	}
	return path
}

func buildVST2HostedFixture(t *testing.T) string {
	t.Helper()
	requireNativeFixture(t, "C")
	path, err := vst2fixture.Plugin()
	if err != nil {
		t.Fatalf("failed to build the VST2 fixture: %v", err)
	}
	return path
}

func buildVST3HostedFixture(t *testing.T) string {
	t.Helper()
	requireNativeFixture(t, "C++")
	path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("failed to build the VST3 fixture: %v", err)
	}
	return path
}

func buildVST3MultiBusFixture(t *testing.T) string {
	t.Helper()
	requireNativeFixture(t, "C++")
	path, err := vst3fixture.BuildVariant("gain-multibus")
	if err != nil {
		t.Fatalf("failed to build the multi-bus VST3 fixture: %v", err)
	}
	return path
}

func buildVST3ProgramChangeFixture(t *testing.T) string {
	t.Helper()
	requireNativeFixture(t, "C++")
	path, err := vst3fixture.BuildVariant("gain-programchange")
	if err != nil {
		t.Fatalf("failed to build the VST3 program fixture: %v", err)
	}
	return path
}

func requireNativeFixture(t *testing.T, kind string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native plugin build in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixture is not available on %s", runtime.GOOS)
	}
	var err error
	if kind == "C++" {
		_, err = vst3fixture.Compiler()
	} else {
		_, err = vst2fixture.Compiler()
	}
	if err != nil {
		t.Skipf("%s compiler not available: %v", kind, err)
	}
}

// copyFixtureForTest copies a compiled fixture so tests that exercise library
// loading or unloading state observe an isolated module path.
func copyFixtureForTest(t *testing.T, src string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), filepath.Base(src))
	copyPluginFixture(t, src, dst)
	return dst
}

func prewarmNativeFixtures() {
	jobs := []func() (string, error){
		func() (string, error) { return vst2fixture.Plugin() },
		func() (string, error) { return vst3fixture.BuildVariant("minimal-traced") },
		func() (string, error) { return vst3fixture.BuildVariant("gain") },
		func() (string, error) { return vst3fixture.BuildVariant("gain-multibus") },
		func() (string, error) { return vst3fixture.BuildVariant("gain-programchange") },
	}
	clapExtras := [][]string{
		nil,
		{"-DPWCLAP_ENTRY_TRACE=1"},
		{"-DPWCLAP_GUI_CLOSED_ON_SHOW=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=0"},
		{"-DPWCLAP_GUI_CLOSED_ON_SHOW=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=1"},
		{"-DPWCLAP_GUI_SHOW_FAIL=1"},
		{"-DPWCLAP_GUI_SHOW_FAIL_TIMES=1"},
		{"-DPWCLAP_GUI_CLOSED_ON_HIDE=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=1"},
		{"-DPWCLAP_NO_GUI=1"},
	}
	for _, extra := range clapExtras {
		extra := append([]string(nil), extra...)
		jobs = append(jobs, func() (string, error) {
			return clapfixture.Build(clapfixture.TracedSpec(extra...))
		})
	}
	var wg sync.WaitGroup
	for _, job := range jobs {
		job := job
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = job()
		}()
	}
	wg.Wait()
}
