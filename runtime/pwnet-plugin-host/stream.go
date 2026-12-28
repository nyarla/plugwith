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
	r.stream = newPluginHostStream(pluginHostStreamOptions{
		streamID:     payload.StreamID,
		codec:        codec,
		audioCfg:     streamCfg,
		conn:         r.socket,
		instance:     r.instance,
		logger:       r.logger,
		sendAddr:     sendAddr,
		clock:        r.streamClockOrDefault(),
		reorderDelay: r.streamReorderDelayOrDefault(),
		sendHook:     r.streamSendHook,
		onFailed:     r.handleStreamFailure,
		frameClock:   r.frameClockRef(),
	})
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
	startSamplePos := r.frameClockRef().StartStream()
	if err := r.stream.Start(startSamplePos); err != nil {
		r.logWarnf("stream.start failed: stream=%d: %v", streamID, err)
		return nil, invalid("%v", err)
	}
	r.logInfof("stream started: id=%d start-sample-pos=%d", streamID, startSamplePos)
	return &pluginhost.StreamStartResult{
		StreamID:       streamID,
		State:          pluginhost.StreamStateStarted,
		StartSamplePos: startSamplePos,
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

type pluginHostStreamOptions struct {
	streamID     uint64
	codec        *audio.Codec
	audioCfg     audio.Config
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

type pluginHostStream struct {
	streamID uint64
	logger   *logging.Logger
	codec    *audio.Codec
	audioCfg audio.Config
	conn     *net.UDPConn
	instance *PluginInstance
	buffer   *streamReceiveBuffer
	clock    streamClock
	// reorderDelay is the jitter-buffer offset before the first processing
	// tick. It absorbs reordered/initial packets without blocking the pump.
	reorderDelay time.Duration
	sendHook     func([]byte, *net.UDPAddr) error
	onFailed     func(uint64, error)
	frameClock   *instanceFrameClock

	readBuf        []byte
	decodeSamples  []float32
	sendBuf        []byte
	inputSamples   []float32
	outputSamples  []float32
	inputs         [][]float32
	outputs        [][]float32
	segmentInputs  [][]float32
	segmentOutputs [][]float32

	wakeCh chan struct{}

	mu             sync.Mutex
	started        bool
	closed         bool
	startSamplePos uint64
	stopCh         chan struct{}
	recvDone       chan struct{}
	procDone       chan struct{}
	stopOnce       sync.Once
	connOnce       sync.Once
}

func newPluginHostStream(opts pluginHostStreamOptions) *pluginHostStream {
	receiveChannels := int(opts.audioCfg.ReceiveChannelCount())
	sendChannels := int(opts.audioCfg.SendChannelCount())
	frames := int(opts.audioCfg.FramesPerPacket)
	inputCount := receiveChannels * frames
	outputCount := sendChannels * frames
	reorderDelay := opts.reorderDelay
	if reorderDelay <= 0 {
		reorderDelay = DefaultStreamReorderDelay
	}
	s := &pluginHostStream{
		streamID:       opts.streamID,
		logger:         opts.logger,
		codec:          opts.codec,
		audioCfg:       opts.audioCfg,
		conn:           opts.conn,
		instance:       opts.instance,
		buffer:         newStreamReceiveBuffer(DefaultStreamReceiveQueueCapacity, frames, inputCount, reorderDelay, opts.sendAddr, opts.sendAddr != nil),
		clock:          resolveStreamClock(opts.clock),
		reorderDelay:   reorderDelay,
		sendHook:       opts.sendHook,
		onFailed:       opts.onFailed,
		frameClock:     opts.frameClock,
		wakeCh:         make(chan struct{}, 1),
		readBuf:        make([]byte, opts.audioCfg.MaxPacketSize+1),
		decodeSamples:  make([]float32, inputCount),
		sendBuf:        make([]byte, 0, opts.audioCfg.SendPacketSize()),
		inputSamples:   make([]float32, inputCount),
		outputSamples:  make([]float32, outputCount),
		inputs:         make([][]float32, receiveChannels),
		outputs:        make([][]float32, sendChannels),
		segmentInputs:  make([][]float32, receiveChannels),
		segmentOutputs: make([][]float32, sendChannels),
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

func (s *pluginHostStream) Start(startSamplePos uint64) error {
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
	s.startSamplePos = startSamplePos
	s.buffer.setOrigin(startSamplePos)
	stopCh := make(chan struct{})
	recvDone := make(chan struct{})
	procDone := make(chan struct{})
	s.stopCh = stopCh
	s.recvDone = recvDone
	s.procDone = procDone
	conn := s.conn
	s.mu.Unlock()
	s.logDebugf("stream receive loop starting: id=%d", s.streamID)
	s.logDebugf("stream process loop starting: id=%d start-sample-pos=%d frames=%d",
		s.streamID, startSamplePos, s.audioCfg.FramesPerPacket)
	go s.receiveLoop(conn, stopCh, recvDone)
	go s.processLoop(stopCh, procDone)
	return nil
}

func (s *pluginHostStream) signalStop() {
	s.mu.Lock()
	stopCh := s.stopCh
	s.mu.Unlock()
	if stopCh == nil {
		return
	}
	s.stopOnce.Do(func() { close(stopCh) })
}

func (s *pluginHostStream) closeUDP() error {
	var err error
	s.connOnce.Do(func() {
		if s.conn != nil {
			err = s.conn.Close()
		}
	})
	return err
}

func (s *pluginHostStream) Close() error {
	s.mu.Lock()
	if s.closed {
		recvDone := s.recvDone
		procDone := s.procDone
		s.mu.Unlock()
		if recvDone != nil {
			<-recvDone
		}
		if procDone != nil {
			<-procDone
		}
		return nil
	}
	s.closed = true
	stopCh := s.stopCh
	recvDone := s.recvDone
	procDone := s.procDone
	s.mu.Unlock()
	s.logDebugf("stopping stream loops: id=%d", s.streamID)
	if stopCh != nil {
		s.stopOnce.Do(func() { close(stopCh) })
	}
	err := s.closeUDP()
	if recvDone != nil {
		<-recvDone
	}
	if procDone != nil {
		<-procDone
	}
	stats := s.buffer.statsSnapshot()
	s.logDebugf("stream stats: id=%d received=%d accepted=%d dropped=%d invalid=%d source-dropped=%d stale=%d duplicate=%d reordered=%d lost=%d overflow=%d processed=%d output=%d send-errors=%d process-errors=%d encode-errors=%d discontinuity=%d silence=%d",
		s.streamID, stats.Received, stats.Accepted, stats.Dropped, stats.Invalid, stats.SourceDropped,
		stats.Stale, stats.Duplicate, stats.Reordered, stats.Lost, stats.QueueOverflow,
		stats.Processed, stats.OutputPackets, stats.SendErrors, stats.ProcessErrors, stats.EncodeErrors,
		stats.Discontinuity, stats.Silence)
	if stats.SendErrors > 0 || stats.ProcessErrors > 0 || stats.EncodeErrors > 0 {
		s.logWarnf("stream ended with errors: id=%d send-errors=%d process-errors=%d encode-errors=%d",
			s.streamID, stats.SendErrors, stats.ProcessErrors, stats.EncodeErrors)
	}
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
	var fatalErr error
	defer func() {
		if fatalErr != nil {
			s.signalStop()
			_ = s.closeUDP()
			if s.onFailed != nil {
				s.onFailed(s.streamID, fatalErr)
			}
		}
		stats := s.buffer.statsSnapshot()
		s.logDebugf("stream process loop stopped: id=%d processed=%d output=%d",
			s.streamID, stats.Processed, stats.OutputPackets)
		close(doneCh)
	}()

	frames := int(s.audioCfg.FramesPerPacket)
	sampleRate := s.audioCfg.SampleRate
	interval := time.Duration(frames) * time.Second / time.Duration(sampleRate)
	if interval <= 0 {
		interval = time.Millisecond
	}
	clock := s.clock
	next := clock.Now().Add(interval + s.reorderDelay)
	timer := clock.NewTimer(next.Sub(clock.Now()))
	defer timer.Stop()

	samplePos := s.startSamplePos
	var sequence uint32
	for {
		select {
		case <-stopCh:
			return
		default:
		}
		if clock.Now().Before(next) {
			timer.ResetAt(next)
			select {
			case <-stopCh:
				return
			case <-timer.C():
			}
			continue
		}

		var flags audio.Flags
		if len(s.inputs) > 0 {
			item := s.buffer.nextOrMissing()
			if item.kind == streamDequeuePacket {
				s.buffer.consumeSlot(item.slot, s.inputSamples)
				flags = item.flags
			} else {
				clear(s.inputSamples)
				flags = item.flags
			}
		}
		if len(s.outputs) > 0 {
			clear(s.outputSamples)
		}
		if err := s.processBlock(samplePos, sequence, flags); err != nil {
			fatalErr = err
			return
		}
		samplePos += uint64(frames)
		sequence++
		next = next.Add(interval)
	}
}

// processBlock processes one framesPerPacket block at the stream clock
// position. Stream packetization is independent from the plugin's configured
// processing block size: larger stream blocks are split into plugin-sized
// chunks and combined into one output packet using preallocated buffers.
func (s *pluginHostStream) processBlock(samplePos uint64, sequence uint32, flags audio.Flags) error {
	frames := int(s.audioCfg.FramesPerPacket)
	blockFrames := int(s.instance.framesPerPacket)
	if blockFrames <= 0 || blockFrames > frames {
		blockFrames = frames
	}
	for offset := 0; offset < frames; {
		n := frames - offset
		if n > blockFrames {
			n = blockFrames
		}
		for channel := range s.inputs {
			s.segmentInputs[channel] = s.inputs[channel][offset : offset+n]
		}
		for channel := range s.outputs {
			s.segmentOutputs[channel] = s.outputs[channel][offset : offset+n]
		}
		if err := s.instance.ProcessFloat(n, s.segmentInputs, s.segmentOutputs); err != nil {
			s.buffer.recordProcessError()
			return fmt.Errorf("process plugin: stream=%d samplePos=%d sequence=%d: %w",
				s.streamID, samplePos, sequence, err)
		}
		offset += n
	}
	s.buffer.recordProcessed()
	if s.frameClock != nil {
		s.frameClock.Advance(uint64(frames))
	}
	if len(s.outputs) == 0 {
		return nil
	}
	dst := s.buffer.destination()
	if dst == nil {
		return nil
	}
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
		s.buffer.recordEncodeError()
		return nil
	}
	s.sendBuf = encoded
	if err := s.sendPacket(encoded, dst); err != nil {
		select {
		case <-s.stopCh:
			return nil
		default:
		}
		s.buffer.recordSendError()
		return nil
	}
	s.buffer.recordOutput()
	return nil
}

func (s *pluginHostStream) sendPacket(data []byte, dst *net.UDPAddr) error {
	if s.sendHook != nil {
		return s.sendHook(data, dst)
	}
	_, err := s.conn.WriteToUDP(data, dst)
	return err
}

func (r *runtimeState) streamClockOrDefault() streamClock {
	if r == nil || r.streamClock == nil {
		return realStreamClock{}
	}
	return r.streamClock
}

func (r *runtimeState) streamReorderDelayOrDefault() time.Duration {
	if r == nil || r.streamReorderDelay <= 0 {
		return DefaultStreamReorderDelay
	}
	return r.streamReorderDelay
}

func (r *runtimeState) frameClockRef() *instanceFrameClock {
	if r == nil {
		return newInstanceFrameClock()
	}
	if r.frameClock == nil {
		r.frameClock = newInstanceFrameClock()
	}
	return r.frameClock
}

// handleStreamFailure reports a fatal stream pump error to the agent through
// the local IPC event queue. It runs after the processing loop has stopped, so
// it never blocks the audio path.
func (r *runtimeState) handleStreamFailure(streamID uint64, err error) {
	if r == nil || err == nil {
		return
	}
	r.logWarnf("stream failed: id=%d: %v", streamID, err)
	perr := &proto.Error{
		Code:    proto.ErrorCodePluginLoadFailed,
		Message: fmt.Sprintf("plugin process failed: %v", err),
	}
	event := &pluginhost.EventStreamState{
		StreamID: streamID,
		State:    pluginhost.StreamStateFailed,
		Error:    perr,
	}
	if writeErr := r.writeEvent(pluginhost.TypeEventStreamState, event); writeErr != nil {
		r.logWarnf("failed to send event.stream_state: stream=%d: %v", streamID, writeErr)
	}
}
