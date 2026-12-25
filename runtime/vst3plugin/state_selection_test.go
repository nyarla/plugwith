package vst3plugin

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// stateTestHosted records what SetState does to the inner plugin. The embedded
// Hosted interface is nil, so only the methods SetState needs exist: a
// regression that starts re-opening the plugin fails loudly instead of passing
// silently.
type stateTestHosted struct {
	pluginhost.Hosted
	params     []float32
	infos      []pluginhost.ParamInfo
	chunks     [][]byte
	chunkFlags []bool
	chunkErr   error
	closes     int
	resumes    int
}

func newStateTestHosted(count int) *stateTestHosted {
	h := &stateTestHosted{
		params: make([]float32, count),
		infos:  make([]pluginhost.ParamInfo, count),
	}
	for index := range h.params {
		h.params[index] = 0.1 * float32(index+1)
		h.infos[index] = pluginhost.ParamInfo{
			ID:   uint32(100 + index),
			Name: fmt.Sprintf("Param %d", index),
		}
	}
	return h
}

func (h *stateTestHosted) NumParams() int { return len(h.params) }

func (h *stateTestHosted) ParamInfo(index int) pluginhost.ParamInfo {
	if index < 0 || index >= len(h.infos) {
		return pluginhost.ParamInfo{}
	}
	return h.infos[index]
}

func (h *stateTestHosted) ParamValue(index int) float32 {
	if index < 0 || index >= len(h.params) {
		return 0
	}
	return h.params[index]
}

func (h *stateTestHosted) SetParamValue(index int, value float32) {
	if index < 0 || index >= len(h.params) {
		return
	}
	h.params[index] = value
}

func (h *stateTestHosted) CanSaveState() bool    { return false }
func (h *stateTestHosted) CanRestoreState() bool { return false }

func (h *stateTestHosted) GetChunk(isProgram bool) []byte {
	return []byte{0xC0, 0xFF, 0xEE}
}

func (h *stateTestHosted) SetChunk(data []byte, isProgram bool) error {
	h.chunks = append(h.chunks, append([]byte(nil), data...))
	h.chunkFlags = append(h.chunkFlags, isProgram)
	return h.chunkErr
}

func (h *stateTestHosted) Close() error {
	h.closes++
	return nil
}

// The lifecycle methods below are no-ops so that a regression which restores
// the old close/re-open path fails on an assertion instead of panicking on the
// nil embedded interface.

func (h *stateTestHosted) CloseEditor() {}

func (h *stateTestHosted) Suspend() {}

func (h *stateTestHosted) Resume() error {
	h.resumes++
	return nil
}

func (h *stateTestHosted) Describe() pluginhost.Description {
	return pluginhost.Description{Name: "State Test"}
}

func newStateTestBridge(t *testing.T, cfg config, host pluginhost.Hosted) (*Bridge, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	return &Bridge{
		logger:     log.New(logs, "", 0),
		cfg:        cfg,
		host:       host,
		sampleRate: 44100,
		blockSize:  512,
	}, logs
}

func vst3StateFor(t *testing.T, cfg config, params []stateParam, chunk []byte) []byte {
	t.Helper()
	return encodeWrapperState(wrapperState{
		Config:     cfg,
		HasInner:   len(chunk) > 0,
		InnerChunk: chunk,
		Params:     params,
	})
}

