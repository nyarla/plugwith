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

func TestEntryLifecycleOpenClose(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack")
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
	path := fixtureModule(t, "gain-entrytrack")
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
