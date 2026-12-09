package clap

import core "github.com/nyarla/plugwith/lib/clap"

// ProcessContext mirrors clap_event_transport_t. Positions use the CLAP
// fixed-point factors CLAP_BEATTIME_FACTOR and CLAP_SECTIME_FACTOR (1 << 31).
type ProcessContext = core.ProcessContext

// Transport flags from clap/events.h.
const (
	TransportHasTempo           = core.TransportHasTempo
	TransportHasBeatsTimeline   = core.TransportHasBeatsTimeline
	TransportHasSecondsTimeline = core.TransportHasSecondsTimeline
	TransportHasTimeSignature   = core.TransportHasTimeSignature
	TransportIsPlaying          = core.TransportIsPlaying
	TransportIsRecording        = core.TransportIsRecording
	TransportIsLoopActive       = core.TransportIsLoopActive
	TransportIsWithinPreRoll    = core.TransportIsWithinPreRoll
)

// SetProcessContext supplies the transport passed to every process call. The
// fields are used as-is; the host is responsible for advancing positions
// between blocks. Pass nil to clear it.
func (i *Instance) SetProcessContext(context *ProcessContext) {
	if i == nil || i.core == nil {
		return
	}
	i.core.SetProcessContext(context)
}

// ClearProcessContext removes the transport from process calls.
func (i *Instance) ClearProcessContext() {
	if i == nil || i.core == nil {
		return
	}
	i.core.ClearProcessContext()
}

// ProcessContext returns the transport supplied to process calls.
func (i *Instance) ProcessContext() (ProcessContext, bool) {
	if i == nil || i.core == nil {
		return ProcessContext{}, false
	}
	return i.core.ProcessContext()
}
