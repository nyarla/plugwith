package clap

import (
	"flag"
	"os"
	"runtime"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
)

// The adapter tests use the native CLAP fixtures owned by lib/clap. The
// shared variant definitions live in internal/clapfixture so the library and
// adapter use exactly the same plugin ABI and cache entries.
var (
	fixturePaths = make(map[string]string)
	fixtureErr   error
	fixtureSkip  string
)

func TestMain(m *testing.M) {
	// testing already parsed the flags it knows; call Parse so that custom
	// flags registered by other test files are accepted as well.
	flag.Parse()
	code := func() int {
		if testing.Short() || runtime.GOOS != "linux" {
			return m.Run()
		}
		if _, err := clapfixture.Compiler(); err != nil {
			fixtureSkip = "C compiler not available: " + err.Error()
			return m.Run()
		}
		paths, err := clapfixture.BuildAll(clapfixture.Variants())
		if err != nil {
			fixtureErr = err
			return m.Run()
		}
		fixturePaths = paths
		return m.Run()
	}()
	os.Exit(code)
}

func fixtureModule(t *testing.T, name string) string {
	t.Helper()
	requireFixture(t)
	path := fixturePaths[name]
	if path == "" {
		t.Fatalf("CLAP fixture %q was not prepared", name)
	}
	return path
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
	if len(fixturePaths) == 0 {
		t.Fatal("CLAP fixture directory was not prepared")
	}
}
