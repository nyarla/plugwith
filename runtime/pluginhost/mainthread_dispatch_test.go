package pluginhost

import (
	"io"
	"log"
	"strings"
	"sync"
	"testing"

	"github.com/nyarla/plugwith/lib/vst2"
)

// recordingHosted records the OS thread that ran every Hosted method. It is
// used to prove that mainThreadHosted intercepts the whole interface and does
// not accidentally leave a method to the embedded implementation.
type recordingHosted struct {
	nullHosted

	mu    sync.Mutex
	calls map[string][]int
}

func newRecordingHosted() *recordingHosted {
	return &recordingHosted{calls: make(map[string][]int)}
}

func (h *recordingHosted) record(name string) {
	h.mu.Lock()
	h.calls[name] = append(h.calls[name], currentThreadID())
	h.mu.Unlock()
}

func (h *recordingHosted) last(name string) (int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	threads := h.calls[name]
	if len(threads) == 0 {
		return 0, false
	}
	return threads[len(threads)-1], true
}

func (h *recordingHosted) SetCallbacks(Callbacks) { h.record("SetCallbacks") }

func (h *recordingHosted) Describe() Description {
	h.record("Describe")
	return h.nullHosted.Describe()
}

func (h *recordingHosted) NumParams() int {
	h.record("NumParams")
	return 1
}

func (h *recordingHosted) ParamInfo(index int) ParamInfo {
	h.record("ParamInfo")
	return ParamInfo{ID: 1, Name: "gain", Unit: "dB", Automatable: true}
}

func (h *recordingHosted) ParamValue(index int) float32 {
	h.record("ParamValue")
	return 0.5
}

func (h *recordingHosted) SetParamValue(index int, value float32) {
	h.record("SetParamValue")
}

func (h *recordingHosted) ParamDisplay(index int) string {
	h.record("ParamDisplay")
	return ""
}

func (h *recordingHosted) ParamDisplayAt(index int, value float32) string {
	h.record("ParamDisplayAt")
	return ""
}

func (h *recordingHosted) ParamLabel(index int) string {
	h.record("ParamLabel")
	return ""
}

func (h *recordingHosted) ParamName(index int) string {
	h.record("ParamName")
	return ""
}

func (h *recordingHosted) CanAutomate(index int) bool {
	h.record("CanAutomate")
	return false
}

func (h *recordingHosted) NumPrograms() int {
	h.record("NumPrograms")
	return 0
}

func (h *recordingHosted) Program() int {
	h.record("Program")
	return 0
}

func (h *recordingHosted) SetProgram(index int) { h.record("SetProgram") }

func (h *recordingHosted) ProgramName(index int) string {
	h.record("ProgramName")
	return ""
}

func (h *recordingHosted) CurrentProgramName() string {
	h.record("CurrentProgramName")
	return ""
}

func (h *recordingHosted) SetCurrentProgramName(name string) {
	h.record("SetCurrentProgramName")
}

func (h *recordingHosted) CanReceiveMIDI() bool {
	h.record("CanReceiveMIDI")
	return false
}

func (h *recordingHosted) CanSendMIDI() bool {
	h.record("CanSendMIDI")
	return false
}

func (h *recordingHosted) GetChunk(isProgram bool) []byte {
	h.record("GetChunk")
	return nil
}

func (h *recordingHosted) SetChunk(data []byte, isProgram bool) error {
	h.record("SetChunk")
	return nil
}

func (h *recordingHosted) State() ([]byte, error) {
	h.record("State")
	return []byte{1}, nil
}

func (h *recordingHosted) SetState(data []byte) error {
	h.record("SetState")
	return nil
}

func (h *recordingHosted) CanSaveState() bool {
	h.record("CanSaveState")
	return true
}

func (h *recordingHosted) CanRestoreState() bool {
	h.record("CanRestoreState")
	return true
}

func (h *recordingHosted) Latency() (int, bool) {
	h.record("Latency")
	return 7, true
}

func (h *recordingHosted) Tail() (int, bool) {
	h.record("Tail")
	return 11, true
}

func (h *recordingHosted) SetTimeInfo(info *vst2.TimeInfo) {
	h.record("SetTimeInfo")
}

func (h *recordingHosted) TakeOutputParameterChanges() []ParamChange {
	h.record("TakeOutputParameterChanges")
	return nil
}

func (h *recordingHosted) SupportsDouble() bool {
	h.record("SupportsDouble")
	return false
}

func (h *recordingHosted) SetSampleRate(rate float64) { h.record("SetSampleRate") }
func (h *recordingHosted) SetBlockSize(frames int)    { h.record("SetBlockSize") }

