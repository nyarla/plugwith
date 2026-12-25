package vst3plugin

import (
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func TestBridgeCloseMarksClosedAndRejectsExports(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	bridge, _ := newStateTestBridge(t, config{Plugin: "/plugins/inner.vst3"}, host)
	bridge.active = true
	bridge.editorOpen = true
	bridge.queueAutomationEdit(0, 0.5)
	bridge.queueControlEdit(editBeginEdit, 0, 0)
	bridge.queueResize(320, 240)
	bridge.lastEvents = []pluginhost.MIDIEvent{{Frame: 1, Data: []byte{0x90}}}
	bridge.lastParamChanges = []pluginhost.ParamChange{{Index: 0, Value: 0.5}}

	bridge.Close()

	if !bridge.isClosed() {
		t.Fatal("Close did not mark the bridge closed")
	}
	if host.closes != 1 {
		t.Fatalf("host.Close calls = %d, want 1", host.closes)
	}
	if bridge.host != nil {
		t.Fatal("Close left the host attached")
	}
	if pending, dropped := bridge.automationEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("automation stats after Close = %d/%d, want 0/0", pending, dropped)
	}
	if pending, dropped := bridge.controlEdits.stats(); pending != 0 || dropped != 0 {
		t.Fatalf("control stats after Close = %d/%d, want 0/0", pending, dropped)
	}
	if bridge.lastEvents != nil || bridge.lastParamChanges != nil {
		t.Fatalf("Close kept output events: events=%v changes=%v", bridge.lastEvents, bridge.lastParamChanges)
	}
	bridge.resizeMu.Lock()
	pendingResize := bridge.pendingResize
	bridge.resizeMu.Unlock()
	if pendingResize {
		t.Fatal("Close kept a pending editor resize")
	}

	// Every export must reject after Close. A bridge that looks itself up
	// during the last release must not recreate the host.
	if bridge.Initialize() {
		t.Error("Initialize succeeded after Close")
	}
	if bridge.host != nil {
		t.Fatal("Initialize recreated the host after Close")
	}
	bridge.SetSampleRate(48000)
	bridge.SetBlockSize(256)
	if bridge.sampleRate != 44100 || bridge.blockSize != 512 {
		t.Errorf("sample rate / block size changed after Close: %v/%d", bridge.sampleRate, bridge.blockSize)
	}
	if bridge.SetActive(true) {
		t.Error("SetActive succeeded after Close")
	}
	if bridge.SetProcessing(true) {
		t.Error("SetProcessing succeeded after Close")
	}
	if got := bridge.GetState(); got != nil {
		t.Errorf("GetState returned %d bytes after Close", len(got))
	}
	if got := bridge.AudioInputs(); got != 0 {
		t.Errorf("AudioInputs = %d after Close", got)
	}
	if got := bridge.AudioOutputs(); got != 0 {
		t.Errorf("AudioOutputs = %d after Close", got)
	}
	if bridge.CanReceiveMIDI() || bridge.CanSendMIDI() {
		t.Error("MIDI capability reported after Close")
	}
	if bridge.LatencySamples() != 0 || bridge.TailSamples() != 0 {
		t.Error("latency or tail reported after Close")
	}
	if got := bridge.ParamCount(); got != 0 {
		t.Errorf("ParamCount = %d after Close", got)
	}
	if _, ok := bridge.ParamInfo(0); ok {
		t.Error("ParamInfo succeeded after Close")
	}
	if got := bridge.ParamValue(0); got != 0 {
		t.Errorf("ParamValue = %v after Close", got)
	}
	bridge.SetParamValue(0, 0.9)
	if host.params[0] != 0.1 {
		t.Errorf("SetParamValue changed the host after Close: %v", host.params[0])
	}
	if got := bridge.ParamDisplay(0, 0.5); got != "" {
		t.Errorf("ParamDisplay = %q after Close", got)
	}
	if bridge.CanAutomate(0) {
		t.Error("CanAutomate succeeded after Close")
	}
	if bridge.ProgramCount() != 0 || bridge.Program() != 0 {
		t.Error("program state reported after Close")
	}
	bridge.SetProgram(1)
	if bridge.ProgramName(0) != "" || bridge.CurrentProgramName() != "" {
		t.Error("program name reported after Close")
	}
	if bridge.HasEditor() {
		t.Error("HasEditor succeeded after Close")
	}
	if bridge.OpenEditor(0) {
		t.Error("OpenEditor succeeded after Close")
	}
	bridge.CloseEditor()
	bridge.EditorIdle()
	if _, _, ok := bridge.EditorSize(); ok {
		t.Error("EditorSize succeeded after Close")
	}
	if bridge.EditorCanResize() {
		t.Error("EditorCanResize succeeded after Close")
	}
	if _, _, ok := bridge.CheckEditorSize(320, 240); ok {
		t.Error("CheckEditorSize succeeded after Close")
	}
	if bridge.SetEditorSize(320, 240) {
		t.Error("SetEditorSize succeeded after Close")
	}
	bridge.setTransportContext(nil)
	if processFloatWithRecovery(bridge, 4, nil, nil, nil) != 0 {
		t.Error("ProcessFloat succeeded after Close")
	}
	if processDoubleWithRecovery(bridge, 4, nil, nil, nil) != 0 {
		t.Error("ProcessDouble succeeded after Close")
	}
	if outputParameterChangeCount(bridge) != 0 {
		t.Error("output parameter changes survived Close")
	}
	if _, ok := outputParameterChangeAt(bridge, 0); ok {
		t.Error("outputParameterChangeAt succeeded after Close")
	}
	clearOutputParameterChanges(bridge)
	if _, _, ok := bridge.takeEditorResize(); ok {
		t.Error("takeEditorResize returned a pending resize after Close")
	}
	if _, _, ok := takeAutomateEvent(bridge); ok {
		t.Error("takeAutomateEvent returned an event after Close")
	}
	if _, _, _, ok := takeControlEvent(bridge); ok {
		t.Error("takeControlEvent returned an event after Close")
	}

	// Late host callbacks must not repopulate the queues after Close.
	bridge.queueAutomationEdit(0, 0.75)
	bridge.queueControlEdit(editEndEdit, 0, 0)
	bridge.queueResize(640, 480)
	if pending, _ := bridge.automationEdits.stats(); pending != 0 {
		t.Error("automation callback queued an event after Close")
	}
	if pending, _ := bridge.controlEdits.stats(); pending != 0 {
		t.Error("control callback queued an event after Close")
	}
	if _, _, ok := bridge.takeEditorResize(); ok {
		t.Error("resize callback queued an event after Close")
	}

	// Close is idempotent.
	bridge.Close()
	if host.closes != 1 {
		t.Errorf("second Close released the host again: %d", host.closes)
	}
}

