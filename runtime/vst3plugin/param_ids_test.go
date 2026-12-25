package vst3plugin

import (
	"fmt"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

type paramIDHosted struct {
	pluginhost.Hosted
	infos  []pluginhost.ParamInfo
	values []float32
}

func newParamIDHosted(ids ...uint32) *paramIDHosted {
	h := &paramIDHosted{
		infos:  make([]pluginhost.ParamInfo, len(ids)),
		values: make([]float32, len(ids)),
	}
	for index, id := range ids {
		h.infos[index] = pluginhost.ParamInfo{ID: id, Name: fmt.Sprintf("Param %d", index)}
		h.values[index] = 0.1 * float32(index+1)
	}
	return h
}

func (h *paramIDHosted) NumParams() int { return len(h.infos) }

func (h *paramIDHosted) ParamInfo(index int) pluginhost.ParamInfo {
	if index < 0 || index >= len(h.infos) {
		return pluginhost.ParamInfo{}
	}
	return h.infos[index]
}

func (h *paramIDHosted) ParamValue(index int) float32 {
	if index < 0 || index >= len(h.values) {
		return 0
	}
	return h.values[index]
}

func (h *paramIDHosted) SetParamValue(index int, value float32) {
	if index < 0 || index >= len(h.values) {
		return
	}
	h.values[index] = value
}

func (h *paramIDHosted) ParamDisplayAt(index int, value float32) string {
	return fmt.Sprintf("index %d value %.2f", index, value)
}

func (h *paramIDHosted) CanAutomate(index int) bool {
	return index == 1
}

func TestHostParamInfoUsesStableIDs(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(100, 101, 102)
	bridge, _ := newStateTestBridge(t, config{}, host)

	info, paramID, ok := bridge.HostParamInfo(1)
	if !ok || paramID != 101 {
		t.Fatalf("HostParamInfo(1) = %q/%d/%v, want %q/101/true", info.Name, paramID, ok, "Param 1")
	}
	if info.Name != "Param 1" {
		t.Errorf("parameter name = %q, want %q", info.Name, "Param 1")
	}

	bridge.HostSetParamValue(102, 0.7)
	if got := host.values[2]; got != 0.7 {
		t.Errorf("parameter 2 = %v, want 0.7 through the stable ID", got)
	}
	if got := bridge.HostParamValue(102); got != float64(float32(0.7)) {
		t.Errorf("HostParamValue(102) = %v, want the float32 value 0.7", got)
	}
	if got := bridge.HostParamValue(999); got != 0 {
		t.Errorf("HostParamValue(999) = %v, want 0 for an unknown ID", got)
	}
}

func TestHostParamInfoFallsBackToIndexWithoutStableIDs(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(0, 0, 0)
	bridge, _ := newStateTestBridge(t, config{}, host)

	if _, paramID, ok := bridge.HostParamInfo(2); !ok || paramID != 2 {
		t.Fatalf("HostParamInfo(2) ID = %d/%v, want the index 2", paramID, ok)
	}
	bridge.HostSetParamValue(1, 0.4)
	if got := host.values[1]; got != 0.4 {
		t.Errorf("parameter 1 = %v, want 0.4 through the index fallback", got)
	}
}

func TestHostParamInfoFallsBackOnDuplicateIDs(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(100, 100, 102)
	bridge, _ := newStateTestBridge(t, config{}, host)

	if _, paramID, ok := bridge.HostParamInfo(0); !ok || paramID != 0 {
		t.Fatalf("HostParamInfo(0) ID = %d/%v, want the index 0", paramID, ok)
	}
	bridge.HostSetParamValue(0, 0.6)
	if got := host.values[0]; got != 0.6 {
		t.Errorf("parameter 0 = %v, want 0.6 through the index fallback", got)
	}
}

func TestHostParamDisplayAndAutomationUseStableIDs(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(100, 101)
	bridge, _ := newStateTestBridge(t, config{}, host)

	if got := bridge.HostParamDisplay(101, 0.25); got != "index 1 value 0.25" {
		t.Errorf("HostParamDisplay(101) = %q, want the display for index 1", got)
	}
	if !bridge.HostCanAutomate(101) {
		t.Error("HostCanAutomate(101) = false, want true")
	}
	if bridge.HostCanAutomate(100) {
		t.Error("HostCanAutomate(100) = true, want false")
	}
	if bridge.HostCanAutomate(999) {
		t.Error("HostCanAutomate(999) = true, want false for an unknown ID")
	}
}

func TestBridgeControlEventsUseStableParameterIDs(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(100, 101)
	bridge, _ := newStateTestBridge(t, config{}, host)
	callbacks := bridge.callbacks()
	callbacks.BeginEdit(1)
	callbacks.EndEdit(1)
	callbacks.UpdateDisplay()

	kind, param, _, ok := takeControlEvent(bridge)
	if !ok || kind != editBeginEdit || param != 101 {
		t.Fatalf("beginEdit = %d/%d/%v, want %d/101/true", kind, param, ok, editBeginEdit)
	}
	kind, param, _, ok = takeControlEvent(bridge)
	if !ok || kind != editEndEdit || param != 101 {
		t.Fatalf("endEdit = %d/%d/%v, want %d/101/true", kind, param, ok, editEndEdit)
	}
	kind, param, _, ok = takeControlEvent(bridge)
	if !ok || kind != editUpdateDisplay || param != 0 {
		t.Fatalf("updateDisplay = %d/%d/%v, want %d/0/true", kind, param, ok, editUpdateDisplay)
	}
}

func TestSetStateRebuildsTheParameterIDMap(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(100)
	bridge, logs := newStateTestBridge(t, config{}, host)
	if _, paramID, ok := bridge.HostParamInfo(0); !ok || paramID != 100 {
		t.Fatalf("initial HostParamInfo(0) = %d/%v, want 100/true", paramID, ok)
	}

	host.infos[0].ID = 200
	if !bridge.SetState(encodeWrapperState(wrapperState{Config: config{}})) {
		t.Fatalf("SetState rejected the state: %s", logs.String())
	}
	if _, paramID, ok := bridge.HostParamInfo(0); !ok || paramID != 200 {
		t.Fatalf("HostParamInfo(0) after SetState = %d/%v, want the rebuilt 200/true", paramID, ok)
	}
}

func TestUpdateDisplayRebuildsTheParameterIDMap(t *testing.T) {
	t.Parallel()
	host := newParamIDHosted(100, 101)
	bridge, _ := newStateTestBridge(t, config{}, host)
	if _, paramID, ok := bridge.HostParamInfo(1); !ok || paramID != 101 {
		t.Fatalf("initial HostParamInfo(1) = %d/%v, want 101/true", paramID, ok)
	}

	// The inner plugin renames and renumbers its parameters, then asks the
	// host to update its display. The next event must rebuild the map before
	// the shim forwards restartComponent to the outer host.
	host.infos[1].ID = 201
	bridge.callbacks().UpdateDisplay()
	kind, _, _, ok := takeControlEvent(bridge)
	if !ok || kind != editUpdateDisplay {
		t.Fatalf("takeControlEvent = %d/%v, want updateDisplay/true", kind, ok)
	}
	if _, paramID, ok := bridge.HostParamInfo(1); !ok || paramID != 201 {
		t.Errorf("HostParamInfo(1) after updateDisplay = %d/%v, want 201/true", paramID, ok)
	}
	if _, paramID, ok := bridge.HostParamInfo(0); !ok || paramID != 100 {
		t.Errorf("HostParamInfo(0) after updateDisplay = %d/%v, want 100/true", paramID, ok)
	}
}
