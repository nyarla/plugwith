package vst2

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"
)

var testFixtures struct {
	dir      string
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
		code := m.Run()
		if testFixtures.dir != "" {
			_ = os.RemoveAll(testFixtures.dir)
		}
		return code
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
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	ccPath, err := exec.LookPath(cc)
	if err != nil {
		testFixtures.skip = "C compiler not available"
		return nil
	}
	dir, err := os.MkdirTemp("", "plugwith-lib-vst2-test-")
	if err != nil {
		return err
	}
	testFixtures.dir = dir
	build := func(name, source string) (string, error) {
		out := filepath.Join(dir, name+FileExtension)
		cmd := exec.Command(ccPath, "-shared", "-fPIC", "-I", "include", "-o", out, filepath.Join("testdata", source))
		if b, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("build %s: %w\n%s", source, err, b)
		}
		return out, nil
	}
	if testFixtures.plugin, err = build("plugin", "plugin.c"); err != nil {
		return err
	}
	if testFixtures.noentry, err = build("noentry", "noentry.c"); err != nil {
		return err
	}
	if testFixtures.nullmain, err = build("nullmain", "nullmain.c"); err != nil {
		return err
	}
	if testFixtures.badmagic, err = build("badmagic", "badmagic.c"); err != nil {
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
