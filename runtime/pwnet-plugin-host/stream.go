package pwnetpluginhost

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func pluginHostAudioConfig(a config.AudioConfig) (audio.Config, error) {
	cfg := audio.DefaultConfig()
	cfg.SampleRate = a.SampleRate
	cfg.Channels = a.Channels
	cfg.FramesPerPacket = a.FramesPerPacket
	if a.MaxPacketSize > 0 {
		cfg.MaxPacketSize = a.MaxPacketSize
	}
	if a.Version != 0 {
		cfg.Version = a.Version
	}
	if a.Magic != "" {
		cfg.Magic = a.Magic
	}
	if err := cfg.Validate(); err != nil {
		return audio.Config{}, err
	}
	return cfg, nil
}

func clonePluginHostEndpoint(e *pluginhost.UDPEndpoint) *pluginhost.UDPEndpoint {
	if e == nil {
		return nil
	}
	copied := *e
	return &copied
}

func bindPluginHostUDP(cfg config.UDPConfig) (*net.UDPConn, *pluginhost.UDPEndpoint, error) {
	var lastErr error
	for port := int(cfg.PortMin); port <= int(cfg.PortMax); port++ {
		addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(cfg.BindHost, strconv.Itoa(port)))
		if err != nil {
			return nil, nil, fmt.Errorf("pluginhost: resolve UDP %s:%d: %w", cfg.BindHost, port, err)
		}
		conn, err := net.ListenUDP("udp", addr)
		if err != nil {
			if errors.Is(err, syscall.EADDRINUSE) {
				lastErr = err
				continue
			}
			return nil, nil, fmt.Errorf("pluginhost: bind UDP %s:%d: %w", cfg.BindHost, port, err)
		}
		local := conn.LocalAddr().(*net.UDPAddr)
		if local.Port <= 0 || local.Port > 65535 {
			_ = conn.Close()
			return nil, nil, fmt.Errorf("pluginhost: bound invalid UDP port %d", local.Port)
		}
		return conn, &pluginhost.UDPEndpoint{Host: cfg.BindHost, Port: uint16(local.Port)}, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no ports in range")
	}
	return nil, nil, fmt.Errorf("pluginhost: no free UDP port in %s range %d-%d: %w",
		cfg.BindHost, cfg.PortMin, cfg.PortMax, lastErr)
}

func (r *runtimeState) bindSocket() error {
	if r.socket != nil {
		return nil
	}
	r.logDebugf("binding pluginHost UDP socket: host=%s range=%d-%d",
		r.cfg.UDP.BindHost, r.cfg.UDP.PortMin, r.cfg.UDP.PortMax)
	conn, endpoint, err := bindPluginHostUDP(r.cfg.UDP)
	if err != nil {
		return err
	}
	r.socket = conn
	r.endpoint = endpoint
	r.logInfof("pluginHost UDP socket bound: %s:%d", endpoint.Host, endpoint.Port)
	return nil
}

func (r *runtimeState) closeSocket() error {
	if r.socket == nil {
		r.endpoint = nil
		return nil
	}
	conn := r.socket
	r.socket = nil
	r.endpoint = nil
	if err := conn.Close(); err != nil {
		return err
	}
	r.logDebugf("pluginHost UDP socket closed")
	return nil
}

func resolvePluginHostUDPEndpoint(e *pluginhost.UDPEndpoint) (*net.UDPAddr, error) {
	if e == nil {
		return nil, nil
	}
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port))))
	if err != nil {
		return nil, fmt.Errorf("resolve UDP %s:%d: %w", e.Host, e.Port, err)
	}
	return addr, nil
}

