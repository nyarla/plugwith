package vst2plugin

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// stateTestHosted records the calls setChunk makes. The embedded Hosted
// interface is nil and only the methods setChunk needs have a stub, so a
// regression that starts reloading or probing fails on an assertion (or
// panics on a method without a stub) instead of silently passing.
type stateTestHosted struct {
	pluginhost.Hosted
	params     []float32
	infos      []pluginhost.ParamInfo
	chunks     [][]byte
	chunkFlags []bool
	closes     int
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
	return nil
}

func (h *stateTestHosted) Close() error {
	h.closes++
	return nil
}

// The lifecycle methods below are no-ops so that a regression which starts
// re-opening or suspending the inner plugin fails on an assertion instead of
// panicking on the nil embedded interface. The current rejection path returns
// before them, so they are a preventive stub for future reload paths.

func (h *stateTestHosted) CloseEditor() {}

func (h *stateTestHosted) Suspend() {}

func (h *stateTestHosted) Describe() pluginhost.Description {
	return pluginhost.Description{Name: "State Test"}
}

func newStateTestPlugin(cfg config, host *stateTestHosted) *Plugin {
	return &Plugin{
		logger:     log.New(io.Discard, "", 0),
		cfg:        cfg,
		host:       host,
		sampleRate: 48000,
		blockSize:  512,
	}
}

func lastReportedError(p *Plugin) string {
	p.errorMu.Lock()
	defer p.errorMu.Unlock()
	return p.lastError
}

func stateFor(t *testing.T, cfg config, params []stateParam, chunk []byte) []byte {
	t.Helper()
	return encodeWrapperState(wrapperState{
		Config:     cfg,
		HasInner:   len(chunk) > 0,
		InnerChunk: chunk,
		Params:     params,
	})
}

func TestSetChunkRejectsStateForDifferentPlugin(t *testing.T) {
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
			cfg:      config{Plugin: "/opt/plugins/one.so", Name: "One"},
			recorded: config{Plugin: "/opt/plugins/two.so", Name: "Two", Vendor: "Mallory"},
			params:   []stateParam{{Index: 0, Value: 0.9}},
			chunk:    []byte{1, 2, 3},
			wantInText: []string{
				"/opt/plugins/two.so",
				"/opt/plugins/one.so",
			},
		},
		{
			name:     "different path with parent segments",
			cfg:      config{Plugin: "/opt/plugins/one.so"},
			recorded: config{Plugin: "/opt/plugins/other/../two.so"},
			params:   []stateParam{{Index: 0, Value: 0.9}},
			wantInText: []string{
				"/opt/plugins/other/../two.so",
			},
		},
		{
			name:     "same path with a different class id",
			cfg:      config{Plugin: "/opt/plugins/bundle.vst3", PluginID: "com.example.Gain"},
			recorded: config{Plugin: "/opt/plugins/bundle.vst3", PluginID: "com.example.Other"},
			params:   []stateParam{{Index: 1, Value: 0.7}},
			chunk:    []byte{9, 8, 7},
			wantInText: []string{
				"com.example.Other",
				"com.example.Gain",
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
			recorded: config{Plugin: "/opt/plugins/two.so"},
			params:   []stateParam{{Index: 0, Value: 0.9}},
			chunk:    []byte{4, 5, 6},
			wantInText: []string{
				"/opt/plugins/two.so",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newStateTestHosted(2)
			p := newStateTestPlugin(tc.cfg, host)
			before := append([]float32(nil), host.params...)
			cfgBefore := p.cfg

			p.setChunk(false, stateFor(t, tc.recorded, tc.params, tc.chunk))

			if p.host != host {
				t.Fatalf("setChunk replaced the hosted plugin")
			}
			if host.closes != 0 {
				t.Errorf("setChunk closed the hosted plugin %d time(s)", host.closes)
			}
			if len(host.chunks) != 0 {
				t.Errorf("setChunk applied a foreign inner chunk: %v", host.chunks)
			}
			for index := range before {
				if host.params[index] != before[index] {
					t.Errorf("parameter %d = %v, want the unchanged %v",
						index, host.params[index], before[index])
				}
			}
			if p.cfg != cfgBefore {
				t.Errorf("configuration = %+v, want the unchanged %+v", p.cfg, cfgBefore)
			}
			message := lastReportedError(p)
			if !strings.Contains(message, "refusing to restore state for a different inner plugin") {
				t.Fatalf("error = %q, want a refusal message", message)
			}
			for _, want := range tc.wantInText {
				if !strings.Contains(message, want) {
					t.Errorf("error = %q, want it to name %q", message, want)
				}
			}
			if strings.Contains(message, "cannot restore inner plugin state") {
				t.Errorf("error = %q, want no inner chunk restore attempt", message)
			}
		})
	}
}

