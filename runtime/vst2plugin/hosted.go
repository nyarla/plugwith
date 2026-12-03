// Package vst2plugin implements the plugin side of the VST2 ABI on top of the
// plugwith format packages. The shared library built from cmd/plugwith-vst2
// can be loaded by any VST2 host and hosts one VST2, VST3 or CLAP plugin
// inside it.
package vst2plugin

import (
	"unsafe"

	"pipelined.dev/audio/vst2"
)

// MIDIEvent is a raw MIDI message at a sample offset inside a process block.
type MIDIEvent struct {
	Frame int32
	Data  []byte
}

// Description is the identity and audio layout of the hosted plugin.
type Description struct {
	Name         string
	Vendor       string
	Product      string
	Version      int32
	UniqueID     int32
	Category     int32
	Inputs       int
	Outputs      int
	IsInstrument bool
}

// ParamInfo is the format-independent parameter description used to answer
// the VST2 parameter opcodes. Values are normalized to [0, 1].
type ParamInfo struct {
	// ID is the stable parameter identifier used by VST3 and CLAP. It is 0
	// for VST2 plugins, which identify parameters by index.
	ID      uint32
	Name    string
	Short   string
	Unit    string
	Value   float32
	Default float32
	// StepCount is the number of discrete steps, or 0 for a continuous
	// parameter.
	StepCount int32
	// Flags is the raw format-specific flag word.
	Flags int32
	// Switch, IntegerRange and FloatSteps mirror the VST2
	// VstParameterProperties flags.
	Switch       bool
	IntegerRange bool
	MinInteger   int32
	MaxInteger   int32
	FloatSteps   bool
	Step         float32
	LargeStep    float32
	ReadOnly     bool
	Automatable  bool
}

// hosted is one VST2, VST3 or CLAP plugin loaded inside the VST2 wrapper.
//
// Parameter values are normalized to [0, 1] because that is what the VST2
// host sends and reads. Process methods receive and return flat channel
// slices in plugin order. Implementations must tolerate buffers that are
// larger than frames.
type hosted interface {
	Describe() Description

	NumParams() int
	ParamInfo(index int) ParamInfo
	ParamValue(index int) float32
	SetParamValue(index int, value float32)
	ParamDisplay(index int) string
	ParamLabel(index int) string
	ParamName(index int) string
	CanAutomate(index int) bool

	NumPrograms() int
	Program() int
	SetProgram(index int)
	ProgramName(index int) string
	CurrentProgramName() string
	SetCurrentProgramName(name string)

	CanReceiveMIDI() bool
	CanSendMIDI() bool

	// GetChunk returns the format-specific state, or nil when the plugin
	// does not expose state to this host.
	GetChunk(isProgram bool) []byte
	SetChunk(data []byte, isProgram bool) error

	SupportsDouble() bool
	SetSampleRate(rate float64)
	SetBlockSize(frames int)
	Resume() error
	Suspend()

	ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error)
	ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error)

	HasEditor() bool
	EditorRect() (width, height int, ok bool)
	OpenEditor(parent uintptr) error
	CloseEditor()
	EditorIdle()

	Close() error
}

// fillProperties copies p into the VST2 parameter properties buffer. The
// layout comes from pipelined.dev/audio/vst2 so it stays in sync with the SDK.
func (p ParamInfo) fillProperties(dst unsafe.Pointer) {
	if dst == nil {
		return
	}
	buf := (*vst2.ParameterProperties)(dst)
	*buf = vst2.ParameterProperties{}
	buf.StepFloat = p.Step
	buf.LargeStepFloat = p.LargeStep
	copyASCII(unsafe.Slice((*byte)(unsafe.Pointer(&buf.Label)), len(buf.Label)), p.Unit)
	if p.Switch {
		buf.Flags |= vst2.ParameterIsSwitch
	}
	if p.IntegerRange {
		buf.Flags |= vst2.ParameterUsesIntegerMinMax
		buf.MinInteger = p.MinInteger
		buf.MaxInteger = p.MaxInteger
		buf.StepInteger = 1
		buf.LargeStepInteger = 1
	}
	if p.FloatSteps {
		buf.Flags |= vst2.ParameterUsesFloatStep
	}
	copyASCII(unsafe.Slice((*byte)(unsafe.Pointer(&buf.ShortLabel)), len(buf.ShortLabel)), p.Short)
}
