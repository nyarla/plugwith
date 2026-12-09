package vst3

import (
	core "github.com/nyarla/plugwith/lib/vst3"
)

// ParameterChange is one output parameter change emitted during a process
// call. ID is the stable VST3 parameter ID; SampleOffset is the frame inside
// the processed block; Value is normalized to [0, 1]. It is an alias of
// lib/vst3.ParameterChange so callers can exchange values between packages.
type ParameterChange = core.ParameterChange

// ProcessContext is the transport context passed to the plugin with each
// process call. It is an alias of lib/vst3.ProcessContext.
type ProcessContext = core.ProcessContext

// Process-context state flags. They mirror Vst::ProcessContext::StatesAndFlags.
const (
	ProcessPlaying          = core.ProcessPlaying
	ProcessCycleActive      = core.ProcessCycleActive
	ProcessRecording        = core.ProcessRecording
	ProcessSystemTimeValid  = core.ProcessSystemTimeValid
	ProcessContTimeValid    = core.ProcessContTimeValid
	ProcessProjectTimeValid = core.ProcessProjectTimeValid
	ProcessBarPositionValid = core.ProcessBarPositionValid
	ProcessCycleValid       = core.ProcessCycleValid
	ProcessTempoValid       = core.ProcessTempoValid
	ProcessTimeSigValid     = core.ProcessTimeSigValid
	ProcessSMPTEValid       = core.ProcessSMPTEValid
	ProcessClockValid       = core.ProcessClockValid
)

// SetProcessContext sets the transport used by subsequent process calls. The
// lib/vst3 instance advances projectTimeSamples and continuousTimeSamples by
// the processed frame count after every block; all other fields are preserved
// until the caller supplies a new context.
func (i *Instance) SetProcessContext(ctx ProcessContext) {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return
	}
	i.core.SetProcessContext(ctx)
}

// ClearProcessContext removes the transport context, restoring the lib/vst3
// default context that is advanced from the processed sample count.
func (i *Instance) ClearProcessContext() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return
	}
	i.core.ClearProcessContext()
}

// ProcessContext returns the transport used by the most recent process call.
func (i *Instance) ProcessContext() ProcessContext {
	if i == nil {
		return ProcessContext{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return ProcessContext{}
	}
	return i.core.ProcessContext()
}

// OutputParameterChanges returns the automation the plugin emitted during the
// most recent process call. The slice is a copy and is cleared by the next
// process call.
func (i *Instance) OutputParameterChanges() []ParameterChange {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil
	}
	changes := i.core.OutputParameterChanges()
	if len(changes) == 0 {
		return nil
	}
	out := make([]ParameterChange, len(changes))
	copy(out, changes)
	return out
}
