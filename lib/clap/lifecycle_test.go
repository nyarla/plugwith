package clap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

func TestModuleInstanceShareEntry(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	requireEntryTrace(t, trace, "I")

	inst, err := module.Open("jp.nyarla.plugwith.gain", OpenOptions{})
	if err != nil {
		t.Fatalf("Module.Open: %v", err)
	}
	requireEntryTrace(t, trace, "I")

	if err := inst.Close(); err != nil {
		t.Fatalf("Instance.Close: %v", err)
	}
	requireEntryTrace(t, trace, "I")

	if err := module.Close(); err != nil {
		t.Fatalf("Module.Close: %v", err)
	}
	requireEntryTrace(t, trace, "ID")
}

func TestModuleCloseKeepsInstanceUsable(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	inst, err := module.OpenIndex(0, OpenOptions{})
	if err != nil {
		t.Fatalf("Module.OpenIndex: %v", err)
	}
	if err := module.Close(); err != nil {
		t.Fatalf("Module.Close: %v", err)
	}
	requireEntryTrace(t, trace, "I")

	if got := inst.ParameterCount(); got == 0 {
		t.Error("instance lost its parameters after Module.Close")
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate after Module.Close: %v", err)
	}
	inputs := make([][]float32, 2)
	outputs := make([][]float32, 2)
	for channel := 0; channel < 2; channel++ {
		inputs[channel] = make([]float32, 16)
		outputs[channel] = make([]float32, 16)
	}
	if _, err := inst.ProcessFloat(16, inputs, outputs, nil); err != nil {
		t.Fatalf("Process after Module.Close: %v", err)
	}
	inst.Deactivate()
	if err := inst.Close(); err != nil {
		t.Fatalf("Instance.Close: %v", err)
	}
	requireEntryTrace(t, trace, "ID")
}

func TestOpenPluginEntryLifecycle(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	inst, err := OpenPlugin(path, "jp.nyarla.plugwith.gain", OpenOptions{})
	if err != nil {
		t.Fatalf("OpenPlugin: %v", err)
	}
	requireEntryTrace(t, trace, "I")
	if err := inst.Close(); err != nil {
		t.Fatalf("Instance.Close: %v", err)
	}
	requireEntryTrace(t, trace, "ID")

	infos, err := Probe(path, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins", len(infos))
	}
	requireEntryTrace(t, trace, "IDID")
}

func TestFailedInstanceReleasesEntry(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack-badinit")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// A failed plugin init must release the instance's entry reference but
	// leave the module's reference alone.
	if _, err := module.Open("jp.nyarla.plugwith.gain", OpenOptions{}); err == nil {
		t.Fatal("Module.Open accepted a plugin that fails init")
	}
	requireEntryTrace(t, trace, "I")
	if err := module.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	requireEntryTrace(t, trace, "ID")
}

func TestKeepModuleLoadedFailureDoesNotStick(t *testing.T) {
	path := fixtureModule(t, "gain-entrytrack-badinit")
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)

	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := module.Open("jp.nyarla.plugwith.gain", OpenOptions{KeepModuleLoaded: true}); err == nil {
		t.Fatal("Module.Open accepted a plugin that fails init")
	}
	// The failed instance must not turn KeepModuleLoaded on; otherwise the
	// module's Close would leave the library initialized forever.
	requireEntryTrace(t, trace, "I")
	if err := module.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	requireEntryTrace(t, trace, "ID")
}

func TestDescriptorErrors(t *testing.T) {
	path := fixtureModule(t, "gain-bundled-broken")
	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := module.PluginCount(); got != 1 {
		t.Fatalf("PluginCount = %d", got)
	}
	failures := module.DescriptorErrors()
	if len(failures) != 1 {
		t.Fatalf("DescriptorErrors = %v", failures)
	}
	if !strings.Contains(failures[0].Error(), "plugin 1") ||
		!strings.Contains(failures[0].Error(), "mandatory id or name") {
		t.Errorf("descriptor error = %v", failures[0])
	}
	failures[0] = errors.New("mutated")
	again := module.DescriptorErrors()
	if len(again) != 1 || !strings.Contains(again[0].Error(), "plugin 1") {
		t.Errorf("DescriptorErrors returned shared storage: %v", again)
	}
	if err := module.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if failures := module.DescriptorErrors(); failures != nil {
		t.Errorf("closed module DescriptorErrors = %v", failures)
	}

	infos, err := Probe(path, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d infos", len(infos))
	}
}

func TestSharedEntryProbe(t *testing.T) {
	path := fixtureModule(t, "gain")
	infos, err := Probe(path, Options{})
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d infos", len(infos))
	}
	// Probe opens and closes a temporary instance. A broken reference count
	// would leave the library initialized or deinitialize it early; a second
	// probe exercises the same path again.
	if _, err := Probe(path, Options{}); err != nil {
		t.Fatalf("second Probe: %v", err)
	}
}

func TestConcurrentModuleCloseAndInstance(t *testing.T) {
	path := fixtureModule(t, "gain")
	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	inst, err := module.Open("jp.nyarla.plugwith.gain", OpenOptions{})
	if err != nil {
		t.Fatalf("Module.Open: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- module.Close() }()
	// The instance must remain usable while the module reference is being
	// released.
	if infos := inst.Info(); infos.Name == "" {
		t.Error("instance info became empty")
	}
	if err := <-done; err != nil {
		t.Fatalf("Module.Close: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("Instance.Close: %v", err)
	}
	if !errors.Is(inst.Activate(48000, 1, 64), ErrClosed) {
		t.Error("closed instance accepted Activate")
	}
}

func TestConcurrentModuleOpenClose(t *testing.T) {
	path := fixtureModule(t, "gain")
	module, err := Open(path, Options{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	instances := make(chan *Instance, workers)
	failures := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			inst, err := module.Open("jp.nyarla.plugwith.gain", OpenOptions{})
			if err != nil {
				if !errors.Is(err, ErrClosed) {
					failures <- err
				}
				return
			}
			instances <- inst
		}()
	}
	closed := make(chan error, 1)
	go func() {
		<-start
		closed <- module.Close()
	}()
	close(start)
	wg.Wait()
	if err := <-closed; err != nil {
		t.Fatalf("Module.Close: %v", err)
	}
	close(instances)
	close(failures)
	for err := range failures {
		t.Errorf("concurrent Module.Open: %v", err)
	}
	for inst := range instances {
		if inst.PluginID() != "jp.nyarla.plugwith.gain" {
			t.Errorf("instance plugin ID = %q", inst.PluginID())
		}
		if err := inst.Close(); err != nil {
			t.Errorf("Instance.Close: %v", err)
		}
	}
}
