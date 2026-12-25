package vst2

import (
	"os"
	"runtime"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/internal/vst2fixture"
)

var testFixtures struct {
	plugin   string
	noentry  string
	nullmain string
	badmagic string
	err      error
	skip     string
}

func TestMain(m *testing.M) {
	code := func() int {
		if err := buildTestFixtures(); err != nil {
			testFixtures.err = err
		}
		return m.Run()
	}()
	os.Exit(code)
}

func shortRequested() bool {
	for _, arg := range os.Args[1:] {
		if arg == "-short" || arg == "-test.short" || arg == "-test.short=true" {
			return true
		}
	}
	return false
}

func buildTestFixtures() error {
	if shortRequested() {
		testFixtures.skip = "short mode"
		return nil
	}
	if runtime.GOOS != "linux" {
		testFixtures.skip = "native fixtures are only built on linux"
		return nil
	}
	if _, err := vst2fixture.Compiler(); err != nil {
		testFixtures.skip = "C compiler not available"
		return nil
	}
	var err error
	if testFixtures.plugin, err = vst2fixture.Testdata("plugin"); err != nil {
		return err
	}
	if testFixtures.noentry, err = vst2fixture.Testdata("noentry"); err != nil {
		return err
	}
	if testFixtures.nullmain, err = vst2fixture.Testdata("nullmain"); err != nil {
		return err
	}
	if testFixtures.badmagic, err = vst2fixture.Testdata("badmagic"); err != nil {
		return err
	}
	return nil
}

func fixture(t *testing.T, path string) string {
	t.Helper()
	if testFixtures.skip != "" {
		t.Skip(testFixtures.skip)
	}
	if testFixtures.err != nil {
		t.Fatal(testFixtures.err)
	}
	if path == "" {
		t.Fatal("fixture was not built")
	}
	return path
}

func openFixture(t *testing.T) (*VST, *Plugin) {
	t.Helper()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := v.Close(); err != nil {
			t.Errorf("VST.Close: %v", err)
		}
	})
	var calls []HostOpcode
	p := v.Plugin(func(op HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
		calls = append(calls, op)
		switch op {
		case HostVersion:
			return 2400
		case HostGetSampleRate:
			return 48000
		case HostGetBufferSize:
			return 256
		case HostGetCurrentProcessLevel:
			return int64(ProcessLevelUser)
		case HostCanDo:
			return 1
		}
		return 0
	})
	if p == nil {
		t.Fatal("VST.Plugin returned nil")
	}
	t.Cleanup(func() { p.Close() })
	return v, p
}
