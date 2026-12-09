package pluginhost

import (
	"errors"

	"github.com/nyarla/plugwith/lib/vst2"
)

// nullHosted is the pass-through plugin used when no inner plugin is
// configured or the configured plugin failed to load. It keeps the wrapper
// loadable in hosts that do not cope with a nil plugin entry point.
type nullHosted struct {
	name string
}

// NewNull returns the pass-through plugin used by an unconfigured wrapper.
func NewNull(name string) Hosted {
	if name == "" {
		name = "plugwith (unconfigured)"
	}
	return &nullHosted{name: name}
}

func (n *nullHosted) SetCallbacks(Callbacks) {}

func (n *nullHosted) Describe() Description {
	return Description{
		Name:     n.name,
		Vendor:   "nyarla",
		Product:  "plugwith",
		Version:  0,
		UniqueID: UniqueIDFor(n.name),
		Category: 1,
		Inputs:   2,
		Outputs:  2,
	}
}

func (n *nullHosted) NumParams() int                                 { return 0 }
func (n *nullHosted) ParamInfo(index int) ParamInfo                  { return ParamInfo{} }
func (n *nullHosted) ParamValue(index int) float32                   { return 0 }
func (n *nullHosted) SetParamValue(index int, value float32)         {}
func (n *nullHosted) ParamDisplay(index int) string                  { return "" }
func (n *nullHosted) ParamDisplayAt(index int, value float32) string { return "" }
func (n *nullHosted) ParamLabel(index int) string                    { return "" }
func (n *nullHosted) ParamName(index int) string                     { return "" }
func (n *nullHosted) CanAutomate(index int) bool                     { return false }
func (n *nullHosted) NumPrograms() int                               { return 0 }
func (n *nullHosted) Program() int                                   { return 0 }
func (n *nullHosted) SetProgram(index int)                           {}
func (n *nullHosted) ProgramName(index int) string                   { return "" }
func (n *nullHosted) CurrentProgramName() string                     { return "" }

func (n *nullHosted) SetCurrentProgramName(name string)          {}
func (n *nullHosted) CanReceiveMIDI() bool                       { return false }
func (n *nullHosted) CanSendMIDI() bool                          { return false }
func (n *nullHosted) GetChunk(isProgram bool) []byte             { return nil }
func (n *nullHosted) SetChunk(data []byte, isProgram bool) error { return nil }
func (n *nullHosted) State() ([]byte, error) {
	return nil, errors.New("pass-through plugin has no state")
}
func (n *nullHosted) SetState(data []byte) error {
	return errors.New("pass-through plugin has no state")
}
func (n *nullHosted) CanSaveState() bool              { return false }
func (n *nullHosted) CanRestoreState() bool           { return false }
func (n *nullHosted) Latency() (int, bool)            { return 0, false }
func (n *nullHosted) Tail() (int, bool)               { return 0, false }
func (n *nullHosted) SetTimeInfo(info *vst2.TimeInfo) {}
func (n *nullHosted) TakeOutputParameterChanges() []ParamChange {
	return nil
}
func (n *nullHosted) SupportsDouble() bool         { return true }
func (n *nullHosted) SetSampleRate(rate float64)   {}
func (n *nullHosted) SetBlockSize(frames int)      {}
func (n *nullHosted) Resume() error                { return nil }
func (n *nullHosted) Suspend()                     {}
func (n *nullHosted) HasEditor() bool              { return false }
func (n *nullHosted) EditorRect() (int, int, bool) { return 0, 0, false }
func (n *nullHosted) EditorCanResize() bool        { return false }
func (n *nullHosted) CheckEditorSize(width, height int) (int, int, bool) {
	return width, height, width > 0 && height > 0
}
func (n *nullHosted) SetEditorSize(width, height int) error { return nil }
func (n *nullHosted) OpenEditor(uintptr) error              { return nil }
func (n *nullHosted) CloseEditor()                          {}
func (n *nullHosted) EditorIdle()                           {}
func (n *nullHosted) Close() error                          { return nil }

func (n *nullHosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	copyFloatChannels(frames, inputs, outputs)
	return nil, nil
}

func (n *nullHosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	copyDoubleChannels(frames, inputs, outputs)
	return nil, nil
}

func copyFloatChannels(frames int, inputs, outputs [][]float32) {
	for ch := 0; ch < len(outputs); ch++ {
		dst := outputs[ch]
		n := frames
		if n > len(dst) {
			n = len(dst)
		}
		if ch < len(inputs) && len(inputs[ch]) >= n {
			copy(dst[:n], inputs[ch][:n])
		} else {
			clear(dst[:n])
		}
	}
}

func copyDoubleChannels(frames int, inputs, outputs [][]float64) {
	for ch := 0; ch < len(outputs); ch++ {
		dst := outputs[ch]
		n := frames
		if n > len(dst) {
			n = len(dst)
		}
		if ch < len(inputs) && len(inputs[ch]) >= n {
			copy(dst[:n], inputs[ch][:n])
		} else {
			clear(dst[:n])
		}
	}
}