func TestSetChunkRejectsRelativePathForAnotherFile(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "one.so")
	if err := os.WriteFile(configured, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "two.so"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	host := newStateTestHosted(1)
	p := newStateTestPlugin(config{Plugin: configured}, host)
	p.setChunk(false, stateFor(t, config{Plugin: "two.so"}, []stateParam{{Index: 0, Value: 0.5}}, nil))

	if host.params[0] != 0.1 {
		t.Errorf("parameter = %v, want the unchanged 0.1", host.params[0])
	}
	if !strings.Contains(lastReportedError(p), "refusing to restore state") {
		t.Errorf("error = %q, want a refusal", lastReportedError(p))
	}
}

func TestSetChunkAcceptsStateForConfiguredPlugin(t *testing.T) {
	dir := t.TempDir()
	configured := filepath.Join(dir, "inner.so")
	if err := os.WriteFile(configured, []byte("plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.so")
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
			recorded: config{Plugin: filepath.Join(dir, ".", "inner.so")},
		},
		{
			name:     "symlink to the configured file",
			cfg:      config{Plugin: configured},
			recorded: config{Plugin: link},
		},
		{
			name:     "class id differs only by case",
			cfg:      config{Plugin: configured, PluginID: "com.example.Gain"},
			recorded: config{Plugin: configured, PluginID: "COM.EXAMPLE.GAIN"},
		},
		{
			name:     "state without a selection",
			cfg:      config{Plugin: configured},
			recorded: config{},
		},
		{
			name:     "state without a class id",
			cfg:      config{Plugin: configured, PluginID: "com.example.Gain"},
			recorded: config{Plugin: configured},
		},
		{
			name:     "relative state path",
			cfg:      config{Plugin: configured},
			recorded: config{Plugin: "inner.so"},
			chdir:    true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.chdir {
				t.Chdir(dir)
			}
			host := newStateTestHosted(3)
			p := newStateTestPlugin(tc.cfg, host)
			params := []stateParam{
				{ID: 100, Index: 0, Value: 0.25},
				{Index: 2, Value: 0.75},
			}
			chunk := []byte{0xDE, 0xAD, 0xBE, 0xEF}
			recorded := tc.recorded
			recorded.Name = "Restored"
			recorded.Vendor = "Restored Vendor"
			recorded.Product = "Restored Product"

			p.setChunk(true, stateFor(t, recorded, params, chunk))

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
			if !host.chunkFlags[0] {
				t.Errorf("inner chunk was applied as a non-program chunk")
			}
			if p.cfg.Name != "Restored" || p.cfg.Vendor != "Restored Vendor" || p.cfg.Product != "Restored Product" {
				t.Errorf("display configuration = %+v, want the state values", p.cfg)
			}
			if p.cfg.Plugin != tc.cfg.Plugin || p.cfg.PluginID != tc.cfg.PluginID {
				t.Errorf("plugin selection = %q/%q, want %q/%q",
					p.cfg.Plugin, p.cfg.PluginID, tc.cfg.Plugin, tc.cfg.PluginID)
			}
			if message := lastReportedError(p); message != "" {
				t.Errorf("error = %q, want none", message)
			}
			if host.closes != 0 {
				t.Errorf("the hosted plugin was closed %d time(s)", host.closes)
			}
		})
	}
}

