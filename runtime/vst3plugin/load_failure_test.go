package vst3plugin

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// missingPluginPath returns a .vst3 path whose parent exists but whose file
// never does. The unique temp directory keeps the direct load path away from
// the process-wide template instance built from the environment.
func missingPluginPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "missing.vst3")
}

func TestSetStateRejectsMalformedStateWithoutChanges(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	b, logs := newStateTestBridge(t, config{Plugin: "/plugins/inner.vst3", Name: "Configured"}, host)
	before := append([]float32(nil), host.params...)
	cfgBefore := b.cfg

	if b.SetState([]byte("not a wrapper state")) {
		t.Fatal("SetState accepted malformed wrapper state")
	}
	if b.cfg != cfgBefore {
		t.Errorf("configuration = %+v, want the unchanged %+v", b.cfg, cfgBefore)
	}
	for index := range before {
		if host.params[index] != before[index] {
			t.Errorf("parameter %d = %v, want the unchanged %v",
				index, host.params[index], before[index])
		}
	}
	if len(host.chunks) != 0 {
		t.Errorf("malformed state applied an inner chunk: %v", host.chunks)
	}
	if !strings.Contains(logs.String(), "cannot restore wrapper state") {
		t.Errorf("log = %q, want a decode failure", logs.String())
	}
}

func TestInitializeRejectsInnerLoadFailure(t *testing.T) {
	t.Parallel()
	missing := missingPluginPath(t)
	b, logs := newStateTestBridge(t, config{Plugin: missing}, nil)

	if b.Initialize() {
		t.Fatal("Initialize reported success after the inner plugin failed to load")
	}
	if b.host == nil {
		t.Fatal("Initialize did not leave a pass-through fallback in place")
	}
	if b.hostErr == nil {
		t.Fatal("Initialize did not keep the load failure")
	}
	if name := b.host.Describe().Name; !strings.Contains(name, "load failed") {
		t.Errorf("hosted plugin = %q, want the pass-through fallback", name)
	}
	message := logs.String()
	if !strings.Contains(message, "cannot load "+missing) {
		t.Errorf("log = %q, want the configured path and the load failure", message)
	}

	// Repeated initialization keeps reporting the failure. A host may query
	// the component and the controller separately.
	if b.Initialize() {
		t.Fatal("a second Initialize reported success")
	}
}

func TestInitializeKeepsUnconfiguredWrapperUsable(t *testing.T) {
	t.Parallel()
	b, logs := newStateTestBridge(t, config{}, nil)

	if !b.Initialize() {
		t.Fatalf("Initialize rejected an unconfigured wrapper: %q", logs.String())
	}
	if b.hostErr != nil {
		t.Errorf("hostErr = %v, want nil for the intentional pass-through", b.hostErr)
	}
}

func TestInitializeKeepsLoadedWrapperUsable(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(1)
	b, _ := newStateTestBridge(t, config{Plugin: "/plugins/inner.vst3"}, host)

	if !b.Initialize() {
		t.Fatal("Initialize rejected an already loaded inner plugin")
	}
	if b.hostErr != nil {
		t.Errorf("hostErr = %v, want nil", b.hostErr)
	}
}

func TestSetStateRejectsInnerLoadFailure(t *testing.T) {
	t.Parallel()
	missing := missingPluginPath(t)
	b, logs := newStateTestBridge(t, config{Plugin: missing, Name: "Configured"}, nil)
	state := vst3StateFor(t, config{
		Plugin: missing,
		Name:   "Restored",
		Vendor: "Restored Vendor",
	}, []stateParam{{Index: 0, Value: 0.9}}, []byte{1, 2, 3})

	if b.SetState(state) {
		t.Fatal("SetState reported success after the inner plugin failed to load")
	}
	if b.hostErr == nil {
		t.Fatal("SetState did not keep the load failure")
	}
	if name := b.host.Describe().Name; !strings.Contains(name, "load failed") {
		t.Errorf("hosted plugin = %q, want the pass-through fallback", name)
	}
	if b.cfg.Name != "Configured" || b.cfg.Vendor != "" {
		t.Errorf("SetState applied display metadata from a rejected state: %+v", b.cfg)
	}
	message := logs.String()
	if !strings.Contains(message, "cannot load "+missing) {
		t.Errorf("log = %q, want the load failure", message)
	}
	if !strings.Contains(message, "cannot restore wrapper state") {
		t.Errorf("log = %q, want the state restore refusal", message)
	}
}

// TestSetStateLoadFailureKeepsTheBridgeUntouched uses a loaded stub so the
// parameter fallback and the inner chunk would both succeed if SetState ran
// them. The bridge-level load failure must short-circuit before either.
func TestSetStateLoadFailureKeepsTheBridgeUntouched(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	b, logs := newStateTestBridge(t, config{Plugin: "/plugins/inner.vst3", Name: "Configured"}, host)
	b.hostErr = errors.New("cannot load /plugins/inner.vst3: boom")
	b.queueAutomationEdit(1, 0.5)
	b.queueControlEdit(editBeginEdit, 2, 0)
	b.lastParamChanges = []pluginhost.ParamChange{{Index: 3, Value: 0.7}}

	state := vst3StateFor(t, config{
		Plugin: "/plugins/inner.vst3",
		Name:   "Restored",
		Vendor: "Restored Vendor",
	}, []stateParam{{Index: 0, Value: 0.9}}, []byte{9})

	if b.SetState(state) {
		t.Fatal("SetState reported success after the inner plugin failed to load")
	}
	if host.params[0] != 0.1 {
		t.Errorf("parameter 0 = %v, want the unchanged 0.1", host.params[0])
	}
	if len(host.chunks) != 0 {
		t.Errorf("SetState applied an inner chunk: %v", host.chunks)
	}
	if b.cfg.Name != "Configured" || b.cfg.Vendor != "" {
		t.Errorf("SetState applied display metadata from a rejected state: %+v", b.cfg)
	}
	event, ok := b.takeAutomationEdit()
	if !ok || event.param != 1 || event.value != 0.5 {
		t.Errorf("pending automation = %+v (%v), want the untouched event", event, ok)
	}
	control, ok := b.takeControlEdit()
	if !ok || control.kind != editBeginEdit || control.param != 2 {
		t.Errorf("pending control = %+v (%v), want the untouched event", control, ok)
	}
	if len(b.lastParamChanges) != 1 || b.lastParamChanges[0].Index != 3 {
		t.Errorf("last parameter changes = %+v, want the untouched event", b.lastParamChanges)
	}
	if message := logs.String(); !strings.Contains(message, "cannot restore wrapper state") {
		t.Errorf("log = %q, want the state restore refusal", message)
	}
}