func TestSetStateRejectsStateForDifferentPlugin(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		cfg        config
		recorded   config
		params     []stateParam
		chunk      []byte
		wantInText []string
	}{
		{
			name:     "different path",
			cfg:      config{Plugin: "/opt/plugins/one.vst3", Name: "One"},
			recorded: config{Plugin: "/opt/plugins/two.vst3", Name: "Two", Vendor: "Mallory"},
			params:   []stateParam{{Index: 0, Value: 0.9}},
			chunk:    []byte{1, 2, 3},
			wantInText: []string{
				"/opt/plugins/two.vst3",
				"/opt/plugins/one.vst3",
			},
		},
		{
			name:     "different path with parent segments",
			cfg:      config{Plugin: "/opt/plugins/one.vst3"},
			recorded: config{Plugin: "/opt/plugins/other/../two.vst3"},
			params:   []stateParam{{Index: 0, Value: 0.9}},
			wantInText: []string{
				"/opt/plugins/other/../two.vst3",
			},
		},
		{
			name:     "same path with a different class id",
			cfg:      config{Plugin: "/opt/plugins/bundle.vst3", PluginID: "AAAAAAAA-BBBB"},
			recorded: config{Plugin: "/opt/plugins/bundle.vst3", PluginID: "CCCCCCCC-DDDD"},
			params:   []stateParam{{Index: 1, Value: 0.7}},
			chunk:    []byte{9, 8, 7},
			wantInText: []string{
				"CCCCCCCC-DDDD",
				"AAAAAAAA-BBBB",
			},
		},
		{
			name:     "class id recorded against an auto selected wrapper",
			cfg:      config{Plugin: "/opt/plugins/bundle.clap"},
			recorded: config{Plugin: "/opt/plugins/bundle.clap", PluginID: "com.example.Gain"},
			params:   []stateParam{{Index: 0, Value: 0.3}},
			wantInText: []string{
				"com.example.Gain",
			},
		},
		{
			name:     "unconfigured wrapper",
			cfg:      config{},
			recorded: config{Plugin: "/opt/plugins/two.vst3"},
			params:   []stateParam{{Index: 0, Value: 0.9}},
			chunk:    []byte{4, 5, 6},
			wantInText: []string{
				"/opt/plugins/two.vst3",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newStateTestHosted(2)
			b, logs := newStateTestBridge(t, tc.cfg, host)
			before := append([]float32(nil), host.params...)
			cfgBefore := b.cfg

			if b.SetState(vst3StateFor(t, tc.recorded, tc.params, tc.chunk)) {
				t.Fatal("SetState accepted a state for a different inner plugin")
			}

			if b.host != host {
				t.Fatalf("SetState replaced the hosted plugin")
			}
			if host.closes != 0 {
				t.Errorf("SetState closed the hosted plugin %d time(s)", host.closes)
			}
			if len(host.chunks) != 0 {
				t.Errorf("SetState applied a foreign inner chunk: %v", host.chunks)
			}
			for index := range before {
				if host.params[index] != before[index] {
					t.Errorf("parameter %d = %v, want the unchanged %v",
						index, host.params[index], before[index])
				}
			}
			if b.cfg != cfgBefore {
				t.Errorf("configuration = %+v, want the unchanged %+v", b.cfg, cfgBefore)
			}
			message := logs.String()
			if !strings.Contains(message, "refusing to restore state for a different inner plugin") {
				t.Fatalf("log = %q, want a refusal message", message)
			}
			for _, want := range tc.wantInText {
				if !strings.Contains(message, want) {
					t.Errorf("log = %q, want it to name %q", message, want)
				}
			}
			if strings.Contains(message, "cannot restore inner plugin state") {
				t.Errorf("log = %q, want no inner chunk restore attempt", message)
			}
		})
	}
}

func TestSetStateRejectsRelativePathForAnotherFile(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "one.vst3")
	if err := os.WriteFile(configured, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "two.vst3"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	host := newStateTestHosted(1)
	b, logs := newStateTestBridge(t, config{Plugin: configured}, host)
	if b.SetState(vst3StateFor(t, config{Plugin: "two.vst3"}, []stateParam{{Index: 0, Value: 0.5}}, nil)) {
		t.Fatal("SetState accepted a relative path for another file")
	}
	if host.params[0] != 0.1 {
		t.Errorf("parameter = %v, want the unchanged 0.1", host.params[0])
	}
	if !strings.Contains(logs.String(), "refusing to restore state") {
		t.Errorf("log = %q, want a refusal", logs.String())
	}
}

