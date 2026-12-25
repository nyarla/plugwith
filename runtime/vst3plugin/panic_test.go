package vst3plugin

import (
	"bytes"
	"io"
	"log"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/internal/panicguard"
	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// panicHosted panics from every method a Bridge can call. It is used to prove
// that a panic raised behind an //export function is converted into the
// export's zero value instead of unwinding into C. Close is safe so cleanup
// can always release the test bridge.
type panicHosted struct {
	pluginhost.Hosted
	message string
}

func (h *panicHosted) fail(method string) {
	panic(h.message + ": " + method)
}

func (h *panicHosted) Describe() pluginhost.Description {
	h.fail("Describe")
	return pluginhost.Description{}
}

func (h *panicHosted) SetCallbacks(pluginhost.Callbacks) { h.fail("SetCallbacks") }
func (h *panicHosted) NumParams() int                    { h.fail("NumParams"); return 0 }

func (h *panicHosted) ParamInfo(int) pluginhost.ParamInfo {
	h.fail("ParamInfo")
	return pluginhost.ParamInfo{}
}

func (h *panicHosted) ParamValue(int) float32 { h.fail("ParamValue"); return 0 }
func (h *panicHosted) SetParamValue(int, float32) {
	h.fail("SetParamValue")
}
func (h *panicHosted) ParamDisplay(int) string { h.fail("ParamDisplay"); return "" }

func (h *panicHosted) ParamDisplayAt(int, float32) string {
	h.fail("ParamDisplayAt")
	return ""
}

func (h *panicHosted) ParamLabel(int) string { h.fail("ParamLabel"); return "" }
func (h *panicHosted) ParamName(int) string  { h.fail("ParamName"); return "" }
func (h *panicHosted) CanAutomate(int) bool  { h.fail("CanAutomate"); return false }

func (h *panicHosted) NumPrograms() int { h.fail("NumPrograms"); return 0 }
func (h *panicHosted) Program() int     { h.fail("Program"); return 0 }
func (h *panicHosted) SetProgram(int)   { h.fail("SetProgram") }
func (h *panicHosted) ProgramName(int) string {
	h.fail("ProgramName")
	return ""
}
func (h *panicHosted) CurrentProgramName() string {
	h.fail("CurrentProgramName")
	return ""
}
func (h *panicHosted) SetCurrentProgramName(string) { h.fail("SetCurrentProgramName") }
func (h *panicHosted) CanReceiveMIDI() bool         { h.fail("CanReceiveMIDI"); return false }
func (h *panicHosted) CanSendMIDI() bool            { h.fail("CanSendMIDI"); return false }

func (h *panicHosted) GetChunk(bool) []byte { h.fail("GetChunk"); return nil }
func (h *panicHosted) SetChunk([]byte, bool) error {
	h.fail("SetChunk")
	return nil
}
func (h *panicHosted) State() ([]byte, error) { h.fail("State"); return nil, nil }
func (h *panicHosted) SetState([]byte) error  { h.fail("SetState"); return nil }
func (h *panicHosted) CanSaveState() bool     { h.fail("CanSaveState"); return false }
func (h *panicHosted) CanRestoreState() bool  { h.fail("CanRestoreState"); return false }
func (h *panicHosted) Latency() (int, bool)   { h.fail("Latency"); return 0, false }
func (h *panicHosted) Tail() (int, bool)      { h.fail("Tail"); return 0, false }
func (h *panicHosted) SetTimeInfo(*vst2.TimeInfo) {
	h.fail("SetTimeInfo")
}
func (h *panicHosted) TakeOutputParameterChanges() []pluginhost.ParamChange {
	h.fail("TakeOutputParameterChanges")
	return nil
}
func (h *panicHosted) SupportsDouble() bool     { h.fail("SupportsDouble"); return false }
func (h *panicHosted) SetSampleRate(float64)    { h.fail("SetSampleRate") }
func (h *panicHosted) SetBlockSize(int)         { h.fail("SetBlockSize") }
func (h *panicHosted) Resume() error            { h.fail("Resume"); return nil }
func (h *panicHosted) Suspend()                 { h.fail("Suspend") }
func (h *panicHosted) HasEditor() bool          { h.fail("HasEditor"); return false }
func (h *panicHosted) EditorCanResize() bool    { h.fail("EditorCanResize"); return false }
func (h *panicHosted) CloseEditor()             { h.fail("CloseEditor") }
func (h *panicHosted) EditorIdle()              { h.fail("EditorIdle") }
func (h *panicHosted) OpenEditor(uintptr) error { h.fail("OpenEditor"); return nil }

func (h *panicHosted) EditorRect() (int, int, bool) {
	h.fail("EditorRect")
	return 0, 0, false
}

func (h *panicHosted) CheckEditorSize(int, int) (int, int, bool) {
	h.fail("CheckEditorSize")
	return 0, 0, false
}

func (h *panicHosted) SetEditorSize(int, int) error {
	h.fail("SetEditorSize")
	return nil
}

func (h *panicHosted) ProcessFloat(int, [][]float32, [][]float32, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	h.fail("ProcessFloat")
	return nil, nil
}

func (h *panicHosted) ProcessDouble(int, [][]float64, [][]float64, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	h.fail("ProcessDouble")
	return nil, nil
}

func (h *panicHosted) Close() error { return nil }

func newPanicBridge(t *testing.T) (*Bridge, *bytes.Buffer, uint64) {
	t.Helper()
	logs := &bytes.Buffer{}
	b := &Bridge{
		logger:     log.New(logs, "", 0),
		host:       &panicHosted{message: "inner plugin exploded"},
		sampleRate: 44100,
		blockSize:  512,
		width:      320,
		height:     240,
	}
	bridgeRegistry.Lock()
	id := bridgeRegistry.next
	bridgeRegistry.next++
	b.id = id
	b.refs = 1
	bridgeRegistry.items[id] = b
	bridgeRegistry.Unlock()
	t.Cleanup(func() {
		// A panic must not leave the bridge lock held. Check without blocking
		// so a regression fails the test instead of hanging the suite.
		if !b.mu.TryLock() {
			t.Errorf("bridge mutex is still locked after a recovered panic")
		} else {
			b.host = nil
			b.mu.Unlock()
		}
		bridgeRegistry.Lock()
		delete(bridgeRegistry.items, id)
		bridgeRegistry.Unlock()
	})
	return b, logs, id
}

func assertVST3PanicReport(t *testing.T, logs *bytes.Buffer, export string) {
	t.Helper()
	text := logs.String()
	if !strings.Contains(text, "panic in "+export+":") {
		t.Fatalf("report = %q, want the %s export name", text, export)
	}
	if !strings.Contains(text, "inner plugin exploded") {
		t.Fatalf("report = %q, want the panic value", text)
	}
	if !strings.Contains(text, "goroutine ") {
		t.Fatalf("report = %q, want a stack trace", text)
	}
}

func TestBridgeValueRecoversPanicAndReturnsZeroValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		call func(id uint64, report func(string)) any
		want any
	}{
		{
			name: "int",
			call: func(id uint64, report func(string)) any {
				return bridgeValue(id, "exportInt", func(*Bridge) int { panic("int panic") })
			},
			want: 0,
		},
		{
			name: "int32",
			call: func(id uint64, report func(string)) any {
				return bridgeValue(id, "exportInt32", func(*Bridge) int32 { panic("int32 panic") })
			},
			want: int32(0),
		},
		{
			name: "float64",
			call: func(id uint64, report func(string)) any {
				return bridgeValue(id, "exportFloat", func(*Bridge) float64 { panic("float panic") })
			},
			want: float64(0),
		},
		{
			name: "bool",
			call: func(id uint64, report func(string)) any {
				return bridgeValue(id, "exportBool", func(*Bridge) bool { panic("bool panic") })
			},
			want: false,
		},
		{
			name: "string",
			call: func(id uint64, report func(string)) any {
				return bridgeValue(id, "exportString", func(*Bridge) string { panic("string panic") })
			},
			want: "",
		},
		{
			name: "byteSlice",
			call: func(id uint64, report func(string)) any {
				return bridgeValue(id, "exportBytes", func(*Bridge) []byte { panic("bytes panic") })
			},
			want: []byte(nil),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, logs, id := newPanicBridge(t)
			got := test.call(id, func(string) {})
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("value = %#v, want %#v", got, test.want)
			}
			if !strings.Contains(logs.String(), "panic in export") {
				t.Fatalf("report = %q, want the export name", logs.String())
			}
		})
	}
}