func (h *recordingHosted) Resume() error {
	h.record("Resume")
	return nil
}

func (h *recordingHosted) Suspend() { h.record("Suspend") }

func (h *recordingHosted) HasEditor() bool {
	h.record("HasEditor")
	return false
}

func (h *recordingHosted) EditorRect() (width, height int, ok bool) {
	h.record("EditorRect")
	return 0, 0, false
}

func (h *recordingHosted) EditorCanResize() bool {
	h.record("EditorCanResize")
	return false
}

func (h *recordingHosted) CheckEditorSize(width, height int) (checkedWidth, checkedHeight int, ok bool) {
	h.record("CheckEditorSize")
	return width, height, width > 0 && height > 0
}

func (h *recordingHosted) SetEditorSize(width, height int) error {
	h.record("SetEditorSize")
	return nil
}

func (h *recordingHosted) OpenEditor(parent uintptr) error {
	h.record("OpenEditor")
	return nil
}

func (h *recordingHosted) CloseEditor() { h.record("CloseEditor") }
func (h *recordingHosted) EditorIdle()  { h.record("EditorIdle") }

func (h *recordingHosted) Close() error {
	h.record("Close")
	return nil
}

func (h *recordingHosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	h.record("ProcessFloat")
	return nil, nil
}

func (h *recordingHosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	h.record("ProcessDouble")
	return nil, nil
}

func TestMainThreadHostedDispatchesEveryMethod(t *testing.T) {
	t.Parallel()
	requireThreadIDs(t)

	recorded := newRecordingHosted()
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(recorded, main, nil)
	executorTID := int(main.tid.Load())
	if executorTID == 0 {
		t.Fatal("executor did not report a thread id")
	}

	tests := []struct {
		name string
		call func(Hosted)
	}{
		{"SetCallbacks", func(h Hosted) { h.SetCallbacks(Callbacks{}) }},
		{"Describe", func(h Hosted) { _ = h.Describe() }},
		{"NumParams", func(h Hosted) { _ = h.NumParams() }},
		{"ParamInfo", func(h Hosted) { _ = h.ParamInfo(0) }},
		{"ParamValue", func(h Hosted) { _ = h.ParamValue(0) }},
		{"SetParamValue", func(h Hosted) { h.SetParamValue(0, 0.5) }},
		{"ParamDisplay", func(h Hosted) { _ = h.ParamDisplay(0) }},
		{"ParamDisplayAt", func(h Hosted) { _ = h.ParamDisplayAt(0, 0.5) }},
		{"ParamLabel", func(h Hosted) { _ = h.ParamLabel(0) }},
		{"ParamName", func(h Hosted) { _ = h.ParamName(0) }},
		{"CanAutomate", func(h Hosted) { _ = h.CanAutomate(0) }},
		{"NumPrograms", func(h Hosted) { _ = h.NumPrograms() }},
		{"Program", func(h Hosted) { _ = h.Program() }},
		{"SetProgram", func(h Hosted) { h.SetProgram(0) }},
		{"ProgramName", func(h Hosted) { _ = h.ProgramName(0) }},
		{"CurrentProgramName", func(h Hosted) { _ = h.CurrentProgramName() }},
		{"SetCurrentProgramName", func(h Hosted) { h.SetCurrentProgramName("name") }},
		{"CanReceiveMIDI", func(h Hosted) { _ = h.CanReceiveMIDI() }},
		{"CanSendMIDI", func(h Hosted) { _ = h.CanSendMIDI() }},
		{"GetChunk", func(h Hosted) { _ = h.GetChunk(false) }},
		{"SetChunk", func(h Hosted) { _ = h.SetChunk(nil, false) }},
		{"State", func(h Hosted) { _, _ = h.State() }},
		{"SetState", func(h Hosted) { _ = h.SetState(nil) }},
		{"CanSaveState", func(h Hosted) { _ = h.CanSaveState() }},
		{"CanRestoreState", func(h Hosted) { _ = h.CanRestoreState() }},
		{"Latency", func(h Hosted) { _, _ = h.Latency() }},
		{"Tail", func(h Hosted) { _, _ = h.Tail() }},
		{"SetTimeInfo", func(h Hosted) { h.SetTimeInfo(nil) }},
		{"TakeOutputParameterChanges", func(h Hosted) { _ = h.TakeOutputParameterChanges() }},
		{"SupportsDouble", func(h Hosted) { _ = h.SupportsDouble() }},
		{"SetSampleRate", func(h Hosted) { h.SetSampleRate(48000) }},
		{"SetBlockSize", func(h Hosted) { h.SetBlockSize(64) }},
		{"Resume", func(h Hosted) { _ = h.Resume() }},
		{"Suspend", func(h Hosted) { h.Suspend() }},
		{"HasEditor", func(h Hosted) { _ = h.HasEditor() }},
		{"EditorRect", func(h Hosted) { _, _, _ = h.EditorRect() }},
		{"EditorCanResize", func(h Hosted) { _ = h.EditorCanResize() }},
		{"CheckEditorSize", func(h Hosted) { _, _, _ = h.CheckEditorSize(320, 240) }},
		{"SetEditorSize", func(h Hosted) { _ = h.SetEditorSize(320, 240) }},
		{"OpenEditor", func(h Hosted) { _ = h.OpenEditor(0) }},
		{"CloseEditor", func(h Hosted) { h.CloseEditor() }},
		{"EditorIdle", func(h Hosted) { h.EditorIdle() }},
		{"Close", func(h Hosted) { _ = h.Close() }},
		{"ProcessFloat", func(h Hosted) { _, _ = h.ProcessFloat(1, nil, nil, nil) }},
		{"ProcessDouble", func(h Hosted) { _, _ = h.ProcessDouble(1, nil, nil, nil) }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			callerTID := currentThreadID()
			test.call(host)
			if test.name == "SetParamValue" {
				// Parameter writes from a non-main thread are queued and
				// applied by the executor. Resume flushes the queue before
				// it returns (X-31).
				if err := host.Resume(); err != nil {
					t.Fatalf("Resume: %v", err)
				}
			}
			got, ok := recorded.last(test.name)
			if !ok {
				switch test.name {
				case "ParamLabel", "ParamName", "CanAutomate":
					// These reads come from the cached parameter table and
					// must not dispatch to the main thread (X-31).
					return
				}
				t.Fatalf("%s was not called on the inner host", test.name)
			}
			switch test.name {
			case "ParamLabel", "ParamName", "CanAutomate":
				t.Errorf("%s dispatched to the inner host instead of using the cache", test.name)
			case "ProcessFloat", "ProcessDouble", "SetTimeInfo", "TakeOutputParameterChanges":
				if got != callerTID {
					t.Errorf("%s ran on thread %d, want the caller's audio thread %d", test.name, got, callerTID)
				}
				if got == executorTID {
					t.Errorf("%s ran on the main-thread executor", test.name)
				}
			default:
				if got != executorTID {
					t.Errorf("%s ran on thread %d, want the main-thread executor %d", test.name, got, executorTID)
				}
			}
		})
	}
}