func TestSetStateAcceptsStateForConfiguredPlugin(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "inner.vst3")
	if err := os.WriteFile(configured, []byte("plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.vst3")
	if err := os.Symlink(configured, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	cases := []struct {
		name     string
		cfg      config
		recorded config
		chdir    bool
	}{
		{
			name:     "identical path",
			cfg:      config{Plugin: configured},
			recorded: config{Plugin: configured},
		},
		{
			name:     "path with redundant segments",
			cfg:      config{Plugin: configured},
			recorded: config{Plugin: filepath.Join(dir, ".", "inner.vst3")},
		},
		{
			name:     "symlink to the configured file",
			cfg:      config{Plugin: configured},
			recorded: config{Plugin: link},
		},
		{
			name:     "class id differs only by case",
			cfg:      config{Plugin: configured, PluginID: "AAAAAAAA-BBBB"},
			recorded: config{Plugin: configured, PluginID: "aaaaaaaa-bbbb"},
		},
		{
			name:     "state without a selection",
			cfg:      config{Plugin: configured},
			recorded: config{},
		},
		{
			name:     "state without a class id",
			cfg:      config{Plugin: configured, PluginID: "AAAAAAAA-BBBB"},
			recorded: config{Plugin: configured},
		},
		{
			name:     "relative state path",
			cfg:      config{Plugin: configured},
			recorded: config{Plugin: "inner.vst3"},
			chdir:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.chdir {
				t.Chdir(dir)
			}
			host := newStateTestHosted(3)
			b, logs := newStateTestBridge(t, tc.cfg, host)
			params := []stateParam{
				{ID: 100, Index: 0, Value: 0.25},
				{Index: 2, Value: 0.75},
			}
			chunk := []byte{0xDE, 0xAD, 0xBE, 0xEF}
			recorded := tc.recorded
			recorded.Name = "Restored"
			recorded.Vendor = "Restored Vendor"
			recorded.Product = "Restored Product"

			if !b.SetState(vst3StateFor(t, recorded, params, chunk)) {
				t.Fatalf("SetState rejected a state for the configured plugin: %q", logs.String())
			}

			if got := host.params[0]; got != 0.25 {
				t.Errorf("parameter 0 = %v, want 0.25", got)
			}
			if got := host.params[1]; got != 0.2 {
				t.Errorf("parameter 1 = %v, want the unchanged 0.2", got)
			}
			if got := host.params[2]; got != 0.75 {
				t.Errorf("parameter 2 = %v, want 0.75", got)
			}
			if len(host.chunks) != 1 {
				t.Fatalf("inner chunk calls = %d, want 1", len(host.chunks))
			}
			if !bytes.Equal(host.chunks[0], chunk) {
				t.Errorf("inner chunk = %v, want %v", host.chunks[0], chunk)
			}
			if host.chunkFlags[0] {
				t.Errorf("inner chunk was applied as a program chunk")
			}
			if b.cfg.Name != "Restored" || b.cfg.Vendor != "Restored Vendor" || b.cfg.Product != "Restored Product" {
				t.Errorf("display configuration = %+v, want the state values", b.cfg)
			}
			if b.cfg.Plugin != tc.cfg.Plugin || b.cfg.PluginID != tc.cfg.PluginID {
				t.Errorf("plugin selection = %q/%q, want %q/%q",
					b.cfg.Plugin, b.cfg.PluginID, tc.cfg.Plugin, tc.cfg.PluginID)
			}
			if b.host != host {
				t.Errorf("SetState replaced the hosted plugin")
			}
			if host.closes != 0 || host.resumes != 0 {
				t.Errorf("the hosted plugin was closed %d time(s) and resumed %d time(s)",
					host.closes, host.resumes)
			}
			if output := logs.String(); output != "" {
				t.Errorf("SetState logged %q, want no message", output)
			}
		})
	}
}

func TestSetStateRejectionKeepsTheRunningPlugin(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	b, _ := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, host)
	b.active = true
	b.editorOpen = true

	if b.SetState(vst3StateFor(t, config{Plugin: "/opt/plugins/two.vst3"}, []stateParam{{Index: 0, Value: 0.5}}, []byte{1})) {
		t.Fatal("SetState accepted a state for a different inner plugin")
	}
	if !b.active || !b.editorOpen {
		t.Errorf("SetState changed the active/editor state: active=%v editor=%v", b.active, b.editorOpen)
	}
	if b.host != host {
		t.Fatal("SetState replaced the hosted plugin")
	}
	if host.params[0] != 0.1 {
		t.Errorf("parameter = %v, want the unchanged 0.1", host.params[0])
	}
}

func TestSetStateRejectedWhenClosed(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(1)
	b, _ := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, host)
	b.closed.Store(true)

	if b.SetState(vst3StateFor(t, config{Plugin: "/opt/plugins/one.vst3"}, []stateParam{{Index: 0, Value: 0.5}}, nil)) {
		t.Fatal("SetState accepted a state on a closed bridge")
	}
	if host.params[0] != 0.1 {
		t.Errorf("parameter = %v, want the unchanged 0.1", host.params[0])
	}
}

