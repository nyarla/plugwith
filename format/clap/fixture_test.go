package clap

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// The adapter tests use the native CLAP fixtures owned by lib/clap. That keeps
// the adapter and the library on exactly the same plugin ABI and avoids a
// second copy of the C fixtures. TestMain builds every variant once.
var (
	fixtureDir  string
	fixtureErr  error
	fixtureSkip string
)

type fixtureSpec struct {
	name   string
	source string
	flags  []string
}

var fixtureSpecs = []fixtureSpec{
	{name: "gain", source: "gain"},
	{name: "gain-bundled", source: "gain", flags: []string{"-DPWCLAP_BUNDLED=1"}},
	{name: "gain-bundled-broken", source: "gain", flags: []string{
		"-DPWCLAP_BUNDLED=1",
		"-DPWCLAP_BAD_SECOND_DESCRIPTOR=1",
	}},
	{name: "gain-multi", source: "gain", flags: []string{"-DPWCLAP_MULTI_PORT=1"}},
	{name: "gain-noaudio", source: "gain", flags: []string{"-DPWCLAP_NO_AUDIO=1"}},
	{name: "gain-noparams", source: "gain", flags: []string{"-DPWCLAP_NO_PARAMS=1"}},
	{name: "gain-nostate", source: "gain", flags: []string{"-DPWCLAP_NO_STATE=1"}},
	{name: "gain-nogui", source: "gain", flags: []string{"-DPWCLAP_NO_GUI=1"}},
	{name: "gain-waylandgui", source: "gain", flags: []string{"-DPWCLAP_GUI_API=\"wayland\""}},
	{name: "gain-no64", source: "gain", flags: []string{"-DPWCLAP_NO_64=1"}},
	{name: "gain-partial64", source: "gain", flags: []string{"-DPWCLAP_PARTIAL_64=1"}},
	{name: "gain-badinit", source: "gain", flags: []string{"-DPWCLAP_BAD_INIT=1"}},
	{name: "gain-badentry", source: "gain", flags: []string{"-DPWCLAP_BAD_ENTRY=1"}},
	{name: "gain-process-error", source: "gain", flags: []string{"-DPWCLAP_RETURN_STATUS=0"}},
	{name: "gain-process-notquiet", source: "gain", flags: []string{"-DPWCLAP_RETURN_STATUS=2"}},
	{name: "gain-process-tail", source: "gain", flags: []string{"-DPWCLAP_RETURN_STATUS=3"}},
	{name: "gain-process-sleep", source: "gain", flags: []string{"-DPWCLAP_RETURN_STATUS=4"}},
	{name: "gain-clapnotes", source: "gain", flags: []string{"-DPWCLAP_NOTE_DIALECT_CLAP_ONLY=1", "-DPWCLAP_NOTE_ECHO_CLAP_ONLY=1"}},
	{name: "gain-guifloat", source: "gain", flags: []string{"-DPWCLAP_GUI_PREFER_FLOATING=1"}},
	{name: "gain-guifail", source: "gain", flags: []string{"-DPWCLAP_GUI_SHOW_FAIL=1"}},
	{name: "gain-guiclosed", source: "gain", flags: []string{"-DPWCLAP_GUI_CLOSED_ON_HIDE=1"}},
	{name: "gain-guidestroyed", source: "gain", flags: []string{
		"-DPWCLAP_GUI_CLOSED_ON_HIDE=1",
		"-DPWCLAP_GUI_CLOSED_DESTROYED=1",
	}},
	{name: "gain-longnames", source: "gain", flags: []string{"-DPWCLAP_LONG_NAMES=1"}},
	{name: "gain-entrytrack", source: "gain", flags: []string{"-DPWCLAP_ENTRY_TRACE=1"}},
	{name: "gain-entrytrack-keep", source: "gain", flags: []string{"-DPWCLAP_ENTRY_TRACE=1"}},
	{name: "gain-entrytrack-badinit", source: "gain", flags: []string{"-DPWCLAP_ENTRY_TRACE=1", "-DPWCLAP_BAD_INIT=1"}},
	{name: "gain-process-error-after", source: "gain", flags: []string{"-DPWCLAP_PROCESS_ERROR_AFTER=1"}},
	{name: "badfactory", source: "badfactory"},
	{name: "nullcreate", source: "nullcreate"},
	{name: "noentry", source: "noentry"},
}

func TestMain(m *testing.M) {
	// testing already parsed the flags it knows; call Parse so that custom
	// flags registered by other test files are accepted as well.
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		cc := os.Getenv("CC")
		if cc == "" {
			cc = "cc"
		}
		ccPath, err := exec.LookPath(cc)
		if err != nil {
			fixtureSkip = "C compiler not available: " + err.Error()
			return m.Run()
		}
		dir, err := os.MkdirTemp("", "plugwith-format-clap-fixtures-")
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		defer os.RemoveAll(dir)
		fixtureDir = dir

		include := filepath.Join("..", "..", "lib", "clap", "include")
		for _, spec := range fixtureSpecs {
			args := []string{
				"-std=c11", "-shared", "-fPIC", "-O0",
				"-Wall", "-Wextra", "-Werror",
				"-I", include,
				"-o", filepath.Join(dir, spec.name+".clap"),
			}
			args = append(args, spec.flags...)
			args = append(args, filepath.Join("..", "..", "lib", "clap", "testdata", spec.source+".c"))
			args = append(args, "-lm")
			cmd := exec.Command(ccPath, args...)
			if output, buildErr := cmd.CombinedOutput(); buildErr != nil {
				fixtureErr = fmt.Errorf("build %s: %w\n%s", spec.name, buildErr, output)
				return m.Run()
			}
		}
		return m.Run()
	}()
	os.Exit(code)
}

func fixtureModule(t *testing.T, name string) string {
	t.Helper()
	requireFixture(t)
	return filepath.Join(fixtureDir, name+".clap")
}

func requireFixture(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native CLAP fixture in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	if fixtureSkip != "" {
		t.Skip(fixtureSkip)
	}
	if fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	if fixtureDir == "" {
		t.Fatal("CLAP fixture directory was not prepared")
	}
}