func TestBridgeVoidRecoversPanic(t *testing.T) {
	t.Parallel()
	_, logs, id := newPanicBridge(t)
	bridgeVoid(id, "goVST3SetSampleRate", func(b *Bridge) {
		b.SetSampleRate(48000)
	})
	assertVST3PanicReport(t, logs, "goVST3SetSampleRate")
}

func TestBridgeValueRecoversPanicsFromEveryHostedMethod(t *testing.T) {
	t.Parallel()
	tests := []struct {
		export  string
		prepare func(*Bridge)
		call    func(t *testing.T, b *Bridge, id uint64)
	}{
		{
			export: "goVST3Initialize",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3Initialize", func(b *Bridge) int {
					if b.Initialize() {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3Initialize = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3SetSampleRate",
			call: func(t *testing.T, b *Bridge, id uint64) {
				bridgeVoid(id, "goVST3SetSampleRate", func(b *Bridge) { b.SetSampleRate(48000) })
			},
		},
		{
			export: "goVST3SetBlockSize",
			call: func(t *testing.T, b *Bridge, id uint64) {
				bridgeVoid(id, "goVST3SetBlockSize", func(b *Bridge) { b.SetBlockSize(256) })
			},
		},
		{
			export: "goVST3SetActive",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3SetActive", func(b *Bridge) int {
					if b.SetActive(true) {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3SetActive = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3AudioInputs",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3AudioInputs", func(b *Bridge) int32 { return int32(b.AudioInputs()) }); got != 0 {
					t.Errorf("goVST3AudioInputs = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3CanReceiveMIDI",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3CanReceiveMIDI", func(b *Bridge) int {
					if b.CanReceiveMIDI() {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3CanReceiveMIDI = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3LatencySamples",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3LatencySamples", func(b *Bridge) uint32 { return b.LatencySamples() }); got != 0 {
					t.Errorf("goVST3LatencySamples = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3TailSamples",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3TailSamples", func(b *Bridge) uint32 { return b.TailSamples() }); got != 0 {
					t.Errorf("goVST3TailSamples = %d, want the recovered zero value", got)
				}
			},
		},
		{
			export: "goVST3ParamCount",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ParamCount", func(b *Bridge) int32 { return int32(b.ParamCount()) }); got != 0 {
					t.Errorf("goVST3ParamCount = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3ParamInfo",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ParamInfo", func(b *Bridge) int {
					if _, ok := b.ParamInfo(0); ok {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3ParamInfo = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3ParamValue",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ParamValue", func(b *Bridge) float64 { return b.ParamValue(0) }); got != 0 {
					t.Errorf("goVST3ParamValue = %v, want 0", got)
				}
			},
		},
		{
			export: "goVST3SetParamValue",
			call: func(t *testing.T, b *Bridge, id uint64) {
				bridgeVoid(id, "goVST3SetParamValue", func(b *Bridge) { b.SetParamValue(0, 0.5) })
			},
		},
		{
			export: "goVST3ParamDisplay",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ParamDisplay", func(b *Bridge) int {
					if b.ParamDisplay(0, 0.5) != "" {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3ParamDisplay = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3CanAutomate",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3CanAutomate", func(b *Bridge) int {
					if b.CanAutomate(0) {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3CanAutomate = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3ProgramCount",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ProgramCount", func(b *Bridge) int32 { return int32(b.ProgramCount()) }); got != 0 {
					t.Errorf("goVST3ProgramCount = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3Program",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3Program", func(b *Bridge) int32 { return int32(b.Program()) }); got != 0 {
					t.Errorf("goVST3Program = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3SetProgram",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3SetProgram", func(b *Bridge) int {
					b.SetProgram(0)
					return 1
				}); got != 0 {
					t.Errorf("goVST3SetProgram = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3ProgramName",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ProgramName", func(b *Bridge) int {
					if b.ProgramName(0) != "" {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3ProgramName = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3CurrentProgramName",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3CurrentProgramName", func(b *Bridge) int {
					if b.CurrentProgramName() != "" {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3CurrentProgramName = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3GetState",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3GetState", func(b *Bridge) int32 {
					return int32(len(b.GetState()))
				}); got != 0 {
					t.Errorf("goVST3GetState = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3SetState",
			call: func(t *testing.T, b *Bridge, id uint64) {
				data := encodeWrapperState(wrapperState{HasInner: true, InnerChunk: []byte{1, 2, 3}})
				if got := bridgeValue(id, "goVST3SetState", func(b *Bridge) int {
					if b.SetState(data) {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3SetState = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3HasEditor",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3HasEditor", func(b *Bridge) int {
					if b.HasEditor() {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3HasEditor = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3OpenEditor",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3OpenEditor", func(b *Bridge) int {
					if b.OpenEditor(1) {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3OpenEditor = %d, want 0", got)
				}
			},
		},
		{
			export:  "goVST3CloseEditor",
			prepare: func(b *Bridge) { b.editorOpen = true },
			call: func(t *testing.T, b *Bridge, id uint64) {
				bridgeVoid(id, "goVST3CloseEditor", func(b *Bridge) { b.CloseEditor() })
			},
		},
		{
			export: "goVST3EditorIdle",
			call: func(t *testing.T, b *Bridge, id uint64) {
				bridgeVoid(id, "goVST3EditorIdle", func(b *Bridge) { b.EditorIdle() })
			},
		},
		{
			export: "goVST3EditorSize",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3EditorSize", func(b *Bridge) int {
					if _, _, ok := b.EditorSize(); ok {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3EditorSize = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3EditorCanResize",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3EditorCanResize", func(b *Bridge) int {
					if b.EditorCanResize() {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3EditorCanResize = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3CheckEditorSize",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3CheckEditorSize", func(b *Bridge) int {
					if _, _, ok := b.CheckEditorSize(320, 240); ok {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3CheckEditorSize = %d, want 0", got)
				}
			},
		},
		{
			export: "goVST3SetEditorSize",
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3SetEditorSize", func(b *Bridge) int {
					if b.SetEditorSize(320, 240) {
						return 1
					}
					return 0
				}); got != 0 {
					t.Errorf("goVST3SetEditorSize = %d, want 0", got)
				}
			},
		},
		{
			export:  "goVST3ProcessFloat",
			prepare: func(b *Bridge) { b.active = true },
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ProcessFloat", func(b *Bridge) int {
					return processFloatWithRecovery(b, 16, nil, nil, nil)
				}); got != 0 {
					t.Errorf("goVST3ProcessFloat = %d, want 0", got)
				}
			},
		},
		{
			export:  "goVST3ProcessDouble",
			prepare: func(b *Bridge) { b.active = true },
			call: func(t *testing.T, b *Bridge, id uint64) {
				if got := bridgeValue(id, "goVST3ProcessDouble", func(b *Bridge) int {
					return processDoubleWithRecovery(b, 16, nil, nil, nil)
				}); got != 0 {
					t.Errorf("goVST3ProcessDouble = %d, want 0", got)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.export, func(t *testing.T) {
			b, logs, id := newPanicBridge(t)
			if test.prepare != nil {
				test.prepare(b)
			}
			test.call(t, b, id)
			assertVST3PanicReport(t, logs, test.export)
		})
	}
}

// The exports below do not call the inner plugin in the current Bridge
// implementation, so they cannot be made to panic through a Hosted stub. They
// still run through the same bridgeValue/bridgeVoid guard; these cases assert
// the ordinary result rather than a recovered panic.
func TestVST3ExportsWithoutANativePanicPath(t *testing.T) {
	t.Parallel()
	t.Run("SetProcessing", func(t *testing.T) {
		b, logs, id := newPanicBridge(t)
		_ = b
		if got := bridgeValue(id, "goVST3SetProcessing", func(b *Bridge) int {
			if b.SetProcessing(true) {
				return 1
			}
			return 0
		}); got != 1 {
			t.Fatalf("goVST3SetProcessing = %d, want 1", got)
		}
		if logs.Len() != 0 {
			t.Fatalf("unexpected report: %s", logs.String())
		}
	})

	t.Run("TakeEditorResize", func(t *testing.T) {
		b, _, id := newPanicBridge(t)
		if got := bridgeValue(id, "goVST3TakeEditorResize", func(b *Bridge) int {
			if _, _, ok := b.takeEditorResize(); ok {
				return 1
			}
			return 0
		}); got != 0 {
			t.Fatalf("goVST3TakeEditorResize(empty) = %d, want 0", got)
		}
		b.queueResize(640, 480)
		if got := bridgeValue(id, "goVST3TakeEditorResize", func(b *Bridge) int {
			if _, _, ok := b.takeEditorResize(); ok {
				return 1
			}
			return 0
		}); got != 1 {
			t.Fatalf("goVST3TakeEditorResize = %d, want 1", got)
		}
	})

	t.Run("OutputEvent", func(t *testing.T) {
		b, _, id := newPanicBridge(t)
		b.lastEvents = []pluginhost.MIDIEvent{{Frame: 3, Data: []byte{0x90, 60, 100}}}
		if got := bridgeValue(id, "goVST3OutputEventCount", func(b *Bridge) int32 {
			b.mu.Lock()
			defer b.mu.Unlock()
			return int32(len(b.lastEvents))
		}); got != 1 {
			t.Fatalf("goVST3OutputEventCount = %d, want 1", got)
		}
	})

	t.Run("TakeAutomateEvent", func(t *testing.T) {
		b, _, _ := newPanicBridge(t)
		b.queueAutomationEdit(2, 0.25)
		event, ok := b.takeAutomationEdit()
		if !ok {
			t.Fatal("takeAutomationEdit returned no event")
		}
		if event.kind != editAutomate || event.param != 2 || event.value != 0.25 {
			t.Fatalf("edit = %+v", event)
		}
	})

	t.Run("TakeControlEvent", func(t *testing.T) {
		b, _, _ := newPanicBridge(t)
		b.queueControlEdit(editBeginEdit, 2, 0)
		event, ok := b.takeControlEdit()
		if !ok {
			t.Fatal("takeControlEdit returned no event")
		}
		if event.kind != editBeginEdit || event.param != 2 {
			t.Fatalf("edit = %+v", event)
		}
	})
}

func TestProcessExportsReleaseBridgeLockOnPanic(t *testing.T) {
	t.Parallel()
	tests := []struct {
		export string
		call   func(b *Bridge, id uint64) int
	}{
		{
			export: "goVST3ProcessFloat",
			call: func(b *Bridge, id uint64) int {
				return bridgeValue(id, "goVST3ProcessFloat", func(b *Bridge) int {
					return processFloatWithRecovery(b, 16, nil, nil, nil)
				})
			},
		},
		{
			export: "goVST3ProcessDouble",
			call: func(b *Bridge, id uint64) int {
				return bridgeValue(id, "goVST3ProcessDouble", func(b *Bridge) int {
					return processDoubleWithRecovery(b, 16, nil, nil, nil)
				})
			},
		},
	}
	for _, test := range tests {
		t.Run(test.export, func(t *testing.T) {
			b, logs, id := newPanicBridge(t)
			b.active = true
			if got := test.call(b, id); got != 0 {
				t.Fatalf("call = %d, want 0", got)
			}
			if !b.mu.TryLock() {
				t.Fatal("bridge mutex is still locked after a recovered process panic")
			}
			b.mu.Unlock()
			assertVST3PanicReport(t, logs, test.export)
		})
	}
}

func TestBridgePanicReportFallsBackToStderr(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldStderr := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = oldStderr }()

	b := &Bridge{host: &panicHosted{message: "inner plugin exploded"}}
	panicguard.Value("goVST3ParamCount", bridgePanicReport(b), func() int {
		panic("logger is not configured")
	})
	panicguard.Value("goVST3ParamCount", bridgePanicReport(nil), func() int {
		panic("bridge is not configured")
	})
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "logger is not configured") {
		t.Fatalf("stderr = %q, want the bridge logger fallback", text)
	}
	if !strings.Contains(text, "bridge is not configured") {
		t.Fatalf("stderr = %q, want the nil bridge fallback", text)
	}
}

func TestBridgeValueReportsRepeatedPanics(t *testing.T) {
	t.Parallel()
	_, logs, id := newPanicBridge(t)
	for i := 0; i < 3; i++ {
		if got := bridgeValue(id, "goVST3ParamCount", func(b *Bridge) int32 {
			return int32(b.ParamCount())
		}); got != 0 {
			t.Fatalf("call %d = %d, want 0", i, got)
		}
	}
	if got := strings.Count(logs.String(), "panic in goVST3ParamCount:"); got != 3 {
		t.Fatalf("panic reports = %d, want 3\n%s", got, logs.String())
	}
}

func TestBridgeValueHandlesUnknownBridge(t *testing.T) {
	t.Parallel()
	const missing = ^uint64(0)
	if got := bridgeValue(missing, "goVST3ParamCount", func(b *Bridge) int32 {
		t.Fatal("fn was called for a missing bridge")
		return 0
	}); got != 0 {
		t.Errorf("bridgeValue = %d, want 0", got)
	}
	bridgeVoid(missing, "goVST3CloseEditor", func(b *Bridge) {
		t.Fatal("fn was called for a missing bridge")
	})
}

func TestBridgeCreateRetainRelease(t *testing.T) {
	t.Setenv("PLUGWITH_VST3_PLUGIN", "")
	t.Setenv("PLUGWITH_VST3_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST3_CONFIG", "")

	id := newBridge()
	if id == 0 {
		t.Fatal("newBridge returned 0")
	}
	t.Cleanup(func() { releaseBridge(id) })

	if b := lookupBridge(id); b == nil {
		t.Fatal("created bridge is not registered")
	}
	if retainBridge(id) == nil {
		t.Fatal("retainBridge returned nil")
	}
	releaseBridge(id)
	if b := lookupBridge(id); b == nil {
		t.Fatal("bridge was released while a reference remained")
	}
	releaseBridge(id)
	if b := lookupBridge(id); b != nil {
		t.Fatal("bridge is still registered after the last release")
	}
}
