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
	r.recvMu.Lock()
	conn := r.socket
	r.socket = nil
	r.endpoint = nil
	done := r.recvDone
	r.recvDone = nil
	r.recvStarted = false
	r.recvMu.Unlock()
	var err error
	if conn != nil {
		err = conn.Close()
		r.logDebugf("pluginHost UDP socket closed")
	}
	if done != nil {
		<-done
	}
	return err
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

// runtimeStream is the common lifecycle and packet-dispatch surface shared by
// the audio and MIDI streams of one pluginHost instance.
type runtimeStream interface {
	ID() uint64
	Media() string
	Start(startSamplePos uint64) error
	Close() error
	handlePacket(data []byte, from *net.UDPAddr)
	recordInvalid()
	Stats() StreamStats
}

func (r *runtimeState) ensureStreamsLocked() {
	if r.streams == nil {
		r.streams = make(map[uint64]runtimeStream)
	}
}

func (r *runtimeState) audioStream(streamID uint64) *pluginHostStream {
	r.streamMu.RLock()
	defer r.streamMu.RUnlock()
	stream, _ := r.streams[streamID].(*pluginHostStream)
	return stream
}

func (r *runtimeState) existingStreamConflictLocked(streamID uint64, media string) *proto.Error {
	if existing, ok := r.streams[streamID]; ok {
		return pluginError(proto.ErrorCodeConnectionConflict,
			"stream %d is already open (%s)", streamID, existing.Media())
	}
	for id, existing := range r.streams {
		if existing.Media() == media {
			return pluginError(proto.ErrorCodeConnectionConflict,
				"pluginHost already has an open %s stream %d", media, id)
		}
	}
	return nil
}

