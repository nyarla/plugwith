package vst3plugin

import (
	"errors"
	"io"
	"log"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

type outputChangeHosted struct {
	pluginhost.Hosted
	infos    []pluginhost.ParamInfo
	changes  []pluginhost.ParamChange
	process  error
	taken    int
	timeInfo *vst2.TimeInfo
}

func (h *outputChangeHosted) NumParams() int { return 4 }

func (h *outputChangeHosted) ParamInfo(index int) pluginhost.ParamInfo {
	if index < 0 || index >= len(h.infos) {
		return pluginhost.ParamInfo{}
	}
	return h.infos[index]
}

func (h *outputChangeHosted) ProcessFloat(int, [][]float32, [][]float32, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	return nil, h.process
}

func (h *outputChangeHosted) ProcessDouble(int, [][]float64, [][]float64, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	return nil, h.process
}

func (h *outputChangeHosted) SetTimeInfo(info *vst2.TimeInfo) {
	if info == nil {
		h.timeInfo = nil
		return
	}
	copied := *info
	h.timeInfo = &copied
}

func (h *outputChangeHosted) TakeOutputParameterChanges() []pluginhost.ParamChange {
	h.taken++
	changes := h.changes
	h.changes = nil
	return changes
}

func newOutputChangeBridge(host *outputChangeHosted) *Bridge {
	return &Bridge{
		host:   host,
		active: true,
		logger: log.New(io.Discard, "", 0),
	}
}

func TestBridgeCollectsOutputParameterChanges(t *testing.T) {
	t.Parallel()
	host := &outputChangeHosted{changes: []pluginhost.ParamChange{
		{Index: 1, ID: 101, Frame: 3, Value: 0.5},
		{Index: -1, ID: 999, Frame: 4, Value: 0.25},
		{Index: 9, ID: 109, Frame: 5, Value: 0.75},
		{Index: 2, ID: 102, Frame: 99, Value: 1.5},
	}}
	bridge := newOutputChangeBridge(host)

	bridge.mu.Lock()
	ok := bridge.processFloatLocked(64, nil, nil, nil)
	bridge.mu.Unlock()
	if !ok {
		t.Fatal("processFloatLocked failed")
	}
	if host.taken != 1 {
		t.Errorf("TakeOutputParameterChanges calls = %d, want 1", host.taken)
	}
	if got := outputParameterChangeCount(bridge); got != 2 {
		t.Fatalf("outputParameterChangeCount = %d, want 2", got)
	}
	first, ok := outputParameterChangeAt(bridge, 0)
	if !ok || first.Index != 1 || first.Frame != 3 || first.Value != 0.5 {
		t.Errorf("first change = %+v/%v", first, ok)
	}
	second, ok := outputParameterChangeAt(bridge, 1)
	if !ok || second.Index != 2 || second.Frame != 99 || second.Value != 1 {
		t.Errorf("second change = %+v/%v", second, ok)
	}
	if _, ok := outputParameterChangeAt(bridge, 2); ok {
		t.Error("outputParameterChangeAt returned a third change")
	}
	clearOutputParameterChanges(bridge)
	if got := outputParameterChangeCount(bridge); got != 0 {
		t.Errorf("outputParameterChangeCount after clear = %d", got)
	}
}

func TestBridgeOutputParameterChangesAreClearedOnInactiveOrError(t *testing.T) {
	t.Parallel()
	host := &outputChangeHosted{changes: []pluginhost.ParamChange{{Index: 1, Frame: 0, Value: 0.5}}}
	bridge := newOutputChangeBridge(host)
	bridge.mu.Lock()
	bridge.processFloatLocked(64, nil, nil, nil)
	bridge.mu.Unlock()
	if got := outputParameterChangeCount(bridge); got != 1 {
		t.Fatalf("outputParameterChangeCount = %d, want 1", got)
	}

	bridge.active = false
	bridge.mu.Lock()
	bridge.processFloatLocked(64, nil, nil, nil)
	bridge.mu.Unlock()
	if got := outputParameterChangeCount(bridge); got != 0 {
		t.Errorf("inactive process kept %d changes", got)
	}

	bridge.active = true
	host.changes = []pluginhost.ParamChange{{Index: 1, Frame: 0, Value: 0.5}}
	bridge.mu.Lock()
	bridge.processFloatLocked(64, nil, nil, nil)
	bridge.mu.Unlock()
	host.process = errors.New("process failed")
	bridge.mu.Lock()
	if bridge.processFloatLocked(64, nil, nil, nil) {
		t.Error("processFloatLocked reported success after an error")
	}
	bridge.mu.Unlock()
	if got := outputParameterChangeCount(bridge); got != 0 {
		t.Errorf("failed process kept %d changes", got)
	}
}

func TestBridgeForwardsVST3ProcessContext(t *testing.T) {
	t.Parallel()
	host := &outputChangeHosted{}
	bridge := newOutputChangeBridge(host)
	ctx := vst3host.ProcessContext{
		State: vst3host.ProcessPlaying | vst3host.ProcessProjectTimeValid |
			vst3host.ProcessTempoValid | vst3host.ProcessTimeSigValid,
		SampleRate:         48000,
		ProjectTimeSamples: 24000,
		ProjectTimeMusic:   2,
		Tempo:              120,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
	}
	bridge.setTransportContext(&ctx)
	if host.timeInfo == nil {
		t.Fatal("setTransportContext did not call SetTimeInfo")
	}
	info := *host.timeInfo
	if info.SamplePos != 24000 || info.SampleRate != 48000 || info.PpqPos != 2 || info.Tempo != 120 {
		t.Errorf("time info = %+v", info)
	}
	if info.Flags&vst2.TransportPlaying == 0 || info.Flags&vst2.PpqPosValid == 0 ||
		info.Flags&vst2.TempoValid == 0 || info.Flags&vst2.TimeSigValid == 0 {
		t.Errorf("time info flags = %#x", info.Flags)
	}
	if info.TimeSigNumerator != 3 || info.TimeSigDenominator != 4 {
		t.Errorf("time signature = %d/%d", info.TimeSigNumerator, info.TimeSigDenominator)
	}

	bridge.setTransportContext(nil)
	if host.timeInfo != nil {
		t.Errorf("cleared transport = %+v, want nil", host.timeInfo)
	}
}

func TestOutputParameterChangesUseStableParamIDs(t *testing.T) {
	t.Parallel()
	host := &outputChangeHosted{
		infos: []pluginhost.ParamInfo{{ID: 100}, {ID: 101}, {ID: 102}, {ID: 103}},
		changes: []pluginhost.ParamChange{
			{Index: 2, ID: 102, Frame: 3, Value: 0.5},
		},
	}
	bridge := newOutputChangeBridge(host)
	bridge.mu.Lock()
	if !bridge.processFloatLocked(64, nil, nil, nil) {
		bridge.mu.Unlock()
		t.Fatal("processFloatLocked failed")
	}
	paramID, ok := outputParameterIDAtLocked(bridge, 0)
	bridge.mu.Unlock()
	if !ok || paramID != 102 {
		t.Fatalf("output parameter ID = %d/%v, want 102/true", paramID, ok)
	}
}