// openStream validates and prepares one audio stream for the active plugin
// instance. Channel counts are checked against the instance's real port layout
// and encoded/decoded independently so asymmetric and one-directional streams
// (including 0-channel directions) can be opened. Each stream uses its own
// framesPerPacket setting; MIDI streams are added by PWN-307.
func (r *runtimeState) openStream(payload *pluginhost.StreamOpen) (*pluginhost.StreamOpenResult, *proto.Error) {
	if r.stream != nil {
		r.logWarnf("stream.open rejected: pluginHost already has an open stream")
		return nil, pluginError(proto.ErrorCodeConnectionConflict, "pluginHost already has an open stream")
	}
	if r.instance == nil {
		r.logWarnf("stream.open rejected: pluginHost has no active plugin instance")
		return nil, pluginError(proto.ErrorCodeUnknownInstance, "pluginHost has no active plugin instance")
	}
	info := r.instance.Info()
	if info == nil {
		r.logWarnf("stream.open rejected: pluginHost has no active plugin instance")
		return nil, pluginError(proto.ErrorCodeUnknownInstance, "pluginHost has no active plugin instance")
	}
	media := payload.Media
	if media == "" {
		media = pluginhost.MediaAudio
	}
	if media == pluginhost.MediaMIDI {
		if info.MidiIn == 0 && info.MidiOut == 0 {
			r.logWarnf("stream.open rejected: plugin has no MIDI ports")
			return nil, pluginError(proto.ErrorCodePortNotFound, "plugin has no MIDI ports")
		}
		r.logWarnf("stream.open rejected: MIDI streams are not yet implemented")
		return nil, invalid("MIDI streams are not yet supported")
	}
	var reqIn, reqOut uint16
	if payload.AudioIn != nil || payload.AudioOut != nil {
		if payload.AudioIn == nil || payload.AudioOut == nil {
			return nil, invalid("stream.open.audioIn and audioOut must be specified together")
		}
		reqIn, reqOut = *payload.AudioIn, *payload.AudioOut
		if reqIn == 0 && reqOut == 0 {
			return nil, invalid("stream.open audio stream requires at least one channel")
		}
		if payload.Channels != 0 && (payload.Channels != reqIn || payload.Channels != reqOut) {
			return nil, invalid("stream.open.channels %d does not match audioIn %d / audioOut %d",
				payload.Channels, reqIn, reqOut)
		}
	} else if payload.Channels != 0 {
		reqIn, reqOut = payload.Channels, payload.Channels
	} else {
		fallback := r.cfg.Audio.Channels
		reqIn, reqOut = fallback, fallback
	}
	if info.Inputs == 0 && info.Outputs == 0 {
		r.logWarnf("stream.open rejected: plugin has no audio ports")
		return nil, pluginError(proto.ErrorCodePortNotFound, "plugin has no audio ports")
	}
	if int(reqIn) != info.Inputs || int(reqOut) != info.Outputs {
		r.logWarnf("stream.open rejected: channels %d/%d do not match plugin %d/%d",
			reqIn, reqOut, info.Inputs, info.Outputs)
		return nil, invalid("stream.open channels %d/%d do not match plugin %d/%d",
			reqIn, reqOut, info.Inputs, info.Outputs)
	}
	sampleRate := payload.SampleRate
	if sampleRate == 0 {
		sampleRate = info.SampleRate
	}
	if sampleRate != info.SampleRate {
		r.logWarnf("stream.open rejected: sample rate %d does not match instance %d",
			sampleRate, info.SampleRate)
		return nil, pluginError(proto.ErrorCodeSampleRateMismatch,
			"stream.open sample rate %d does not match instance %d",
			sampleRate, info.SampleRate)
	}
	frames := payload.FramesPerPacket
	if frames == 0 {
		frames = info.FramesPerPacket
	}
	streamCfg := r.audioCfg
	streamCfg.SampleRate = info.SampleRate
	streamCfg.FramesPerPacket = frames
	if reqIn == reqOut {
		streamCfg.Channels = reqIn
		streamCfg.SendChannels = 0
		streamCfg.ReceiveChannels = 0
	} else {
		streamCfg.Channels = 0
		streamCfg.SendChannels = reqOut
		streamCfg.ReceiveChannels = reqIn
	}
	if err := streamCfg.Validate(); err != nil {
		r.logWarnf("stream.open rejected: invalid stream audio configuration: %v", err)
		return nil, invalid("stream.open audio configuration: %v", err)
	}
	codec, err := audio.NewCodec(streamCfg)
	if err != nil {
		r.logWarnf("stream.open rejected: create stream codec: %v", err)
		return nil, invalid("stream.open audio configuration: %v", err)
	}
	sendAddr, err := resolvePluginHostUDPEndpoint(payload.SendEndpoint)
	if err != nil {
		r.logWarnf("stream.open rejected: invalid send endpoint: %v", err)
		return nil, invalid("stream.open.sendEndpoint: %v", err)
	}
	r.logDebugf("opening stream: id=%d media=%q channels=%d/%d sample-rate=%d frames=%d",
		payload.StreamID, payload.Media, reqIn, reqOut, sampleRate, frames)
	if err := r.bindSocket(); err != nil {
		r.logWarnf("stream.open failed: bind pluginHost UDP socket: %v", err)
		return nil, pluginError(proto.ErrorCodeUDPUnreachable, "bind pluginHost UDP socket: %v", err)
	}
	r.stream = newPluginHostStream(payload.StreamID, codec, streamCfg, r.socket, r.instance, r.logger, sendAddr)
	r.logInfof("stream opened: id=%d media=%q channels=%d/%d sample-rate=%d frames=%d endpoint=%s:%d",
		payload.StreamID, media, reqIn, reqOut, sampleRate, frames, r.endpoint.Host, r.endpoint.Port)
	return &pluginhost.StreamOpenResult{
		StreamID:    payload.StreamID,
		State:       pluginhost.StreamStateCreated,
		UDPEndpoint: clonePluginHostEndpoint(r.endpoint),
	}, nil
}

