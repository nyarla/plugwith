package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import "unsafe"

// MIDIEvent is a raw MIDI 1.0 message at a sample offset within a block.
// Data is copied. Messages longer than MaxMIDIEventSize are truncated to that
// size, which is the capacity of the C bridge's fixed-size event structure.
type MIDIEvent struct {
	Frame uint32
	Data  []byte
}

const (
	// MaxMIDIEventSize is the largest MIDI message accepted in one event.
	MaxMIDIEventSize = int(C.PWVST3_EVENT_DATA_SIZE)
	// MaxOutputEvents is the number of output events the shim keeps per
	// block. Events beyond this limit are discarded.
	MaxOutputEvents = int(C.PWVST3_MAX_OUTPUT_EVENTS)
	// MaxPendingParameterChanges is the number of editor parameter edits the
	// shim keeps while the host drains them. Newer edits beyond the limit
	// are discarded.
	MaxPendingParameterChanges = int(C.PWVST3_MAX_PARAMETER_CHANGES)
	// MaxParameters and MaxProgramLists bound controller enumeration.
	MaxParameters   = int(C.PWVST3_MAX_PARAMETERS)
	MaxProgramLists = int(C.PWVST3_MAX_PROGRAM_LISTS)
)

// maxMIDIEventSize is kept as the unexported name used by array sizing.
const maxMIDIEventSize = MaxMIDIEventSize

// ParameterChange is one parameter value. SampleOffset is meaningful for
// output automation; editor edits use offset 0.
type ParameterChange struct {
	ID           uint32
	SampleOffset int
	Value        float64
}

// ProcessContext mirrors Vst::ProcessContext. The Chord field is not exposed
// because this host does not use it; all other fields are preserved.
type ProcessContext struct {
	State                 uint32
	SampleRate            float64
	ProjectTimeSamples    int64
	SystemTime            int64
	ContinuousTimeSamples int64
	ProjectTimeMusic      float64
	BarPositionMusic      float64
	CycleStartMusic       float64
	CycleEndMusic         float64
	Tempo                 float64
	TimeSigNumerator      int32
	TimeSigDenominator    int32
	SMPTEOffsetSubframes  int32
	FrameRateFPS          int32
	FrameRateFlags        int32
	SamplesToNextClock    int32
}

// ProcessContext state flags from Vst::ProcessContext::StatesAndFlags.
const (
	ProcessPlaying          uint32 = 1 << 1
	ProcessCycleActive      uint32 = 1 << 2
	ProcessRecording        uint32 = 1 << 3
	ProcessSystemTimeValid  uint32 = 1 << 8
	ProcessContTimeValid    uint32 = 1 << 17
	ProcessProjectTimeValid uint32 = 1 << 9
	ProcessBarPositionValid uint32 = 1 << 11
	ProcessCycleValid       uint32 = 1 << 12
	ProcessTempoValid       uint32 = 1 << 10
	ProcessTimeSigValid     uint32 = 1 << 13
	ProcessChordValid       uint32 = 1 << 18
	ProcessSMPTEValid       uint32 = 1 << 14
	ProcessClockValid       uint32 = 1 << 15
)

// Frame rate flags from Vst::FrameRate::FrameRateFlags.
const (
	FrameRatePullDown uint32 = 1 << 0
	FrameRateDrop     uint32 = 1 << 1
)

func (c ProcessContext) toC() C.pwvst3_process_context {
	return C.pwvst3_process_context{
		state:                   C.uint32_t(c.State),
		sample_rate:             C.double(c.SampleRate),
		project_time_samples:    C.int64_t(c.ProjectTimeSamples),
		system_time:             C.int64_t(c.SystemTime),
		continuous_time_samples: C.int64_t(c.ContinuousTimeSamples),
		project_time_music:      C.double(c.ProjectTimeMusic),
		bar_position_music:      C.double(c.BarPositionMusic),
		cycle_start_music:       C.double(c.CycleStartMusic),
		cycle_end_music:         C.double(c.CycleEndMusic),
		tempo:                   C.double(c.Tempo),
		time_sig_numerator:      C.int32_t(c.TimeSigNumerator),
		time_sig_denominator:    C.int32_t(c.TimeSigDenominator),
		smpte_offset_subframes:  C.int32_t(c.SMPTEOffsetSubframes),
		frame_rate_fps:          C.int32_t(c.FrameRateFPS),
		frame_rate_flags:        C.int32_t(c.FrameRateFlags),
		samples_to_next_clock:   C.int32_t(c.SamplesToNextClock),
	}
}

func processContextFromC(c C.pwvst3_process_context) ProcessContext {
	return ProcessContext{
		State:                 uint32(c.state),
		SampleRate:            float64(c.sample_rate),
		ProjectTimeSamples:    int64(c.project_time_samples),
		SystemTime:            int64(c.system_time),
		ContinuousTimeSamples: int64(c.continuous_time_samples),
		ProjectTimeMusic:      float64(c.project_time_music),
		BarPositionMusic:      float64(c.bar_position_music),
		CycleStartMusic:       float64(c.cycle_start_music),
		CycleEndMusic:         float64(c.cycle_end_music),
		Tempo:                 float64(c.tempo),
		TimeSigNumerator:      int32(c.time_sig_numerator),
		TimeSigDenominator:    int32(c.time_sig_denominator),
		SMPTEOffsetSubframes:  int32(c.smpte_offset_subframes),
		FrameRateFPS:          int32(c.frame_rate_fps),
		FrameRateFlags:        int32(c.frame_rate_flags),
		SamplesToNextClock:    int32(c.samples_to_next_clock),
	}
}

func makeMIDIEvents(events []MIDIEvent) []C.pwvst3_midi_event {
	if len(events) == 0 {
		return nil
	}
	out := make([]C.pwvst3_midi_event, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		var cEvent C.pwvst3_midi_event
		cEvent.frame = C.uint32_t(event.Frame)
		size := len(event.Data)
		if size > maxMIDIEventSize {
			size = maxMIDIEventSize
		}
		cEvent.size = C.uint32_t(size)
		dst := unsafe.Slice((*byte)(unsafe.Pointer(&cEvent.data[0])), size)
		copy(dst, event.Data[:size])
		out = append(out, cEvent)
	}
	return out
}
