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
	{name: "gain-bundled", flags: []string{"-DPWCLAP_BUNDLED=1"}},
	{name: "gain-bundled-fail", flags: []string{"-DPWCLAP_BUNDLED=1", "-DPWCLAP_FAIL_SECOND=1"}},
	{name: "gain-bundled-broken", flags: []string{"-DPWCLAP_BUNDLED=1", "-DPWCLAP_BAD_SECOND_DESCRIPTOR=1"}},
	{name: "gain-multi", flags: []string{"-DPWCLAP_MULTI_PORT=1"}},
	{name: "gain-noaudio", flags: []string{"-DPWCLAP_NO_AUDIO=1"}},
	{name: "gain-noparams", flags: []string{"-DPWCLAP_NO_PARAMS=1"}},
	{name: "gain-nostate", flags: []string{"-DPWCLAP_NO_STATE=1"}},
	{name: "gain-nogui", flags: []string{"-DPWCLAP_NO_GUI=1"}},
	{name: "gain-no64", flags: []string{"-DPWCLAP_NO_64=1"}},
	{name: "gain-notimer", flags: []string{"-DPWCLAP_NO_TIMER=1"}},
	{name: "gain-badinit", flags: []string{"-DPWCLAP_BAD_INIT=1"}},
	{name: "gain-badentry", flags: []string{"-DPWCLAP_BAD_ENTRY=1"}},
	{name: "gain-statefail", flags: []string{"-DPWCLAP_STATE_FAIL=1"}},
	{name: "gain-guifail", flags: []string{"-DPWCLAP_GUI_SHOW_FAIL=1"}},
	{name: "gain-guifloat", flags: []string{"-DPWCLAP_GUI_PREFER_FLOATING=1"}},
	{name: "gain-guiclosed", flags: []string{"-DPWCLAP_GUI_CLOSED_ON_HIDE=1"}},
	{name: "gain-guidestroyed", flags: []string{"-DPWCLAP_GUI_CLOSED_ON_HIDE=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=1"}},
	{name: "gain-process-error", flags: []string{"-DPWCLAP_RETURN_STATUS=0"}},
	{name: "gain-process-notquiet", flags: []string{"-DPWCLAP_RETURN_STATUS=2"}},
	{name: "gain-process-tail", flags: []string{"-DPWCLAP_RETURN_STATUS=3"}},
	{name: "gain-process-sleep", flags: []string{"-DPWCLAP_RETURN_STATUS=4"}},
	{name: "gain-clapnotes", flags: []string{"-DPWCLAP_NOTE_DIALECT_CLAP_ONLY=1", "-DPWCLAP_NOTE_ECHO_CLAP_ONLY=1"}},
	{name: "gain-longnames", flags: []string{"-DPWCLAP_LONG_NAMES=1"}},
	{name: "gain-entrytrack", flags: []string{"-DPWCLAP_ENTRY_TRACE=1"}},
	{name: "gain-entrytrack-keep", flags: []string{"-DPWCLAP_ENTRY_TRACE=1"}},
	{name: "gain-entrytrack-badinit", flags: []string{"-DPWCLAP_ENTRY_TRACE=1", "-DPWCLAP_BAD_INIT=1"}},
	{name: "gain-process-error-after", flags: []string{"-DPWCLAP_PROCESS_ERROR_AFTER=1"}},
	{name: "badfactory"},
	{name: "nullcreate"},
	{name: "noentry"},
}

func TestMain(m *testing.M) {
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
		dir, err := os.MkdirTemp("", "plugwith-lib-clap-fixtures-")
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		defer os.RemoveAll(dir)
		fixtureDir = dir

		for _, fixture := range fixtureModules {
			source := fixture.name
			switch source {
			case "gain-bundled", "gain-bundled-fail", "gain-bundled-broken",
				"gain-multi", "gain-noaudio", "gain-noparams", "gain-nostate",
				"gain-nogui", "gain-no64", "gain-notimer", "gain-badinit",
				"gain-badentry", "gain-statefail", "gain-guifail", "gain-guifloat",
				"gain-guiclosed", "gain-guidestroyed", "gain-process-error",
				"gain-process-notquiet", "gain-process-tail", "gain-process-sleep",
				"gain-clapnotes",
				"gain-longnames", "gain-entrytrack", "gain-entrytrack-keep", "gain-entrytrack-badinit",
				"gain-process-error-after":
				source = "gain"
			}
			args := []string{
				"-std=c11", "-shared", "-fPIC", "-O0",
				"-Wall", "-Wextra", "-Werror",
				"-I", "include",
				"-o", filepath.Join(dir, fixture.name+".clap"),
			}
			args = append(args, fixture.flags...)
			args = append(args, filepath.Join("testdata", source+".c"))
			args = append(args, "-lm")
			cmd := exec.Command(ccPath, args...)
			if output, buildErr := cmd.CombinedOutput(); buildErr != nil {
				fixtureErr = fmt.Errorf("build %s: %w\n%s", fixture.name, buildErr, output)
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