func (r *runtimeState) startStream(streamID uint64) (*pluginhost.StreamStartResult, *proto.Error) {
	if r.stream == nil || r.stream.streamID != streamID {
		r.logWarnf("stream.start rejected: stream %d is not open", streamID)
		return nil, invalid("stream %d is not open", streamID)
	}
	r.logDebugf("starting stream: id=%d", streamID)
	if err := r.stream.Start(); err != nil {
		r.logWarnf("stream.start failed: stream=%d: %v", streamID, err)
		return nil, invalid("%v", err)
	}
	r.logInfof("stream started: id=%d", streamID)
	return &pluginhost.StreamStartResult{
		StreamID: streamID,
		State:    pluginhost.StreamStateStarted,
	}, nil
}

func (r *runtimeState) closeStreamByID(streamID uint64, reason string) (*pluginhost.StreamCloseResult, *proto.Error) {
	if r.stream == nil || r.stream.streamID != streamID {
		r.logWarnf("stream.close rejected: stream %d is not open", streamID)
		return nil, invalid("stream %d is not open", streamID)
	}
	r.logDebugf("stream.close requested: id=%d reason=%q", streamID, reason)
	if err := r.closeStream(); err != nil {
		r.logWarnf("stream.close failed: stream=%d: %v", streamID, err)
		return nil, pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
	}
	return &pluginhost.StreamCloseResult{
		StreamID: streamID,
		State:    pluginhost.StreamStateStopped,
	}, nil
}

func (r *runtimeState) closeStream() error {
	if r.stream == nil {
		return nil
	}
	stream := r.stream
	r.stream = nil
	r.logDebugf("closing stream: id=%d", stream.streamID)
	err := stream.Close()
	r.socket = nil
	r.endpoint = nil
	if err == nil {
		r.logInfof("stream closed: id=%d", stream.streamID)
	}
	return err
}

type pluginHostStream struct {
	streamID uint64
	logger   *logging.Logger
	codec    *audio.Codec
	audioCfg audio.Config
	conn     *net.UDPConn
	instance *PluginInstance
	buffer   *streamReceiveBuffer

	readBuf       []byte
	decodeSamples []float32
	sendBuf       []byte
	inputSamples  []float32
	outputSamples []float32
	inputs        [][]float32
	outputs       [][]float32

	wakeCh chan struct{}

	mu       sync.Mutex
	started  bool
	closed   bool
	stopCh   chan struct{}
	recvDone chan struct{}
	procDone chan struct{}
}

func newPluginHostStream(streamID uint64, codec *audio.Codec, audioCfg audio.Config, conn *net.UDPConn, instance *PluginInstance, logger *logging.Logger, sendAddr *net.UDPAddr) *pluginHostStream {
	receiveChannels := int(audioCfg.ReceiveChannelCount())
	sendChannels := int(audioCfg.SendChannelCount())
	frames := int(audioCfg.FramesPerPacket)
	inputCount := receiveChannels * frames
	outputCount := sendChannels * frames
	s := &pluginHostStream{
		streamID:      streamID,
		logger:        logger,
		codec:         codec,
		audioCfg:      audioCfg,
		conn:          conn,
		instance:      instance,
		buffer:        newStreamReceiveBuffer(DefaultStreamReceiveQueueCapacity, frames, inputCount, DefaultStreamReorderDelay, sendAddr, sendAddr != nil),
		wakeCh:        make(chan struct{}, 1),
		readBuf:       make([]byte, audioCfg.MaxPacketSize+1),
		decodeSamples: make([]float32, inputCount),
		sendBuf:       make([]byte, 0, audioCfg.SendPacketSize()),
		inputSamples:  make([]float32, inputCount),
		outputSamples: make([]float32, outputCount),
		inputs:        make([][]float32, receiveChannels),
		outputs:       make([][]float32, sendChannels),
	}
	for channel := 0; channel < receiveChannels; channel++ {
		start := channel * frames
		s.inputs[channel] = s.inputSamples[start : start+frames]
	}
	for channel := 0; channel < sendChannels; channel++ {
		start := channel * frames
		s.outputs[channel] = s.outputSamples[start : start+frames]
	}
	return s
}