// TestSetStateNeverLoadsFromState checks that a state chunk cannot make the
// bridge open a shared library. The bridge has no host yet, so any load would
// be caused by the state alone.
func TestSetStateNeverLoadsFromState(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	configured := filepath.Join(dir, "missing.vst3")
	foreign := filepath.Join(dir, "foreign.vst3")
	if err := os.WriteFile(foreign, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}

	b, logs := newStateTestBridge(t, config{Plugin: configured}, nil)
	if b.SetState(vst3StateFor(t, config{Plugin: foreign}, []stateParam{{Index: 0, Value: 0.5}}, nil)) {
		t.Fatal("SetState accepted a state for a different inner plugin")
	}
	if b.host != nil {
		t.Fatalf("SetState opened a plugin from the state: %T", b.host)
	}
	if !strings.Contains(logs.String(), "refusing to restore state") {
		t.Errorf("log = %q, want a refusal", logs.String())
	}

	// A matching state may initialize the configured plugin, which is missing
	// here. The wrapper keeps a pass-through instance for safety, but the
	// load failure must be reported instead of claiming the state was restored
	// (V3-05).
	logs.Reset()
	if b.SetState(vst3StateFor(t, config{Plugin: configured}, []stateParam{{Index: 0, Value: 0.5}}, nil)) {
		t.Fatal("SetState reported success after the configured inner plugin failed to load")
	}
	if b.host == nil {
		t.Fatal("SetState did not initialize the configured plugin")
	}
	if name := b.host.Describe().Name; !strings.Contains(name, "load failed") {
		t.Errorf("hosted plugin = %q, want the pass-through instance", name)
	}
	message := logs.String()
	if !strings.Contains(message, "cannot restore wrapper state") {
		t.Errorf("log = %q, want the load failure", message)
	}
	if strings.Contains(message, foreign) {
		t.Errorf("log = %q, want no attempt to open the foreign path", message)
	}
}

func TestGetStateRecordsTheConfiguredSelection(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	host.params[0] = 0.4
	b, _ := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3", PluginID: "abc", Name: "One"}, host)

	state, err := decodeWrapperState(b.GetState())
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if state.Config.Plugin != "/opt/plugins/one.vst3" || state.Config.PluginID != "abc" {
		t.Errorf("state selection = %q/%q", state.Config.Plugin, state.Config.PluginID)
	}
	if len(state.Params) != 2 || state.Params[0].Value != 0.4 {
		t.Errorf("state params = %+v", state.Params)
	}
	if !state.HasInner || !bytes.Equal(state.InnerChunk, []byte{0xC0, 0xFF, 0xEE}) {
		t.Errorf("state inner = %v (%v)", state.InnerChunk, state.HasInner)
	}
}

func TestGetStateWithoutHostRecordsTheSelection(t *testing.T) {
	t.Parallel()
	b, _ := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, nil)
	state, err := decodeWrapperState(b.GetState())
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if state.Config.Plugin != "/opt/plugins/one.vst3" {
		t.Errorf("state selection = %q", state.Config.Plugin)
	}
	if len(state.Params) != 0 {
		t.Errorf("state params = %+v, want none", state.Params)
	}
	// GetState initializes the configured plugin when the host is not open
	// yet; the path in the state must never take part in that.
	if b.host == nil {
		t.Fatal("GetState did not initialize the configured plugin")
	}
	if name := b.host.Describe().Name; !strings.Contains(name, "load failed") {
		t.Errorf("hosted plugin = %q, want the pass-through instance", name)
	}
}

type completeStateHosted struct {
	*stateTestHosted
	state        []byte
	stateErr     error
	setStateErr  error
	stateCalls   int
	setStateCall int
}

func (h *completeStateHosted) CanSaveState() bool    { return true }
func (h *completeStateHosted) CanRestoreState() bool { return true }

func (h *completeStateHosted) State() ([]byte, error) {
	h.stateCalls++
	return append([]byte(nil), h.state...), h.stateErr
}

func (h *completeStateHosted) SetState(data []byte) error {
	h.setStateCall++
	if h.setStateErr != nil {
		return h.setStateErr
	}
	h.state = append([]byte(nil), data...)
	return nil
}

