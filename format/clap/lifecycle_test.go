package clap

import (
	"os"
	"path/filepath"
	"testing"
)

func requireEntryTrace(t *testing.T, path, want string) {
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

// uniqueFixtureModule copies a fixture to a fresh path. KeepModuleLoaded
// entries stay mapped for the rest of the process, so a test that leaves one
// behind must not reuse the fixture path on a later -count run.
func uniqueFixtureModule(t *testing.T, name string) string {
	t.Helper()
	source := fixtureModule(t, name)
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), filepath.Base(source))
	if err := os.WriteFile(path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEntryLifecycleOpenClose(t *testing.T) {
	path := uniqueFixtureModule(t, "gain-entrytrack")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	inst, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// The adapter must share lib/clap's initialized entry instead of
	// opening and initializing the same library a second time.
	requireEntryTrace(t, trace, "I")
	if inst.Info.PluginName != "Gain" {
		t.Errorf("plugin = %q", inst.Info.PluginName)
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inst.Deactivate()
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	requireEntryTrace(t, trace, "ID")
}

func TestEntryLifecycleProbe(t *testing.T) {
	path := uniqueFixtureModule(t, "gain-entrytrack")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	if _, err := Probe(path); err != nil {
		t.Fatalf("Probe: %v", err)
	}
	requireEntryTrace(t, trace, "ID")
}

func TestEntryLifecycleFailedOpen(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack-badinit")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	if _, err := Open(path, OpenOptions{}); err == nil {
		t.Fatal("Open accepted a plugin that fails init")
	}
	// The entry is initialized once, and both the failed instance reference
	// and the temporary module reference are released.
	requireEntryTrace(t, trace, "ID")
}

func TestEntryLifecycleKeepLoaded(t *testing.T) {
	path := uniqueFixtureModule(t, "gain-entrytrack-keep")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	inst, err := Open(path, OpenOptions{KeepModuleLoaded: true})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// CL-16: the KeepModuleLoaded option reaches lib/clap and the library is
	// not deinitialized or unmapped by Close.
	requireEntryTrace(t, trace, "I")

	// The KeepLoaded alias has the same effect for the probe path and is
	// reused by the path-shared entry (CL-17).
	second, err := Open(path, OpenOptions{KeepLoaded: true})
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	if err := second.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	requireEntryTrace(t, trace, "I")
}

func TestProbeKeepLoaded(t *testing.T) {
	path := uniqueFixtureModule(t, "gain-entrytrack")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	if _, err := ProbeWith(path, Options{KeepLoaded: true}); err != nil {
		t.Fatalf("ProbeWith: %v", err)
	}
	requireEntryTrace(t, trace, "I")
}