func (s *pluginHostStream) signal() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *pluginHostStream) Stats() StreamStats {
	if s == nil {
		return StreamStats{}
	}
	return s.buffer.statsSnapshot()
}

func (s *pluginHostStream) Start() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("stream is closed")
	}
	if s.started {
		s.mu.Unlock()
		return errors.New("stream is already started")
	}
	s.started = true
	stopCh := make(chan struct{})
	recvDone := make(chan struct{})
	procDone := make(chan struct{})
	s.stopCh = stopCh
	s.recvDone = recvDone
	s.procDone = procDone
	conn := s.conn
	s.mu.Unlock()
	s.logDebugf("stream receive loop starting: id=%d", s.streamID)
	s.logDebugf("stream process loop starting: id=%d", s.streamID)
	go s.receiveLoop(conn, stopCh, recvDone)
	go s.processLoop(stopCh, procDone)
	return nil
}

func (s *pluginHostStream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	stopCh := s.stopCh
	recvDone := s.recvDone
	procDone := s.procDone
	conn := s.conn
	s.mu.Unlock()
	s.logDebugf("stopping stream loops: id=%d", s.streamID)
	if stopCh != nil {
		close(stopCh)
	}
	var err error
	if conn != nil {
		err = conn.Close()
	}
	if recvDone != nil {
		<-recvDone
	}
	if procDone != nil {
		<-procDone
	}
	stats := s.buffer.statsSnapshot()
	s.logDebugf("stream stats: id=%d received=%d accepted=%d dropped=%d invalid=%d source-dropped=%d stale=%d duplicate=%d reordered=%d lost=%d overflow=%d processed=%d output=%d send-errors=%d discontinuity=%d silence=%d",
		s.streamID, stats.Received, stats.Accepted, stats.Dropped, stats.Invalid, stats.SourceDropped,
		stats.Stale, stats.Duplicate, stats.Reordered, stats.Lost, stats.QueueOverflow,
		stats.Processed, stats.OutputPackets, stats.SendErrors, stats.Discontinuity, stats.Silence)
	return err
}

func (s *pluginHostStream) receiveLoop(conn *net.UDPConn, stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer func() {
		stats := s.buffer.statsSnapshot()
		s.logDebugf("stream receive loop stopped: id=%d processed=%d dropped=%d",
			s.streamID, stats.Processed, stats.Dropped)
		close(doneCh)
	}()
	for {
		select {
		case <-stopCh:
			return
		default:
		}
		n, addr, err := conn.ReadFromUDP(s.readBuf)
		if err != nil {
			select {
			case <-stopCh:
				s.logDebugf("stream receive loop stopping: id=%d", s.streamID)
				return
			default:
				s.logWarnf("stream receive loop failed: stream=%d: %v", s.streamID, err)
				return
			}
		}
		select {
		case <-stopCh:
			return
		default:
		}
		if len(s.inputs) == 0 {
			// Input-less streams are driven by the processing pump and do
			// not decode received audio packets.
			s.logWarnf("dropping audio packet for input-less stream: stream=%d bytes=%d", s.streamID, n)
			s.buffer.recordInvalid()
			continue
		}
		packet, err := s.codec.DecodeAudioInto(s.decodeSamples, s.readBuf[:n], s.streamID)
		if err != nil {
			s.logWarnf("dropping invalid audio packet: stream=%d bytes=%d: %v", s.streamID, n, err)
			s.buffer.recordInvalid()
			continue
		}
		if !s.buffer.insert(packet.SamplePos, packet.Sequence, packet.Flags, packet.Samples, addr, time.Now()) {
			if s.logEnabled(logging.LevelDebug) {
				s.logDebugf("dropped received audio packet: stream=%d sequence=%d samplePos=%d",
					s.streamID, packet.Sequence, packet.SamplePos)
			}
			continue
		}
		s.signal()
	}
}

