package jack

import (
	"fmt"
	"strings"
	"time"

	"github.com/nyarla/plugwith/logging"
)

// streamStateLogInterval bounds how often the debug stream snapshot is
// emitted while the client is running.
const streamStateLogInterval = time.Second

// streamSnapshot is the detailed JACK stream state reported at debug level.
// The fields mirror the values the runtimes use to process audio and events
// so a log line is enough to reconstruct one client state without attaching a
// debugger.
type streamSnapshot struct {
	Format        string
	Active        bool
	Paused        bool
	Failed        bool
	Mode          processMode
	SampleRate    int
	BufferSize    int
	MaxFrames     int
	Capacity      int
	LastFrames    int
	InChannels    int
	OutChannels   int
	Blocks        uint64
	MIDIInEvents  uint64
	MIDIOutEvents uint64
	Transport     jackTransport
	HasTransport  bool
	XRuns         uint64
	CPULoad       float32
	Realtime      bool
	Ports         []string
}

func (s streamSnapshot) String() string {
	mode := "float32"
	if s.Mode == processModeDouble {
		mode = "float64"
	}
	transportState := "unknown"
	if s.HasTransport {
		transportState = transportStateName(s.Transport.State)
	}
	return fmt.Sprintf(
		"format=%s active=%t paused=%t failed=%t mode=%s sample_rate=%d buffer_size=%d max_frames=%d capacity=%d frames=%d blocks=%d channels=%d/%d midi_in_events=%d midi_out_events=%d transport_state=%s transport_frame=%d transport_valid=%#x tempo=%.2f xruns=%d cpu_load=%.2f%% realtime=%t ports=[%s]",
		s.Format,
		s.Active,
		s.Paused,
		s.Failed,
		mode,
		s.SampleRate,
		s.BufferSize,
		s.MaxFrames,
		s.Capacity,
		s.LastFrames,
		s.Blocks,
		s.InChannels,
		s.OutChannels,
		s.MIDIInEvents,
		s.MIDIOutEvents,
		transportState,
		s.Transport.Frame,
		s.Transport.Valid,
		s.Transport.Tempo,
		s.XRuns,
		s.CPULoad*100,
		s.Realtime,
		strings.Join(s.Ports, ","),
	)
}

func transportStateName(state int) string {
	switch state {
	case jackTransportStop:
		return "stopped"
	case jackTransportRoll:
		return "rolling"
	default:
		return fmt.Sprintf("state(%d)", state)
	}
}

// streamLogState tracks the main-thread cadence of debug stream snapshots and
// detects JACK transport state changes. It is only used from the service
// loop and runtime startup on the main thread.
type streamLogState struct {
	lastDebug     time.Time
	lastTransport int
	hasTransport  bool
}

// tickTransport logs a JACK transport state change at info level. It is
// separated from tick so runtimes can emit the info event without taking a
// full debug snapshot, including port copies and JACK CPU queries.
func (s *streamLogState) tickTransport(logger *logging.Logger, transport jackTransport, hasTransport bool) {
	if logger == nil || !hasTransport {
		return
	}
	if s.hasTransport && transport.State != s.lastTransport {
		logger.Infof("JACK transport changed: %s -> %s (frame=%d tempo=%.2f)",
			transportStateName(s.lastTransport),
			transportStateName(transport.State),
			transport.Frame,
			transport.Tempo)
	}
	s.lastTransport = transport.State
	s.hasTransport = true
}

// tick logs a transport change at info level and a detailed stream snapshot
// at debug level when force is set or the periodic interval elapsed.
func (s *streamLogState) tick(logger *logging.Logger, now time.Time, snapshot streamSnapshot, force bool) {
	if logger == nil {
		return
	}
	s.tickTransport(logger, snapshot.Transport, snapshot.HasTransport)
	if !logger.Enabled(logging.LevelDebug) {
		return
	}
	if !force && !s.lastDebug.IsZero() && now.Sub(s.lastDebug) < streamStateLogInterval {
		return
	}
	s.lastDebug = now
	logger.Debugf("stream state: %s", snapshot.String())
}
