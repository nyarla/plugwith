package vst2plugin

import (
	"fmt"
	"time"

	"github.com/nyarla/plugwith/logging"
)

// streamStateLogInterval bounds how often the debug stream snapshot is
// emitted while the wrapper is running.
const streamStateLogInterval = time.Second

// streamSnapshot captures the detailed VST2 wrapper stream state reported at
// debug level. The fields mirror the values used on the audio path so a single
// log line can reconstruct the wrapper state without attaching a debugger.
type streamSnapshot struct {
	Format          string
	Plugin          string
	Name            string
	Active          bool
	EditorOpen      bool
	Closed          bool
	Precision       string
	SampleRate      float64
	BufferSize      int
	InChannels      int
	OutChannels     int
	Params          int
	Programs        int
	Latency         int
	LatencyKnown    bool
	Tail            int
	TailKnown       bool
	MIDIReceive     bool
	MIDISend        bool
	TimeInfo        bool
	Debug           bool
	Blocks          uint64
	LastFrames      int
	MIDIInEvents    uint64
	MIDIOutEvents   uint64
	PendingEvents   int
	ProcessFailures uint64
}

func (s streamSnapshot) String() string {
	precision := s.Precision
	if precision == "" {
		precision = "unknown"
	}
	return fmt.Sprintf(
		"format=%s plugin=%q name=%q active=%t editor_open=%t closed=%t mode=%s sample_rate=%.0f buffer_size=%d channels=%d/%d params=%d programs=%d latency=%d latency_known=%t tail=%d tail_known=%t midi_receive=%t midi_send=%t time_info=%t debug=%t blocks=%d frames=%d midi_in_events=%d midi_out_events=%d pending_events=%d process_failures=%d",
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
		s.Blocks,
		s.LastFrames,
		s.MIDIInEvents,
		s.MIDIOutEvents,
		s.PendingEvents,
		s.ProcessFailures,
	)
}

// streamLogState tracks the main-thread cadence of debug stream snapshots.
// It is protected by Plugin.mu.
type streamLogState struct {
	lastDebug time.Time
}

// streamLogOpcodeForce reports whether a dispatch opcode changes state that
// should be visible immediately in a debug stream snapshot.
func streamLogOpcodeForce(opcode int32) bool {
	switch opcode {
	case opSetSampleRate, opSetBufferSize, opMainsChanged, opEditOpen,
		opEditClose, opGetChunk, opSetChunk:
		return true
	default:
		return false
	}
}

// logStreamState emits a detailed stream snapshot at debug level. It must be
// called without p.mu held.
func (p *Plugin) logStreamState(force bool) {
	if p == nil {
		return
	}
	logger := p.leveledLogger()
	if logger == nil || !logger.Enabled(logging.LevelDebug) {
		return
	}
	now := time.Now()
	p.mu.Lock()
	if !force && !p.streamLogs.lastDebug.IsZero() && now.Sub(p.streamLogs.lastDebug) < streamStateLogInterval {
		p.mu.Unlock()
		return
	}
	p.streamLogs.lastDebug = now
	snapshot := p.streamSnapshotLocked()
	p.mu.Unlock()
	logger.Debugf("stream state: %s", snapshot.String())
}

// streamSnapshotLocked builds a snapshot. p.mu must be held.
func (p *Plugin) streamSnapshotLocked() streamSnapshot {
	tail, tailKnown := p.tailSamples, p.tailKnown
	if !p.tailLoaded && p.host != nil {
		tail, tailKnown = p.tailLocked()
	}
	params := p.numParams
	if !p.paramsKnown && p.host != nil {
		params = p.host.NumParams()
	}
	if params < 0 {
		params = 0
	}
	programs := 0
	if p.effect != nil {
		programs = int(p.effect.numPrograms)
	}
	return streamSnapshot{
		Format:          "VST2",
		Plugin:          p.cfg.Plugin,
		Name:            p.name,
		Active:          p.active,
		EditorOpen:      p.editorOpen,
		Closed:          p.closed,
		Precision:       p.lastPrecision,
		SampleRate:      p.sampleRate,
		BufferSize:      p.blockSize,
		InChannels:      p.inputs,
		OutChannels:     p.outputs,
		Params:          params,
		Programs:        programs,
		Latency:         p.latencySamples,
		LatencyKnown:    p.latencyKnown,
		Tail:            tail,
		TailKnown:       tailKnown,
		MIDIReceive:     p.canReceiveMIDI,
		MIDISend:        p.canSendMIDI,
		TimeInfo:        p.timeInfoSupported.Load(),
		Debug:           p.debug,
		Blocks:          p.blocks,
		LastFrames:      p.lastFrames,
		MIDIInEvents:    p.midiInEvents,
		MIDIOutEvents:   p.midiOutEvents,
		PendingEvents:   len(p.pendingEvents),
		ProcessFailures: p.processFailures,
	}
}

// String is used in tests and diagnostics to show the current stream state.
func (p *Plugin) streamStateString() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.streamSnapshotLocked().String()
}