func (s *pluginHostStream) processLoop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer func() {
		stats := s.buffer.statsSnapshot()
		s.logDebugf("stream process loop stopped: id=%d processed=%d output=%d",
			s.streamID, stats.Processed, stats.OutputPackets)
		close(doneCh)
	}()
	if len(s.inputs) == 0 {
		s.generatorLoop(stopCh)
		return
	}
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-stopCh:
			return
		default:
		}

		item, waitUntil, hasWait := s.buffer.next(time.Now())
		switch item.kind {
		case streamDequeuePacket:
			s.buffer.consumeSlot(item.slot, s.inputSamples)
			s.processBlock(stopCh, item.samplePos, item.sequence, item.flags)
			continue
		case streamDequeueMissing:
			clear(s.inputSamples)
			if s.logEnabled(logging.LevelDebug) {
				s.logDebugf("synthesizing missing audio block: stream=%d sequence=%d samplePos=%d",
					s.streamID, item.sequence, item.samplePos)
			}
			s.processBlock(stopCh, item.samplePos, item.sequence, item.flags)
			continue
		}

		if hasWait {
			delay := time.Until(waitUntil)
			if delay < 0 {
				delay = 0
			}
			if timer == nil {
				timer = time.NewTimer(delay)
			} else {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(delay)
			}
			select {
			case <-stopCh:
				return
			case <-timer.C:
			case <-s.wakeCh:
			}
			continue
		}
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		select {
		case <-stopCh:
			return
		case <-s.wakeCh:
		}
	}
}

func (s *pluginHostStream) generatorLoop(stopCh <-chan struct{}) {
	frames := int(s.audioCfg.FramesPerPacket)
	sampleRate := s.audioCfg.SampleRate
	interval := time.Duration(frames) * time.Second / time.Duration(sampleRate)
	if interval <= 0 {
		interval = time.Millisecond
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	var samplePos uint64
	var sequence uint32
	for {
		select {
		case <-stopCh:
			return
		case <-timer.C:
		}
		select {
		case <-stopCh:
			return
		default:
		}
		// Input-less streams do not wait for received audio; synthesize a
		// silent input block on each packet interval and run the generator.
		s.processBlock(stopCh, samplePos, sequence, 0)
		samplePos += uint64(frames)
		sequence++
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(interval)
	}
}

func (s *pluginHostStream) processBlock(stopCh <-chan struct{}, samplePos uint64, sequence uint32, flags audio.Flags) bool {
	frames := int(s.audioCfg.FramesPerPacket)
	if err := s.instance.ProcessFloat(frames, s.inputs, s.outputs); err != nil {
		s.logWarnf("dropping audio packet after plugin process failed: stream=%d sequence=%d samplePos=%d frames=%d: %v",
			s.streamID, sequence, samplePos, frames, err)
		s.buffer.recordProcessError()
		return false
	}
	s.buffer.recordProcessed()
	if len(s.outputs) > 0 {
		dst := s.buffer.destination()
		if dst == nil {
			if s.logEnabled(logging.LevelDebug) {
				s.logDebugf("audio output dropped without destination: stream=%d sequence=%d samplePos=%d",
					s.streamID, sequence, samplePos)
			}
		} else {
			output := audio.AudioPacket{
				Flags:     flags,
				StreamID:  s.streamID,
				Sequence:  sequence,
				SamplePos: samplePos,
				Frames:    uint16(frames),
				Samples:   s.outputSamples,
			}
			encoded, err := s.codec.AppendAudio(s.sendBuf[:0], output)
			if err != nil {
				s.logWarnf("dropping audio packet after encode failed: stream=%d sequence=%d: %v",
					s.streamID, sequence, err)
				s.buffer.recordProcessError()
			} else {
				s.sendBuf = encoded
				if _, err := s.conn.WriteToUDP(encoded, dst); err != nil {
					select {
					case <-stopCh:
						return true
					default:
					}
					s.logWarnf("failed to send audio packet: stream=%d sequence=%d destination=%s: %v",
						s.streamID, sequence, dst, err)
					s.buffer.recordSendError()
				} else {
					s.buffer.recordOutput()
				}
			}
		}
	}
	if s.logEnabled(logging.LevelDebug) {
		s.logDebugf("audio packet processed: stream=%d sequence=%d frames=%d",
			s.streamID, sequence, frames)
	}
	return true
}