func TestSetChunkRejectionKeepsTheRunningPlugin(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so"}, host)
	p.active = true
	p.editorOpen = true

	p.setChunk(false, stateFor(t, config{Plugin: "/opt/plugins/two.so"}, []stateParam{{Index: 0, Value: 0.5}}, []byte{1}))

	if !p.active || !p.editorOpen {
		t.Errorf("setChunk changed the active/editor state: active=%v editor=%v", p.active, p.editorOpen)
	}
	if p.host != host {
		t.Fatal("setChunk replaced the hosted plugin")
	}
	if host.params[0] != 0.1 {
		t.Errorf("parameter = %v, want the unchanged 0.1", host.params[0])
	}
	if strings.Contains(lastReportedError(p), "while it is running") {
		t.Errorf("error = %q, want a selection refusal, not a running-plugin error", lastReportedError(p))
	}
}

func TestGetChunkRecordsTheConfiguredSelection(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so", PluginID: "abc", Name: "One"}, host)
	host.params[0] = 0.4

	length := p.getChunk(false, nil)
	if length != 0 {
		t.Fatalf("getChunk with a nil pointer = %d, want 0", length)
	}

	// getChunk allocates C memory, so copy the buffer through the same path
	// the VST2 shim uses and release it again.
	chunk, n := p.getChunkBytes(false)
	state, err := decodeWrapperState(chunk)
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if n != len(chunk) {
		t.Fatalf("length = %d, want %d", n, len(chunk))
	}
	if state.Config.Plugin != "/opt/plugins/one.so" || state.Config.PluginID != "abc" {
		t.Errorf("state selection = %q/%q", state.Config.Plugin, state.Config.PluginID)
	}
	if len(state.Params) != 2 || state.Params[0].Value != 0.4 {
		t.Errorf("state params = %+v", state.Params)
	}
	if !state.HasInner || !bytes.Equal(state.InnerChunk, []byte{0xC0, 0xFF, 0xEE}) {
		t.Errorf("state inner = %v (%v)", state.InnerChunk, state.HasInner)
	}
}

// getChunkBytes copies the C buffer getChunk returns into Go memory and frees
// it again, mirroring what the VST2 shim does with the pointer.
func (p *Plugin) getChunkBytes(isProgram bool) ([]byte, int) {
	var ptr unsafe.Pointer
	length := p.getChunk(isProgram, unsafe.Pointer(&ptr))
	if length <= 0 || ptr == nil {
		return nil, int(length)
	}
	data := make([]byte, int(length))
	copy(data, unsafe.Slice((*byte)(ptr), int(length)))
	freeCPointer(ptr)
	return data, int(length)
}

func TestSetChunkRoundTripThroughGetChunk(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so", Name: "One"}, host)
	host.params[0] = 0.4

	chunk, _ := p.getChunkBytes(true)
	host.params[0] = 0.9
	p.setChunk(true, chunk)

	if got := host.params[0]; got != 0.4 {
		t.Errorf("parameter after the round trip = %v, want 0.4", got)
	}
	if len(host.chunks) != 1 || !host.chunkFlags[0] {
		t.Errorf("chunk application = %v (flags %v), want one program chunk", host.chunks, host.chunkFlags)
	}
}