// panicResumeHosted panics only in Resume so the dispatcher can be checked for
// panic recovery without involving a real plugin.
type panicResumeHosted struct {
	nullHosted
	mu   sync.Mutex
	seen int
}

func (h *panicResumeHosted) Resume() error {
	h.mu.Lock()
	h.seen++
	h.mu.Unlock()
	panic("resume panic")
}

func (h *panicResumeHosted) Describe() Description {
	h.mu.Lock()
	h.seen++
	h.mu.Unlock()
	return h.nullHosted.Describe()
}

func TestMainThreadHostedRecoversInnerPanic(t *testing.T) {
	t.Parallel()
	inner := &panicResumeHosted{}
	main := startMainThread()
	defer main.shutdown()
	host := newMainThreadHosted(inner, main, log.New(io.Discard, "", 0))

	err := host.Resume()
	if err == nil {
		t.Fatal("Resume returned nil for a panicking inner host")
	}
	if message := err.Error(); !strings.Contains(message, "resume panic") || !strings.Contains(message, "main thread") {
		t.Errorf("Resume error = %q, want the panic value and a main-thread message", message)
	}
	// The executor must still accept calls after a task panicked.
	_ = host.Describe()
	inner.mu.Lock()
	seen := inner.seen
	inner.mu.Unlock()
	if seen != 2 {
		t.Fatalf("inner calls = %d, want Resume and Describe", seen)
	}
}

func TestMainThreadHostedWithoutExecutorRunsInline(t *testing.T) {
	t.Parallel()
	recorded := newRecordingHosted()
	host := newMainThreadHosted(recorded, nil, nil)
	callerTID := currentThreadID()
	_ = host.Describe()
	got, ok := recorded.last("Describe")
	if !ok {
		t.Fatal("Describe was not called")
	}
	if got != callerTID {
		t.Fatalf("Describe ran on thread %d, want the caller's thread %d", got, callerTID)
	}
}
