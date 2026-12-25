package vst3plugin

import (
	"fmt"
	"time"

	"github.com/nyarla/plugwith/logging"
)

// streamStateLogInterval bounds how often the debug stream snapshot is
// emitted while the wrapper is running.
const streamStateLogInterval = time.Second

// streamSnapshot captures the detailed VST3 wrapper stream state reported at
// debug level. The fields mirror the values used on the audio path so a single
// log line can reconstruct the wrapper state without attaching a debugger.
type streamSnapshot struct {
	Format              string
	Plugin              string
	Name                string
	Active              bool
	EditorOpen          bool
	Closed              bool
	Precision           string
	SampleRate          float64
	BufferSize          int
	InChannels          int
	OutChannels         int
	Params              int
	Programs            int
	Latency             int
	LatencyKnown        bool
	Tail                int
	TailKnown           bool
	MIDIReceive         bool
	MIDISend            bool
	TimeInfo            bool
	Debug               bool
	EditorWidth         int
	EditorHeight        int
	Blocks              uint64
	LastFrames          int
	MIDIInEvents        uint64
	MIDIOutEvents       uint64
	PendingEvents       int
	PendingParamChanges int
	AutomationPending   int
	AutomationDropped   uint64
	ControlPending      int
	ControlDropped      uint64
	PendingResize       bool
	ProcessFailures     uint64
}

func (s streamSnapshot) String() string {
	precision := s.Precision
	if precision == "" {
		precision = "unknown"
	}
	return fmt.Sprintf(
		"format=%s plugin=%q name=%q active=%t editor_open=%t closed=%t mode=%s sample_rate=%.0f buffer_size=%d channels=%d/%d params=%d programs=%d latency=%d latency_known=%t tail=%d tail_known=%t midi_receive=%t midi_send=%t time_info=%t debug=%t editor_size=%dx%d blocks=%d frames=%d midi_in_events=%d midi_out_events=%d pending_events=%d pending_param_changes=%d automation_pending=%d automation_dropped=%d control_pending=%d control_dropped=%d pending_resize=%t process_failures=%d",
		s.Format,
		s.Plugin,
		s.Name,
		s.Active,
		s.EditorOpen,
		s.Closed,
		precision,
		s.SampleRate,
		s.BufferSize,
		s.InChannels,
		s.OutChannels,
		s.Params,
		s.Programs,
		s.Latency,
		s.LatencyKnown,
		s.Tail,
		s.TailKnown,
		s.MIDIReceive,
		s.MIDISend,
		s.TimeInfo,
		s.Debug,
		s.EditorWidth,
		s.EditorHeight,
		s.Blocks,
		s.LastFrames,
		s.MIDIInEvents,
		s.MIDIOutEvents,
		s.PendingEvents,
		s.PendingParamChanges,
		s.AutomationPending,
		s.AutomationDropped,
		s.ControlPending,
		s.ControlDropped,
		s.PendingResize,
		s.ProcessFailures,
	)
}

// streamLogState tracks the main-thread cadence of debug stream snapshots.
// It is protected by Bridge.mu.
type streamLogState struct {
	lastDebug time.Time
}

// logStreamStateLocked emits a detailed stream snapshot at debug level.
// Bridge.mu must be held.
func (b *Bridge) logStreamStateLocked(force bool) {
	if b == nil {
		return
	}
	logger := b.leveledLogger()
	if logger == nil || !logger.Enabled(logging.LevelDebug) {
		return
	}
	now := time.Now()
	if !force && !b.streamLogs.lastDebug.IsZero() && now.Sub(b.streamLogs.lastDebug) < streamStateLogInterval {
		return
	}
	b.streamLogs.lastDebug = now
	snapshot := b.streamSnapshotLocked()
	logger.Debugf("stream state: %s", snapshot.String())
}

// streamSnapshotLocked builds a snapshot. Bridge.mu must be held.
func (b *Bridge) streamSnapshotLocked() streamSnapshot {
	automationPending, automationDropped := b.automationEdits.stats()
	controlPending, controlDropped := b.controlEdits.stats()
	b.resizeMu.Lock()
	pendingResize := b.pendingResize
	b.resizeMu.Unlock()
	return streamSnapshot{
		Format:              "VST3",
		Plugin:              b.cfg.Plugin,
		Name:                b.name,
		Active:              b.active,
		EditorOpen:          b.editorOpen,
		Closed:              b.closed.Load(),
		Precision:           b.lastPrecision,
		SampleRate:          b.sampleRate,
		BufferSize:          b.blockSize,
		InChannels:          b.inputs,
		OutChannels:         b.outputs,
		Params:              len(b.paramIDs),
		Programs:            b.numPrograms,
		Latency:             b.latencySamples,
		LatencyKnown:        b.latencyKnown,
		Tail:                b.tailSamples,
		TailKnown:           b.tailKnown,
		MIDIReceive:         b.canReceiveMIDI,
		MIDISend:            b.canSendMIDI,
		TimeInfo:            b.timeInfo,
		Debug:               b.debug,
		EditorWidth:         b.width,
		EditorHeight:        b.height,
		Blocks:              b.blocks,
		LastFrames:          b.lastFrames,
		MIDIInEvents:        b.midiInEvents,
		MIDIOutEvents:       b.midiOutEvents,
		PendingEvents:       len(b.lastEvents),
		PendingParamChanges: len(b.lastParamChanges),
		AutomationPending:   automationPending,
		AutomationDropped:   automationDropped,
		ControlPending:      controlPending,
		ControlDropped:      controlDropped,
		PendingResize:       pendingResize,
		ProcessFailures:     b.processFailures,
	}
}

// streamStateString is used in tests and diagnostics to show the current
// stream state.
func (b *Bridge) streamStateString() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.streamSnapshotLocked().String()
}