func TestBridgeCloseResetsStateWithoutHost(t *testing.T) {
	t.Parallel()
	bridge, _ := newStateTestBridge(t, config{}, nil)
	bridge.active = true
	bridge.editorOpen = true

	bridge.Close()

	if !bridge.isClosed() {
		t.Fatal("Close did not mark the bridge closed")
	}
	if bridge.active || bridge.editorOpen {
		t.Errorf("Close left active/editorOpen set: active=%v editorOpen=%v", bridge.active, bridge.editorOpen)
	}
}

func TestBridgeValueRejectsClosedBridge(t *testing.T) {
	t.Parallel()
	_, _, id := newPanicBridge(t)
	bridge := lookupBridge(id)
	if bridge == nil {
		t.Fatal("bridge is not registered")
	}
	bridge.Close()

	if got := bridgeValue(id, "closedValue", func(*Bridge) int {
		t.Fatal("bridgeValue called a closed bridge")
		return 1
	}); got != 0 {
		t.Errorf("bridgeValue = %d, want 0", got)
	}
	bridgeVoid(id, "closedVoid", func(*Bridge) {
		t.Fatal("bridgeVoid called a closed bridge")
	})
	if retained := retainBridge(id); retained != nil {
		t.Errorf("retainBridge returned a closed bridge: %p", retained)
	}
}