func TestGetStatePrefersCompleteState(t *testing.T) {
	t.Parallel()
	base := newStateTestHosted(1)
	host := &completeStateHosted{stateTestHosted: base, state: []byte("complete-state")}
	b, _ := newStateTestBridge(t, config{Plugin: "/plugins/complete.vst3"}, base)
	b.host = host

	state, err := decodeWrapperState(b.GetState())
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if !bytes.Equal(state.InnerChunk, []byte("complete-state")) {
		t.Errorf("inner state = %q, want the complete state", state.InnerChunk)
	}
	if host.stateCalls != 1 {
		t.Errorf("State calls = %d, want 1", host.stateCalls)
	}
	if len(base.chunks) != 0 {
		t.Errorf("legacy GetChunk was used: %+v", base.chunks)
	}
}

func TestSetStatePrefersCompleteStateAndFallsBack(t *testing.T) {
	t.Parallel()
	base := newStateTestHosted(1)
	host := &completeStateHosted{stateTestHosted: base}
	b, _ := newStateTestBridge(t, config{Plugin: "/plugins/complete.vst3"}, base)
	b.host = host
	data := vst3StateFor(t, config{Plugin: "/plugins/complete.vst3"}, nil, []byte("complete-state"))

	if !b.SetState(data) {
		t.Fatal("SetState rejected a matching state")
	}
	if host.setStateCall != 1 {
		t.Errorf("SetState calls = %d, want 1", host.setStateCall)
	}
	if len(base.chunks) != 0 {
		t.Errorf("SetState success also used the legacy path: %+v", base.chunks)
	}

	host.setStateErr = errors.New("complete state rejected")
	if !b.SetState(data) {
		t.Fatal("SetState did not fall back to the legacy chunk")
	}
	if len(base.chunks) != 1 || !bytes.Equal(base.chunks[0], []byte("complete-state")) {
		t.Errorf("legacy fallback = %+v, want the inner chunk", base.chunks)
	}
}

func TestSetStateRestoresParametersByStableID(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(3)
	b, logs := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, host)
	ok := b.SetState(vst3StateFor(t, config{Plugin: "/opt/plugins/one.vst3"}, []stateParam{
		// The ID wins over the recorded index (X-15).
		{ID: 102, Index: 0, Value: 0.5},
		// An unknown ID falls back to the index.
		{ID: 999, Index: 1, Value: 0.25},
		// VST2 parameters have no ID and are restored by index.
		{Index: 0, Value: 0.75},
	}, nil))
	if !ok {
		t.Fatalf("SetState rejected the state: %s", logs.String())
	}
	if got := host.params[2]; got != 0.5 {
		t.Errorf("parameter 2 = %v, want the value restored by ID (0.5)", got)
	}
	if got := host.params[1]; got != 0.25 {
		t.Errorf("parameter 1 = %v, want the index fallback (0.25)", got)
	}
	if got := host.params[0]; got != 0.75 {
		t.Errorf("parameter 0 = %v, want the index restore (0.75)", got)
	}
	if output := logs.String(); output != "" {
		t.Errorf("SetState logged %q, want no message", output)
	}
}

func TestSetStateFallsBackToIndexForDuplicateIDs(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(3)
	host.infos[0].ID = 100
	host.infos[1].ID = 100
	b, logs := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, host)
	ok := b.SetState(vst3StateFor(t, config{Plugin: "/opt/plugins/one.vst3"}, []stateParam{
		{ID: 100, Index: 2, Value: 0.5},
	}, nil))
	if !ok {
		t.Fatalf("SetState rejected the state: %s", logs.String())
	}
	if got := host.params[2]; got != 0.5 {
		t.Errorf("parameter 2 = %v, want the index fallback (0.5)", got)
	}
	if got := host.params[0]; got != 0.1 {
		t.Errorf("parameter 0 = %v, want the unchanged 0.1 for an ambiguous ID", got)
	}
}

func TestSetStateSkipsOutOfRangeParameterIndexes(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	b, logs := newStateTestBridge(t, config{Plugin: "/opt/plugins/one.vst3"}, host)
	ok := b.SetState(vst3StateFor(t, config{Plugin: "/opt/plugins/one.vst3"}, []stateParam{
		{Index: 0xFFFFFFFF, Value: 0.5},
	}, nil))
	if !ok {
		t.Fatalf("SetState rejected the state: %s", logs.String())
	}
	if got := host.params[0]; got != 0.1 {
		t.Errorf("parameter 0 = %v, want the unchanged 0.1", got)
	}
	if got := host.params[1]; got != 0.2 {
		t.Errorf("parameter 1 = %v, want the unchanged 0.2", got)
	}
}
