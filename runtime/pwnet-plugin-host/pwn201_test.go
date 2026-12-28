package pwnetpluginhost

import (
	"fmt"
	"math"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
	runtimepluginhost "github.com/nyarla/plugwith/runtime/pluginhost"
)

func TestPluginInstanceParamAPIAllFormats(t *testing.T) {
	requireNativeFormatFixtures(t)

	clapPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.BuildVariant("plugin")
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}

	cases := []struct {
		name          string
		format        string
		path          string
		count         int
		firstID       string
		targetIndex   int
		targetID      string
		readOnlyID    string
		firstName     string
		firstUnit     string
		firstModule   string
		firstStep     int
		firstDisplay  string
		targetDisplay string
	}{
		{
			name:          "clap",
			format:        netpluginhost.PluginFormatCLAP,
			path:          clapPath,
			count:         10,
			firstID:       "id:1",
			targetIndex:   0,
			targetID:      "id:1",
			readOnlyID:    "id:3",
			firstName:     "Gain",
			firstUnit:     "",
			firstModule:   "Main",
			firstStep:     0,
			firstDisplay:  "+0.00 dB",
			targetDisplay: "-10.00 dB",
		},
		{
			name:          "vst2",
			format:        netpluginhost.PluginFormatVST2,
			path:          vst2Path,
			count:         2,
			firstID:       "index:0",
			targetIndex:   0,
			targetID:      "index:0",
			firstName:     "Gain",
			firstUnit:     "dB",
			firstStep:     100,
			firstDisplay:  "0.50",
			targetDisplay: "0.25",
		},
		{
			name:          "vst3",
			format:        netpluginhost.PluginFormatVST3,
			path:          vst3Path,
			count:         4,
			firstID:       "id:0",
			targetIndex:   0,
			targetID:      "id:0",
			readOnlyID:    "id:3",
			firstName:     "Gain",
			firstUnit:     "dB",
			firstStep:     100,
			firstDisplay:  "+50.00",
			targetDisplay: "+25.00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, tc.path)
			cfg.PluginFormat = tc.format
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			defer func() {
				if err := instance.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()

			params, perr := instance.ListParams()
			if perr != nil {
				t.Fatalf("ListParams: %v", perr)
			}
			if len(params) != tc.count {
				t.Fatalf("ListParams len = %d, want %d: %+v", len(params), tc.count, params)
			}
			for index, param := range params {
				if param.Index != index {
					t.Fatalf("ListParams[%d].Index = %d, want %d", index, param.Index, index)
				}
			}
			first := params[0]
			if first.ParameterID != tc.firstID || first.Name != tc.firstName ||
				first.Unit != tc.firstUnit || first.Module != tc.firstModule ||
				first.StepCount != tc.firstStep || !first.Automatable || first.ReadOnly {
				t.Fatalf("ListParams[0] = %+v", first)
			}
			if math.Abs(first.Value-0.5) > 1e-6 || math.Abs(first.DefaultValue-0.5) > 1e-6 {
				t.Fatalf("ListParams[0] value/default = %v/%v, want 0.5/0.5", first.Value, first.DefaultValue)
			}
			if first.Display != tc.firstDisplay {
				t.Fatalf("ListParams[0].Display = %q, want %q", first.Display, tc.firstDisplay)
			}

			indexZero := tc.targetIndex
			gotByIndex, perr := instance.GetParam(&indexZero, "")
			if perr != nil {
				t.Fatalf("GetParam(index): %v", perr)
			}
			gotByID, perr := instance.GetParam(nil, tc.targetID)
			if perr != nil {
				t.Fatalf("GetParam(id): %v", perr)
			}
			gotBoth, perr := instance.GetParam(&indexZero, tc.targetID)
			if perr != nil {
				t.Fatalf("GetParam(index+id): %v", perr)
			}
			for label, got := range map[string]netpluginhost.ParamValue{
				"index": gotByIndex, "id": gotByID, "both": gotBoth,
			} {
				if got.Index != tc.targetIndex || got.ParameterID != tc.targetID ||
					math.Abs(got.Value-0.5) > 1e-6 || got.Display != tc.firstDisplay {
					t.Fatalf("GetParam(%s) = %+v", label, got)
				}
			}

			// Setting the same value is allowed and returns the resulting value.
			same, perr := instance.SetParam(nil, tc.targetID, 0.5)
			if perr != nil {
				t.Fatalf("SetParam(same value): %v", perr)
			}
			if math.Abs(same.Value-0.5) > 1e-6 || same.Display != tc.firstDisplay {
				t.Fatalf("SetParam(same value) = %+v", same)
			}

			set, perr := instance.SetParam(nil, tc.targetID, 0.25)
			if perr != nil {
				t.Fatalf("SetParam: %v", perr)
			}
			if set.Index != tc.targetIndex || set.ParameterID != tc.targetID ||
				math.Abs(set.Value-0.25) > 1e-6 || set.Display != tc.targetDisplay {
				t.Fatalf("SetParam = %+v, want value 0.25 display %q", set, tc.targetDisplay)
			}
			reloaded, perr := instance.GetParam(nil, tc.targetID)
			if perr != nil {
				t.Fatalf("GetParam after set: %v", perr)
			}
			if math.Abs(reloaded.Value-0.25) > 1e-6 || reloaded.Display != tc.targetDisplay {
				t.Fatalf("GetParam after set = %+v, want value 0.25 display %q", reloaded, tc.targetDisplay)
			}
			params, perr = instance.ListParams()
			if perr != nil {
				t.Fatalf("ListParams after set: %v", perr)
			}
			updated := params[tc.targetIndex]
			if math.Abs(updated.Value-0.25) > 1e-6 || updated.Display != tc.targetDisplay {
				t.Fatalf("ListParams after set = %+v, want value 0.25 display %q", updated, tc.targetDisplay)
			}

			if tc.readOnlyID != "" {
				if _, perr := instance.SetParam(nil, tc.readOnlyID, 0.5); perr == nil ||
					perr.Code != proto.ErrorCodeParameterReadOnly {
					t.Fatalf("SetParam(read-only) error = %v, want parameter_read_only", perr)
				}
			}
		})
	}
}

