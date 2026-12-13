package clap

import (
	core "github.com/nyarla/plugwith/lib/clap"
)

// Version is a CLAP API/ABI version.
type Version = core.Version

// AudioPort describes one CLAP audio port. It is an alias of
// lib/clap.AudioPort so callers can exchange port values between the two
// packages without conversion.
type AudioPort = core.AudioPort

// NotePort describes one CLAP note port. It is an alias of
// lib/clap.NotePort.
type NotePort = core.NotePort

// ParamInfo describes one CLAP parameter. It is an alias of
// lib/clap.Parameter: values are plain values in the [Min, Max] range.
type ParamInfo = core.Parameter

// ParameterClear is one clap_host_params.clear request. It is an alias of
// lib/clap.ParameterClear so callers do not have to import the library
// package to inspect Requests.ParameterClear.
type ParameterClear = core.ParameterClear

// Requests reports the host requests a plugin made since the last call. It
// mirrors lib/clap.Requests so the JACK client and the wrappers can answer
// every clap_host request kind instead of only the three legacy flags. The
// ParameterClear slice makes the value non-comparable; use Empty to test for
// a drained request set.
type Requests struct {
	Restart          bool
	Process          bool
	Callback         bool
	ParameterRescan  uint32
	ParameterClear   []core.ParameterClear
	ParameterFlush   bool
	StateDirty       bool
	LatencyChanged   bool
	TailChanged      bool
	AudioPortsRescan uint32
	NotePortsRescan  uint32
}

// Empty reports whether no request is pending.
func (r Requests) Empty() bool {
	return !r.Restart && !r.Process && !r.Callback &&
		r.ParameterRescan == 0 && len(r.ParameterClear) == 0 &&
		!r.ParameterFlush && !r.StateDirty && !r.LatencyChanged &&
		!r.TailChanged && r.AudioPortsRescan == 0 && r.NotePortsRescan == 0
}

// GUIRequests reports the GUI requests a plugin sent to the host since the
// last call. It is an alias of lib/clap.GUIRequests.
type GUIRequests = core.GUIRequests

// GUIApiX11 is the CLAP windowing API name for X11.
const GUIApiX11 = core.GUIApiX11

// Note dialect bits from clap/ext/note-ports.h.
const (
	// NoteDialectCLAP is the native clap_event_note encoding.
	NoteDialectCLAP = core.NoteDialectCLAP
	// NoteDialectMIDI is raw clap_event_midi.
	NoteDialectMIDI = core.NoteDialectMIDI
	// NoteDialectMIDIMPE is clap_event_midi with MPE semantics.
	NoteDialectMIDIMPE = core.NoteDialectMIDIMPE
	// NoteDialectMIDI2 is clap_event_midi2.
	NoteDialectMIDI2 = core.NoteDialectMIDI2
)

// Parameter flags from clap/ext/params.h.
const (
	ParamIsStepped     = core.ParamIsStepped
	ParamIsPeriodic    = core.ParamIsPeriodic
	ParamIsHidden      = core.ParamIsHidden
	ParamIsReadonly    = core.ParamIsReadonly
	ParamIsBypass      = core.ParamIsBypass
	ParamIsAutomatable = core.ParamIsAutomatable
	ParamIsEnum        = core.ParamIsEnum
)

// Parameter rescan flags from clap/ext/params.h.
const (
	ParamRescanValues = core.ParamRescanValues
	ParamRescanText   = core.ParamRescanText
	ParamRescanInfo   = core.ParamRescanInfo
	ParamRescanAll    = core.ParamRescanAll
)

// Parameter clear flags from clap/ext/params.h.
const (
	ParamClearAll         = core.ParamClearAll
	ParamClearAutomations = core.ParamClearAutomations
	ParamClearModulations = core.ParamClearModulations
)
