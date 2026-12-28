package pwnetpluginhost

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/pluginhost"
)

// pluginHostMIDIStream is the pluginHost's lightweight MIDI stream state.
// PWN-307 adds MIDI stream lifecycle, shared UDP endpoint dispatch and port
// validation so audio and MIDI streams can coexist for one instance. Mapping
// MIDI events into plugin processing and emitting output MIDI packets is
// handled by PWN-308.
type pluginHostMIDIStream struct {
	streamID     uint64
	logger       *logging.Logger
	codec        *audio.Codec
	config       audio.Config
	conn         *net.UDPConn
	instance     *PluginInstance
	sendAddr     *net.UDPAddr
	clock        streamClock
	reorderDelay time.Duration
	sendHook     func([]byte, *net.UDPAddr) error
	onFailed     func(uint64, error)
	frameClock   *instanceFrameClock

	mu             sync.Mutex
	started        bool
	closed         bool
	startSamplePos uint64
	stopCh         chan struct{}
	procDone       chan struct{}
	decodeEvents   []audio.MIDIEvent
	stats          StreamStats
}

type pluginHostMIDIStreamOptions struct {
	streamID     uint64
	codec        *audio.Codec
	config       audio.Config
	conn         *net.UDPConn
	instance     *PluginInstance
	logger       *logging.Logger
	sendAddr     *net.UDPAddr
	clock        streamClock
	reorderDelay time.Duration
	sendHook     func([]byte, *net.UDPAddr) error
	onFailed     func(uint64, error)
	frameClock   *instanceFrameClock
}

func newPluginHostMIDIStream(opts pluginHostMIDIStreamOptions) *pluginHostMIDIStream {
	return &pluginHostMIDIStream{
		streamID:     opts.streamID,
		logger:       opts.logger,
		codec:        opts.codec,
		config:       opts.config,
		conn:         opts.conn,
		instance:     opts.instance,
		sendAddr:     opts.sendAddr,
		clock:        resolveStreamClock(opts.clock),
		reorderDelay: opts.reorderDelay,
		sendHook:     opts.sendHook,
		onFailed:     opts.onFailed,
		frameClock:   opts.frameClock,
	}
}

func (s *pluginHostMIDIStream) ID() uint64 {
	if s == nil {
		return 0
	}
	return s.streamID
}

func (s *pluginHostMIDIStream) Media() string {
	return pluginhost.MediaMIDI
}

func (s *pluginHostMIDIStream) Start(startSamplePos uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("stream is closed")
	}
	if s.started {
		return errors.New("stream is already started")
	}
	s.started = true
	s.startSamplePos = startSamplePos
	return nil
}

func (s *pluginHostMIDIStream) Close() error {
	s.mu.Lock()
	if s.closed {
		procDone := s.procDone
		s.mu.Unlock()
		if procDone != nil {
			<-procDone
		}
		return nil
	}
	s.closed = true
	stopCh := s.stopCh
	procDone := s.procDone
	s.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if procDone != nil {
		<-procDone
	}
	if s.logger != nil {
		s.mu.Lock()
		stats := s.stats
		s.mu.Unlock()
		s.logger.Debugf("stream stats: id=%d received=%d accepted=%d dropped=%d invalid=%d",
			s.streamID, stats.Received, stats.Accepted, stats.Dropped, stats.Invalid)
	}
	return nil
}

func (s *pluginHostMIDIStream) recordInvalid() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.stats.Received++
	s.stats.Dropped++
	s.stats.Invalid++
	s.mu.Unlock()
}

// handlePacket validates one incoming MIDI packet and records receive
// statistics. PWN-308 will turn accepted events into plugin processing input.
func (s *pluginHostMIDIStream) handlePacket(data []byte, _ *net.UDPAddr) {
	if s == nil {
		return
	}
	s.mu.Lock()
	started, closed := s.started, s.closed
	if !started || closed {
		s.mu.Unlock()
		return
	}
	s.stats.Received++
	events := s.decodeEvents
	s.mu.Unlock()

	packet, err := s.codec.DecodeMIDIInto(events, data, s.streamID)
	if err != nil {
		s.mu.Lock()
		s.stats.Dropped++
		s.stats.Invalid++
		s.mu.Unlock()
		if s.logger != nil {
			s.logger.Warnf("dropping invalid MIDI packet: stream=%d bytes=%d: %v", s.streamID, len(data), err)
		}
		return
	}
	s.mu.Lock()
	s.decodeEvents = packet.Events
	s.stats.Accepted++
	s.mu.Unlock()
}

func (s *pluginHostMIDIStream) Stats() StreamStats {
	if s == nil {
		return StreamStats{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}