func TestPluginInstanceParamValidationErrors(t *testing.T) {
	requireNativeFormatFixtures(t)

	clapPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	clap, err := NewPluginInstance(pluginTestConfig(t, clapPath))
	if err != nil {
		t.Fatalf("NewPluginInstance(CLAP): %v", err)
	}
	defer func() {
		if err := clap.Close(); err != nil {
			t.Errorf("Close(CLAP): %v", err)
		}
	}()

	indexZero := 0
	indexOne := 1
	indexNegative := -1
	indexUnknown := 999

	checkError := func(name string, perr *proto.Error, want proto.ErrorCode) {
		t.Helper()
		if perr == nil || perr.Code != want {
			t.Fatalf("%s error = %v, want %s", name, perr, want)
		}
	}

	_, perr := clap.GetParam(nil, "")
	checkError("GetParam missing selector", perr, proto.ErrorCodeInvalidMessage)
	_, perr = clap.GetParam(&indexNegative, "")
	checkError("GetParam negative index", perr, proto.ErrorCodeInvalidMessage)
	for _, id := range []string{"gain", "id:", "id:01", "id:4294967296", "index:0x1"} {
		_, perr = clap.GetParam(nil, id)
		checkError("GetParam malformed "+id, perr, proto.ErrorCodeInvalidMessage)
	}
	_, perr = clap.GetParam(nil, "id:999")
	checkError("GetParam unknown id", perr, proto.ErrorCodeParameterNotFound)
	_, perr = clap.GetParam(&indexUnknown, "")
	checkError("GetParam unknown index", perr, proto.ErrorCodeParameterNotFound)
	_, perr = clap.GetParam(&indexZero, "index:0")
	checkError("GetParam wrong namespace", perr, proto.ErrorCodeParameterNotFound)
	_, perr = clap.GetParam(&indexZero, "id:2")
	checkError("GetParam mismatched selectors", perr, proto.ErrorCodeInvalidMessage)
	if got, perr := clap.GetParam(&indexZero, "id:1"); perr != nil || got.ParameterID != "id:1" {
		t.Fatalf("GetParam matching selectors = %+v, %v", got, perr)
	}

	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.001, 1.001} {
		_, perr = clap.SetParam(nil, "id:1", value)
		checkError(fmt.Sprintf("SetParam value %v", value), perr, proto.ErrorCodeInvalidParameterValue)
	}
	_, perr = clap.SetParam(nil, "id:1", 0.5)
	if perr != nil {
		t.Fatalf("SetParam valid: %v", perr)
	}
	_, perr = clap.SetParam(nil, "id:999", 0.5)
	checkError("SetParam unknown id", perr, proto.ErrorCodeParameterNotFound)
	_, perr = clap.SetParam(&indexOne, "id:1", 0.5)
	checkError("SetParam mismatched selectors", perr, proto.ErrorCodeInvalidMessage)
	_, perr = clap.SetParam(nil, "id:3", 0.5)
	checkError("SetParam read-only", perr, proto.ErrorCodeParameterReadOnly)

	vst2Path, err := vst2fixture.BuildVariant("plugin")
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst2Cfg := pluginTestConfig(t, vst2Path)
	vst2Cfg.PluginFormat = netpluginhost.PluginFormatVST2
	vst2, err := NewPluginInstance(vst2Cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance(VST2): %v", err)
	}
	if _, perr := vst2.GetParam(nil, "id:0"); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("VST2 GetParam(id) error = %v, want parameter_not_found", perr)
	}
	if _, perr := vst2.GetParam(nil, "index:0"); perr != nil {
		t.Fatalf("VST2 GetParam(index:0): %v", perr)
	}
	if _, perr := vst2.GetParam(nil, "index:2"); perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
		t.Fatalf("VST2 GetParam(index:2) error = %v, want parameter_not_found", perr)
	}
	if _, perr := vst2.SetParam(nil, "index:1", 0.75); perr != nil {
		t.Fatalf("VST2 SetParam(index:1): %v", perr)
	}
	if err := vst2.Close(); err != nil {
		t.Fatalf("Close(VST2): %v", err)
	}
	if _, perr := vst2.ListParams(); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("closed ListParams error = %v, want unknown_instance", perr)
	}
	if _, perr := vst2.GetParam(nil, "index:0"); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("closed GetParam error = %v, want unknown_instance", perr)
	}
	if _, perr := vst2.SetParam(nil, "index:0", 0.5); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("closed SetParam error = %v, want unknown_instance", perr)
	}

	var nilInstance *PluginInstance
	if _, perr := nilInstance.ListParams(); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("nil ListParams error = %v, want unknown_instance", perr)
	}
	if _, perr := nilInstance.GetParam(nil, "id:1"); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("nil GetParam error = %v, want unknown_instance", perr)
	}
	if _, perr := nilInstance.SetParam(nil, "id:1", 0.5); perr == nil || perr.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("nil SetParam error = %v, want unknown_instance", perr)
	}
}