// openStream validates and prepares one audio or MIDI stream for the active
// plugin instance. Channel counts are checked against the instance's real port
// layout and encoded/decoded independently so asymmetric and one-directional
// streams (including 0-channel directions) can be opened. One audio and one
// MIDI stream may be open at the same time and share the instance UDP endpoint
// (PWN-307).
func (r *runtimeState) openStream(payload *pluginhost.StreamOpen) (*pluginhost.StreamOpenResult, *proto.Error) {
	if payload == nil {
		return nil, invalid("stream.open payload is required")
	}
	if payload.StreamID == 0 {
		return nil, invalid("stream.open.streamId must be non-zero")
	}
	media := payload.Media
	if media == "" {
		media = pluginhost.MediaAudio
	}
	if media != pluginhost.MediaAudio && media != pluginhost.MediaMIDI {
		return nil, invalid("stream.open.media must be audio or midi")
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
	r.streamMu.Lock()
	r.ensureStreamsLocked()
	if perr := r.existingStreamConflictLocked(payload.StreamID, media); perr != nil {
		r.streamMu.Unlock()
		r.logWarnf("stream.open rejected: %s", perr.Message)
		return nil, perr
	}
	r.streamMu.Unlock()

	sendAddr, err := resolvePluginHostUDPEndpoint(payload.SendEndpoint)
	if err != nil {
		r.logWarnf("stream.open rejected: invalid send endpoint: %v", err)
		return nil, invalid("stream.open.sendEndpoint: %v", err)
	}

	var (
		stream              runtimeStream
		openedIn, openedOut int
		sampleRate          uint32
		frames              uint16
	)
	if media == pluginhost.MediaMIDI {
		if payload.Channels != 0 ||
			(payload.AudioIn != nil && *payload.AudioIn != 0) ||
			(payload.AudioOut != nil && *payload.AudioOut != 0) {
			return nil, invalid("stream.open MIDI stream requires zero audio channels")
		}
		if info.MidiIn == 0 && info.MidiOut == 0 {
			r.logWarnf("stream.open rejected: plugin has no MIDI ports")
			return nil, pluginError(proto.ErrorCodePortNotFound, "plugin has no MIDI ports")
		}
		if payload.SampleRate == 0 {
			return nil, invalid("stream.open.sampleRate must be positive for midi")
		}
		if payload.FramesPerPacket == 0 {
			return nil, invalid("stream.open.framesPerPacket must be positive for midi")
		}
		sampleRate = payload.SampleRate
		frames = payload.FramesPerPacket
		if sampleRate != info.SampleRate {
			r.logWarnf("stream.open rejected: sample rate %d does not match instance %d",
				sampleRate, info.SampleRate)
			return nil, pluginError(proto.ErrorCodeSampleRateMismatch,
				"stream.open sample rate %d does not match instance %d",
				sampleRate, info.SampleRate)
		}
		midiCfg := audio.DefaultMIDIConfig()
		midiCfg.SampleRate = sampleRate
		midiCfg.FramesPerPacket = frames
		if r.audioCfg.MaxPacketSize > 0 {
			midiCfg.MaxPacketSize = r.audioCfg.MaxPacketSize
		}
		if r.audioCfg.Version != 0 {
			midiCfg.Version = r.audioCfg.Version
		}
		if r.audioCfg.Magic != "" {
			midiCfg.Magic = r.audioCfg.Magic
		}
		if err := midiCfg.Validate(); err != nil {
			r.logWarnf("stream.open rejected: invalid stream MIDI configuration: %v", err)
			return nil, invalid("stream.open MIDI configuration: %v", err)
		}
		codec, err := audio.NewCodec(midiCfg)
		if err != nil {
			r.logWarnf("stream.open rejected: create stream MIDI codec: %v", err)
			return nil, invalid("stream.open MIDI configuration: %v", err)
		}
		if err := r.bindSocket(); err != nil {
			r.logWarnf("stream.open failed: bind pluginHost UDP socket: %v", err)
			return nil, pluginError(proto.ErrorCodeUDPUnreachable, "bind pluginHost UDP socket: %v", err)
		}
		stream = newPluginHostMIDIStream(pluginHostMIDIStreamOptions{
			streamID:     payload.StreamID,
			codec:        codec,
			config:       midiCfg,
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
	} else {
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
		sampleRate = payload.SampleRate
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
		frames = payload.FramesPerPacket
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
		if err := r.bindSocket(); err != nil {
			r.logWarnf("stream.open failed: bind pluginHost UDP socket: %v", err)
			return nil, pluginError(proto.ErrorCodeUDPUnreachable, "bind pluginHost UDP socket: %v", err)
		}
		openedIn, openedOut = int(reqIn), int(reqOut)
		stream = newPluginHostStream(pluginHostStreamOptions{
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
	}

	r.streamMu.Lock()
	r.ensureStreamsLocked()
	if perr := r.existingStreamConflictLocked(payload.StreamID, media); perr != nil {
		r.streamMu.Unlock()
		// Do not leak a freshly bound socket when another stream appeared
		// during preparation.
		if len(r.streams) == 0 {
			_ = r.closeSocket()
		}
		return nil, perr
	}
	r.streams[payload.StreamID] = stream
	r.streamMu.Unlock()

	r.logDebugf("opening stream: id=%d media=%q channels=%d/%d sample-rate=%d frames=%d",
		payload.StreamID, media, openedIn, openedOut, sampleRate, frames)
	r.logInfof("stream opened: id=%d media=%q channels=%d/%d sample-rate=%d frames=%d endpoint=%s:%d",
		payload.StreamID, media, openedIn, openedOut, sampleRate, frames, r.endpoint.Host, r.endpoint.Port)
	return &pluginhost.StreamOpenResult{
		StreamID:    payload.StreamID,
		State:       pluginhost.StreamStateCreated,
		UDPEndpoint: clonePluginHostEndpoint(r.endpoint),
	}, nil
}

func (r *runtimeState) startStream(streamID uint64) (*pluginhost.StreamStartResult, *proto.Error) {
	r.streamMu.RLock()
	stream := r.streams[streamID]
	r.streamMu.RUnlock()
	if stream == nil {
		r.logWarnf("stream.start rejected: stream %d is not open", streamID)
		return nil, invalid("stream %d is not open", streamID)
	}
	r.logDebugf("starting stream: id=%d media=%s", streamID, stream.Media())
	startSamplePos := r.frameClockRef().StartStream()
	if err := stream.Start(startSamplePos); err != nil {
		r.logWarnf("stream.start failed: stream=%d: %v", streamID, err)
		return nil, invalid("%v", err)
	}
	r.ensureDispatcher()
	r.logInfof("stream started: id=%d media=%s start-sample-pos=%d", streamID, stream.Media(), startSamplePos)
	return &pluginhost.StreamStartResult{
		StreamID:       streamID,
		State:          pluginhost.StreamStateStarted,
		StartSamplePos: startSamplePos,
	}, nil
}

func (r *runtimeState) closeStreamByID(streamID uint64, reason string) (*pluginhost.StreamCloseResult, *proto.Error) {
	r.streamMu.Lock()
	stream := r.streams[streamID]
	if stream == nil {
		r.streamMu.Unlock()
		r.logWarnf("stream.close rejected: stream %d is not open", streamID)
		return nil, invalid("stream %d is not open", streamID)
	}
	delete(r.streams, streamID)
	remaining := len(r.streams)
	r.streamMu.Unlock()
	r.logDebugf("stream.close requested: id=%d reason=%q", streamID, reason)
	if err := stream.Close(); err != nil {
		r.logWarnf("stream.close failed: stream=%d: %v", streamID, err)
		if remaining == 0 {
			_ = r.closeSocket()
		}
		return nil, pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
	}
	if remaining == 0 {
		if err := r.closeSocket(); err != nil {
			r.logWarnf("stream.close failed: close pluginHost UDP socket: %v", err)
			return nil, pluginError(proto.ErrorCodeUDPUnreachable, "close pluginHost UDP socket: %v", err)
		}
	}
	r.logInfof("stream closed: id=%d media=%s", streamID, stream.Media())
	return &pluginhost.StreamCloseResult{
		StreamID: streamID,
		State:    pluginhost.StreamStateStopped,
	}, nil
}

// closeStream stops all open streams and releases the shared UDP socket. It is
// used for instance.destroy, shutdown and cleanup paths.
func (r *runtimeState) closeStream() error {
	r.streamMu.Lock()
	ids := make([]uint64, 0, len(r.streams))
	for id := range r.streams {
		ids = append(ids, id)
	}
	streams := make([]runtimeStream, 0, len(r.streams))
	for _, id := range ids {
		streams = append(streams, r.streams[id])
		delete(r.streams, id)
	}
	r.streamMu.Unlock()
	var firstErr error
	for i, stream := range streams {
		r.logDebugf("closing stream: id=%d media=%s", ids[i], stream.Media())
		if err := stream.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := r.closeSocket(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// ensureDispatcher starts the single UDP receive dispatcher for the shared
// pluginHost socket. It routes packets to the registered stream by streamId so
// audio and MIDI streams can share one instance endpoint.
func (r *runtimeState) ensureDispatcher() {
	r.recvMu.Lock()
	if r.recvStarted || r.socket == nil {
		r.recvMu.Unlock()
		return
	}
	conn := r.socket
	done := make(chan struct{})
	r.recvStarted = true
	r.recvDone = done
	r.recvMu.Unlock()
	go r.receiveLoop(conn, done)
}

func (r *runtimeState) headerCodecOrDefault() *audio.Codec {
	if r.codec != nil {
		return r.codec
	}
	if r.headerCodec != nil {
		return r.headerCodec
	}
	cfg := r.audioCfg
	if cfg.Validate() != nil {
		cfg = audio.DefaultConfig()
	}
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		return audio.DefaultCodec()
	}
	r.headerCodec = codec
	return codec
}

func (r *runtimeState) receiveLoop(conn *net.UDPConn, done chan<- struct{}) {
	defer close(done)
	maxPacket := r.audioCfg.MaxPacketSize
	if maxPacket <= 0 {
		maxPacket = audio.MaxPacketSize
	}
	buf := make([]byte, maxPacket+1)
	headerCodec := r.headerCodecOrDefault()
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			r.logDebugf("pluginHost UDP receive loop stopped: %v", err)
			return
		}
		data := buf[:n]
		header, err := headerCodec.DecodeHeader(data)
		if err != nil {
			r.streamMu.RLock()
			var only runtimeStream
			if len(r.streams) == 1 {
				for _, candidate := range r.streams {
					only = candidate
					break
				}
			}
			r.streamMu.RUnlock()
			if only != nil {
				// Preserve single-stream diagnostics/statistics for malformed
				// packets when there is no ambiguity about the target stream.
				only.handlePacket(data, addr)
			} else {
				r.recordInvalidForAllStreams()
			}
			continue
		}
		r.streamMu.RLock()
		stream := r.streams[header.StreamID]
		count := len(r.streams)
		var only runtimeStream
		if stream == nil && count == 1 {
			for _, candidate := range r.streams {
				only = candidate
				break
			}
		}
		r.streamMu.RUnlock()
		if stream != nil {
			stream.handlePacket(data, addr)
			continue
		}
		if only != nil {
			// Preserve single-stream statistics for packets carrying an
			// unknown or wrong stream ID.
			only.handlePacket(data, addr)
			continue
		}
	}
}

func (r *runtimeState) recordInvalidForAllStreams() {
	r.streamMu.RLock()
	streams := make([]runtimeStream, 0, len(r.streams))
	for _, stream := range r.streams {
		streams = append(streams, stream)
	}
	r.streamMu.RUnlock()
	for _, stream := range streams {
		stream.recordInvalid()
	}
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
	procDone       chan struct{}
	stopOnce       sync.Once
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

func (s *pluginHostStream) ID() uint64 {
	if s == nil {
		return 0
	}
	return s.streamID
}

func (s *pluginHostStream) Media() string {
	return pluginhost.MediaAudio
}

func (s *pluginHostStream) Stats() StreamStats {
	if s == nil {
		return StreamStats{}
	}
	return s.buffer.statsSnapshot()
}

func (s *pluginHostStream) recordInvalid() {
	if s == nil {
		return
	}
	s.buffer.recordInvalid()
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
	procDone := make(chan struct{})
	s.stopCh = stopCh
	s.procDone = procDone
	s.mu.Unlock()
	s.logDebugf("stream receive loop starting: id=%d media=%s", s.streamID, pluginhost.MediaAudio)
	s.logDebugf("stream process loop starting: id=%d media=%s start-sample-pos=%d frames=%d",
		s.streamID, pluginhost.MediaAudio, startSamplePos, s.audioCfg.FramesPerPacket)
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

func (s *pluginHostStream) Close() error {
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
	s.logDebugf("stopping stream loops: id=%d media=%s", s.streamID, pluginhost.MediaAudio)
	if stopCh != nil {
		s.stopOnce.Do(func() { close(stopCh) })
	}
	if procDone != nil {
		<-procDone
	}
	stats := s.buffer.statsSnapshot()
	s.logDebugf("stream receive loop stopped: id=%d processed=%d dropped=%d",
		s.streamID, stats.Processed, stats.Dropped)
	s.logDebugf("stream stats: id=%d received=%d accepted=%d dropped=%d invalid=%d source-dropped=%d stale=%d duplicate=%d reordered=%d lost=%d overflow=%d processed=%d output=%d send-errors=%d process-errors=%d encode-errors=%d discontinuity=%d silence=%d",
		s.streamID, stats.Received, stats.Accepted, stats.Dropped, stats.Invalid, stats.SourceDropped,
		stats.Stale, stats.Duplicate, stats.Reordered, stats.Lost, stats.QueueOverflow,
		stats.Processed, stats.OutputPackets, stats.SendErrors, stats.ProcessErrors, stats.EncodeErrors,
		stats.Discontinuity, stats.Silence)
	if stats.SendErrors > 0 || stats.ProcessErrors > 0 || stats.EncodeErrors > 0 {
		s.logWarnf("stream ended with errors: id=%d send-errors=%d process-errors=%d encode-errors=%d",
			s.streamID, stats.SendErrors, stats.ProcessErrors, stats.EncodeErrors)
	}
	return nil
}

// handlePacket decodes and buffers one UDP packet delivered by the shared
// runtimeState dispatcher. It runs on the receive dispatcher goroutine, never
// on the audio processing thread.
func (s *pluginHostStream) handlePacket(data []byte, from *net.UDPAddr) {
	if s == nil {
		return
	}
	s.mu.Lock()
	started, closed := s.started, s.closed
	s.mu.Unlock()
	if closed || !started {
		return
	}
	if len(s.inputs) == 0 {
		// Input-less streams are driven by the processing pump and do
		// not decode received audio packets.
		s.logWarnf("dropping audio packet for input-less stream: stream=%d bytes=%d", s.streamID, len(data))
		s.buffer.recordInvalid()
		return
	}
	packet, err := s.codec.DecodeAudioInto(s.decodeSamples, data, s.streamID)
	if err != nil {
		s.logWarnf("dropping invalid audio packet: stream=%d bytes=%d: %v", s.streamID, len(data), err)
		s.buffer.recordInvalid()
		return
	}
	if !s.buffer.insert(packet.SamplePos, packet.Sequence, packet.Flags, packet.Samples, from, time.Now()) {
		if s.logEnabled(logging.LevelDebug) {
			s.logDebugf("dropped received audio packet: stream=%d sequence=%d samplePos=%d",
				s.streamID, packet.Sequence, packet.SamplePos)
		}
		return
	}
	s.signal()
}

func (s *pluginHostStream) processLoop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	var fatalErr error
	defer func() {
		if fatalErr != nil {
			s.signalStop()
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
	if s.conn == nil {
		return errors.New("stream UDP socket is not available")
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
