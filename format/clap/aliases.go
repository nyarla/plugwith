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

// Requests reports the host requests a plugin made since the last call.
// lib/clap reports additional request kinds (parameter rescan/flush, state
// dirty, latency/tail changes and port rescans); this adapter keeps the
// original comparable three-flag shape used by the JACK client and the
// wrappers.
type Requests struct {
	Restart  bool
	Process  bool
	Callback bool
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