func TestPluginInstanceParamCLAPSteppedValue(t *testing.T) {
	requireNativeFormatFixtures(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	instance, err := NewPluginInstance(pluginTestConfig(t, path))
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	// Mode is a stepped parameter over 0..2. 0.4 must round to step 1 and be
	// reported back as normalized 0.5 with the "On" display value.
	got, perr := instance.SetParam(nil, "id:2", 0.4)
	if perr != nil {
		t.Fatalf("SetParam(mode): %v", perr)
	}
	if math.Abs(got.Value-0.5) > 1e-6 || got.Display != "On" {
		t.Fatalf("SetParam(mode) = %+v, want value 0.5 display On", got)
	}
	reloaded, perr := instance.GetParam(nil, "id:2")
	if perr != nil {
		t.Fatalf("GetParam(mode): %v", perr)
	}
	if math.Abs(reloaded.Value-0.5) > 1e-6 || reloaded.Display != "On" {
		t.Fatalf("GetParam(mode) = %+v, want value 0.5 display On", reloaded)
	}
}

func TestPluginInstanceParamRefreshAfterRescan(t *testing.T) {
	requireNativeFormatFixtures(t)

	t.Run("clap activation rescan", func(t *testing.T) {
		path, err := clapfixture.BuildVariant("gain")
		if err != nil {
			t.Fatalf("build CLAP fixture: %v", err)
		}
		t.Setenv("PWCLAP_PARAM_EXTRA", "1")
		instance, err := NewPluginInstance(pluginTestConfig(t, path))
		if err != nil {
			t.Fatalf("NewPluginInstance: %v", err)
		}
		defer func() {
			if err := instance.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		params, perr := instance.ListParams()
		if perr != nil {
			t.Fatalf("ListParams: %v", perr)
		}
		if len(params) != 11 {
			t.Fatalf("ListParams len after activation rescan = %d, want 11", len(params))
		}
		extra := params[10]
		if extra.Index != 10 || extra.ParameterID != "id:11" || extra.Name != "Extra" {
			t.Fatalf("extra parameter = %+v", extra)
		}
	})

	t.Run("vst3 restart rescan", func(t *testing.T) {
		path, err := vst3fixture.BuildVariant("gain")
		if err != nil {
			t.Fatalf("build VST3 fixture: %v", err)
		}
		cfg := pluginTestConfig(t, path)
		cfg.PluginFormat = netpluginhost.PluginFormatVST3
		instance, err := NewPluginInstance(cfg)
		if err != nil {
			t.Fatalf("NewPluginInstance: %v", err)
		}
		defer func() {
			if err := instance.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}()
		t.Setenv("PW_VST3_FIXTURE_PARAM_TITLE", "Renamed")
		// The fixture requests kParamValuesChanged when Trigger (id 2) is set.
		if _, perr := instance.SetParam(nil, "id:2", 1.0); perr != nil {
			t.Fatalf("SetParam(trigger): %v", perr)
		}
		params, perr := instance.ListParams()
		if perr != nil {
			t.Fatalf("ListParams: %v", perr)
		}
		if len(params) != 4 || params[2].ParameterID != "id:2" || params[2].Name != "Renamed" {
			t.Fatalf("parameters after VST3 restart = %+v", params)
		}
	})

	t.Run("request refreshes before resolving", func(t *testing.T) {
		host := &pwn201FakeHosted{
			params: []runtimepluginhost.ParamInfo{{ID: 10, Name: "A"}, {ID: 20, Name: "B"}},
			values: []float32{0.1, 0.2},
		}
		instance := &PluginInstance{host: host, format: netpluginhost.PluginFormatCLAP}

		params, perr := instance.ListParams()
		if perr != nil {
			t.Fatalf("ListParams: %v", perr)
		}
		if len(params) != 2 || params[0].ParameterID != "id:10" || params[1].ParameterID != "id:20" {
			t.Fatalf("initial ListParams = %+v", params)
		}
		if host.idleCount() == 0 {
			t.Fatal("ListParams did not refresh on the plugin main thread")
		}

		host.setPending(
			[]runtimepluginhost.ParamInfo{{ID: 20, Name: "B2"}},
			[]float32{0.2},
		)
		_, perr = instance.GetParam(nil, "id:10")
		if perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
			t.Fatalf("GetParam removed id error = %v, want parameter_not_found", perr)
		}
		if host.idleCount() == 0 {
			t.Fatal("GetParam did not refresh on the plugin main thread")
		}
		got, perr := instance.GetParam(nil, "id:20")
		if perr != nil || got.Index != 0 || math.Abs(got.Value-0.2) > 1e-6 || got.Display != "0.20" {
			t.Fatalf("GetParam surviving id = %+v, %v", got, perr)
		}
		params, perr = instance.ListParams()
		if perr != nil || len(params) != 1 || params[0].Name != "B2" {
			t.Fatalf("ListParams after rescan = %+v, %v", params, perr)
		}

		host.setPending(
			[]runtimepluginhost.ParamInfo{{ID: 30, Name: "C"}},
			[]float32{0.3},
		)
		_, perr = instance.SetParam(nil, "id:20", 0.5)
		if perr == nil || perr.Code != proto.ErrorCodeParameterNotFound {
			t.Fatalf("SetParam removed id error = %v, want parameter_not_found", perr)
		}
		set, perr := instance.SetParam(nil, "id:30", 0.5)
		if perr != nil || set.Index != 0 || math.Abs(set.Value-0.5) > 1e-6 || set.Display != "0.50" {
			t.Fatalf("SetParam new id = %+v, %v", set, perr)
		}
	})
}

func TestPluginInstanceParamConcurrentWithProcess(t *testing.T) {
	requireNativeFormatFixtures(t)

	clapPath, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.BuildVariant("plugin")
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	cases := []struct {
		format   string
		path     string
		paramIDs []string
	}{
		{format: netpluginhost.PluginFormatCLAP, path: clapPath, paramIDs: []string{"id:1", "id:2"}},
		{format: netpluginhost.PluginFormatVST2, path: vst2Path, paramIDs: []string{"index:0", "index:1"}},
		{format: netpluginhost.PluginFormatVST3, path: vst3Path, paramIDs: []string{"id:0", "id:1"}},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			cfg := pluginTestConfig(t, tc.path)
			cfg.PluginFormat = tc.format
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			const frames = 64
			inputs := [][]float32{make([]float32, frames), make([]float32, frames)}
			outputs := [][]float32{make([]float32, frames), make([]float32, frames)}

			stop := make(chan struct{})
			errCh := make(chan error, 2)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				for iteration := 0; ; iteration++ {
					select {
					case <-stop:
						errCh <- nil
						return
					default:
					}
					if err := instance.ProcessFloat(frames, inputs, outputs); err != nil {
						errCh <- err
						return
					}
				}
			}()
			go func() {
				defer wg.Done()
				for iteration := 0; iteration < 20; iteration++ {
					value := float64(iteration%2) * 0.5
					if _, perr := instance.SetParam(nil, tc.paramIDs[iteration%len(tc.paramIDs)], value); perr != nil {
						errCh <- perr
						return
					}
					if _, perr := instance.GetParam(nil, tc.paramIDs[iteration%len(tc.paramIDs)]); perr != nil {
						errCh <- perr
						return
					}
					if _, perr := instance.ListParams(); perr != nil {
						errCh <- perr
						return
					}
				}
				close(stop)
				errCh <- nil
			}()
			wg.Wait()
			close(errCh)
			for err := range errCh {
				if err != nil {
					t.Fatalf("concurrent parameter/process error: %v", err)
				}
			}
			if err := instance.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

type pwn201FakeHosted struct {
	runtimepluginhost.Hosted

	mu            sync.Mutex
	params        []runtimepluginhost.ParamInfo
	values        []float32
	pending       []runtimepluginhost.ParamInfo
	pendingValues []float32
	hasPending    bool
	idleCalls     int
}

func (h *pwn201FakeHosted) setPending(params []runtimepluginhost.ParamInfo, values []float32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pending = append([]runtimepluginhost.ParamInfo(nil), params...)
	h.pendingValues = append([]float32(nil), values...)
	h.hasPending = true
}

func (h *pwn201FakeHosted) idleCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.idleCalls
}

func (h *pwn201FakeHosted) EditorIdle() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.idleCalls++
	if h.hasPending {
		h.params = h.pending
		h.values = h.pendingValues
		h.pending = nil
		h.pendingValues = nil
		h.hasPending = false
	}
}

func (h *pwn201FakeHosted) NumParams() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.params)
}

func (h *pwn201FakeHosted) ParamInfo(index int) runtimepluginhost.ParamInfo {
	h.mu.Lock()
	defer h.mu.Unlock()
	if index < 0 || index >= len(h.params) {
		return runtimepluginhost.ParamInfo{}
	}
	info := h.params[index]
	if index < len(h.values) {
		info.Value = h.values[index]
	}
	return info
}

func (h *pwn201FakeHosted) ParamValue(index int) float32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if index < 0 || index >= len(h.values) {
		return 0
	}
	return h.values[index]
}

func (h *pwn201FakeHosted) SetParamValue(index int, value float32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if index >= 0 && index < len(h.values) {
		h.values[index] = value
	}
}

func (h *pwn201FakeHosted) ParamDisplay(index int) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if index < 0 || index >= len(h.values) {
		return ""
	}
	return fmt.Sprintf("%.2f", h.values[index])
}

func (h *pwn201FakeHosted) ParamDisplayAt(index int, value float32) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if index < 0 || index >= len(h.params) {
		return ""
	}
	return fmt.Sprintf("%.2f", value)
}

func (h *pwn201FakeHosted) CanAutomate(index int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return index >= 0 && index < len(h.params)
}