// newWrapperPluginForTest creates a wrapper instance that loads path, the way
// a VST2 host does through VSTPluginMain.
func newWrapperPluginForTest(t *testing.T, path string) *Plugin {
	t.Helper()
	t.Setenv("PLUGWITH_VST2_PLUGIN", path)
	t.Setenv("PLUGWITH_VST2_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST2_CONFIG", "")
	t.Setenv("PLUGWITH_VST2_NAME", "")
	t.Setenv("PLUGWITH_VST2_VENDOR", "")
	t.Setenv("PLUGWITH_VST2_PRODUCT", "")

	pointer := createPlugin(0)
	if pointer == nil {
		t.Fatal("createPlugin returned nil")
	}
	value, ok := pluginMap.Load(uintptr(pointer))
	if !ok {
		t.Fatal("createPlugin did not register the wrapper")
	}
	plugin := value.(*Plugin)
	t.Cleanup(func() {
		plugin.dispatch(opClose, 0, 0, nil, 0)
	})
	return plugin
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestSetChunkDoesNotLoadAnotherPlugin exercises the real VST2 loader. A state
// chunk that names another plugin must not replace or re-open the plugin the
// wrapper was configured with.
func TestSetChunkDoesNotLoadAnotherPlugin(t *testing.T) {
	source := buildVST2Fixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, filepath.Base(source))
	copyFile(t, source, path)

	other := filepath.Join(dir, "other.so")
	copyFile(t, source, other)
	junk := filepath.Join(dir, "not-a-plugin.so")
	if err := os.WriteFile(junk, []byte("not a shared library"), 0o644); err != nil {
		t.Fatal(err)
	}

	plugin := newWrapperPluginForTest(t, path)
	var logs bytes.Buffer
	plugin.logger = log.New(&logs, "", 0)
	if plugin.getParam(0) != 0.5 {
		t.Fatalf("initial parameter = %v, want 0.5", plugin.getParam(0))
	}
	host := plugin.host

	for _, foreign := range []struct {
		name string
		path string
	}{
		{name: "another plugin", path: other},
		{name: "not a plugin", path: junk},
		{name: "missing plugin", path: filepath.Join(dir, "missing.so")},
	} {
		t.Run(foreign.name, func(t *testing.T) {
			plugin.setChunk(false, stateFor(t, config{
				Plugin:  foreign.path,
				Name:    "Hijacked",
				Vendor:  "Mallory",
				Product: "Payload",
			}, []stateParam{{Index: 0, Value: 0.9}, {Index: 1, Value: 0.9}}, []byte{1, 2, 3}))

			if plugin.host != host {
				t.Fatalf("the wrapper replaced the inner plugin instance")
			}
			if plugin.cfg.Plugin != path {
				t.Errorf("configured plugin = %q, want %q", plugin.cfg.Plugin, path)
			}
			if plugin.cfg.Name != "" || plugin.cfg.Vendor != "" || plugin.cfg.Product != "" {
				t.Errorf("display configuration = %+v, want the unchanged empty values", plugin.cfg)
			}
			if got := plugin.getParam(0); got != 0.5 {
				t.Errorf("parameter 0 = %v, want the unchanged 0.5", got)
			}
			if got := plugin.getParam(1); got != 1 {
				t.Errorf("parameter 1 = %v, want the unchanged 1", got)
			}
			if plugin.effect.numParams != 2 {
				t.Errorf("effect parameter count = %d, want 2", plugin.effect.numParams)
			}
			message := lastReportedError(plugin)
			if !strings.Contains(message, "refusing to restore state for a different inner plugin") {
				t.Fatalf("error = %q, want a refusal", message)
			}
			if !strings.Contains(message, foreign.path) {
				t.Errorf("error = %q, want it to name %q", message, foreign.path)
			}
			if strings.Contains(message, "cannot reopen") || strings.Contains(message, "cannot load") {
				t.Errorf("error = %q, want no load attempt", message)
			}
		})
	}

	// A state recorded by this wrapper still restores parameters.
	logs.Reset()
	plugin.setChunk(false, stateFor(t, config{Plugin: path}, []stateParam{{Index: 0, Value: 0.25}}, nil))
	if got := plugin.getParam(0); got != 0.25 {
		t.Errorf("parameter after a matching restore = %v, want 0.25", got)
	}
	if output := logs.String(); output != "" {
		t.Errorf("a matching state logged %q, want no message", output)
	}
	if plugin.host != host {
		t.Fatalf("a matching state replaced the inner plugin instance")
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

func TestGetChunkPrefersCompleteState(t *testing.T) {
	t.Parallel()
	base := newStateTestHosted(1)
	host := &completeStateHosted{stateTestHosted: base, state: []byte("complete-state")}
	plugin := newStateTestPlugin(config{Plugin: "/plugins/complete.so"}, base)
	plugin.host = host

	var chunk unsafe.Pointer
	length := plugin.getChunk(false, unsafe.Pointer(&chunk))
	if length <= 0 || chunk == nil {
		t.Fatalf("getChunk = %d (%v)", length, chunk)
	}
	data := make([]byte, int(length))
	copy(data, unsafe.Slice((*byte)(chunk), int(length)))
	freeCPointer(chunk)
	state, err := decodeWrapperState(data)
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

func TestSetChunkPrefersCompleteStateAndFallsBack(t *testing.T) {
	t.Parallel()
	base := newStateTestHosted(1)
	host := &completeStateHosted{stateTestHosted: base}
	plugin := newStateTestPlugin(config{Plugin: "/plugins/complete.so"}, base)
	plugin.host = host
	data := stateFor(t, config{Plugin: "/plugins/complete.so"}, nil, []byte("complete-state"))

	plugin.setChunk(false, data)
	if host.setStateCall != 1 {
		t.Errorf("SetState calls = %d, want 1", host.setStateCall)
	}
	if len(base.chunks) != 0 {
		t.Errorf("SetState success also used the legacy path: %+v", base.chunks)
	}

	host.setStateErr = fmt.Errorf("%w: not an envelope", pluginhost.ErrStateFormat)
	plugin.setChunk(false, data)
	if len(base.chunks) != 1 || !bytes.Equal(base.chunks[0], []byte("complete-state")) {
		t.Errorf("legacy fallback = %+v, want the inner chunk", base.chunks)
	}
}

func TestSetChunkDoesNotFallBackForChunkFailures(t *testing.T) {
	t.Parallel()
	base := newStateTestHosted(1)
	host := &completeStateHosted{stateTestHosted: base}
	plugin := newStateTestPlugin(config{Plugin: "/plugins/complete.so"}, base)
	plugin.host = host
	data := stateFor(t, config{Plugin: "/plugins/complete.so"}, nil, []byte("complete-state"))

	host.setStateErr = errors.New("inner chunk rejected")
	plugin.setChunk(false, data)
	if len(base.chunks) != 0 {
		t.Errorf("a decoded chunk failure used the legacy path: %+v", base.chunks)
	}
	if message := lastReportedError(plugin); !strings.Contains(message, "cannot restore inner plugin state") {
		t.Errorf("error = %q, want a chunk restore failure", message)
	}
}

func TestSetChunkRestoresParametersByStableID(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(3)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so"}, host)
	p.setChunk(false, stateFor(t, config{Plugin: "/opt/plugins/one.so"}, []stateParam{
		// The ID wins over the recorded index (X-15).
		{ID: 102, Index: 0, Value: 0.5},
		// An unknown ID falls back to the index.
		{ID: 999, Index: 1, Value: 0.25},
		// VST2 parameters have no ID and are restored by index.
		{Index: 0, Value: 0.75},
	}, nil))

	if got := host.params[2]; got != 0.5 {
		t.Errorf("parameter 2 = %v, want the value restored by ID (0.5)", got)
	}
	if got := host.params[1]; got != 0.25 {
		t.Errorf("parameter 1 = %v, want the index fallback (0.25)", got)
	}
	if got := host.params[0]; got != 0.75 {
		t.Errorf("parameter 0 = %v, want the index restore (0.75)", got)
	}
	if message := lastReportedError(p); message != "" {
		t.Errorf("setChunk reported %q, want no message", message)
	}
}

func TestSetChunkFallsBackToIndexForDuplicateIDs(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(3)
	host.infos[0].ID = 100
	host.infos[1].ID = 100
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so"}, host)
	p.setChunk(false, stateFor(t, config{Plugin: "/opt/plugins/one.so"}, []stateParam{
		{ID: 100, Index: 2, Value: 0.5},
	}, nil))

	if got := host.params[2]; got != 0.5 {
		t.Errorf("parameter 2 = %v, want the index fallback (0.5)", got)
	}
	if got := host.params[0]; got != 0.1 {
		t.Errorf("parameter 0 = %v, want the unchanged 0.1 for an ambiguous ID", got)
	}
}

func TestSetChunkSkipsOutOfRangeParameterIndexes(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so"}, host)
	p.setChunk(false, stateFor(t, config{Plugin: "/opt/plugins/one.so"}, []stateParam{
		{Index: 0xFFFFFFFF, Value: 0.5},
	}, nil))

	if got := host.params[0]; got != 0.1 {
		t.Errorf("parameter 0 = %v, want the unchanged 0.1", got)
	}
	if got := host.params[1]; got != 0.2 {
		t.Errorf("parameter 1 = %v, want the unchanged 0.2", got)
	}
}
