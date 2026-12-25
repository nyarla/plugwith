package pluginhost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requireCLAPEntryTrace(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		data = nil
	} else if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != want {
		t.Fatalf("entry trace = %q, want %q", got, want)
	}
}

func TestCLAPKeepLoadedOption(t *testing.T) {
	path := copyFixtureForTest(t, buildTracedCLAPFixture(t, "-DPWCLAP_ENTRY_TRACE=1"))
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	host, err := Open(Config{Plugin: path}, OpenOptions{SampleRate: 44100, BlockSize: 512, KeepLoaded: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	requireCLAPEntryTrace(t, trace, "I")
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// KeepLoaded reaches format/clap and lib/clap: the library is neither
	// deinitialized nor unloaded (X-22).
	requireCLAPEntryTrace(t, trace, "I")
}

func TestCLAPUnloadsByDefault(t *testing.T) {
	path := copyFixtureForTest(t, buildTracedCLAPFixture(t, "-DPWCLAP_ENTRY_TRACE=1"))
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	host, err := Open(Config{Plugin: path}, OpenOptions{SampleRate: 44100, BlockSize: 512})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	requireCLAPEntryTrace(t, trace, "I")
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	requireCLAPEntryTrace(t, trace, "ID")
}

func vst2LibraryMapped(t *testing.T, path string) bool {
	t.Helper()
	data, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		t.Skipf("cannot read /proc/self/maps: %v", err)
	}
	return strings.Contains(string(data), path)
}

func TestVST2KeepLoadedLeavesMapping(t *testing.T) {
	t.Parallel()
	path := copyFixtureForTest(t, buildVST2HostedFixture(t))
	host, err := openVST2Hosted(path, OpenOptions{SampleRate: 44100, BlockSize: 512, KeepLoaded: true})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	if !vst2LibraryMapped(t, path) {
		t.Fatal("VST2 library is not mapped while it is open")
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !vst2LibraryMapped(t, path) {
		t.Fatal("KeepLoaded VST2 library is no longer mapped after Close")
	}
}

func TestVST2UnloadsByDefault(t *testing.T) {
	t.Parallel()
	path := copyFixtureForTest(t, buildVST2HostedFixture(t))
	host, err := openVST2Hosted(path, OpenOptions{SampleRate: 44100, BlockSize: 512})
	if err != nil {
		t.Fatalf("openVST2Hosted: %v", err)
	}
	if !vst2LibraryMapped(t, path) {
		t.Fatal("VST2 library is not mapped while it is open")
	}
	if err := host.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if vst2LibraryMapped(t, path) {
		t.Fatal("VST2 library is still mapped after Close without KeepLoaded")
	}
}
