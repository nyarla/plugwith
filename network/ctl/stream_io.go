package ctl

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
)

const (
	// DefaultAudioRingPackets is the default input/output ring capacity in
	// framesPerPacket units for the generic ctl audio stream API.
	DefaultAudioRingPackets = 32

	// DefaultStreamReorderTimeout is how long the generic receiver waits after
	// seeing a future sample position before deciding the earlier packet is
	// missing and resynchronizing with silence.
	DefaultStreamReorderTimeout = 20 * time.Millisecond
)

var (
	// ErrInvalidStreamConfig reports an invalid generic stream configuration.
	ErrInvalidStreamConfig = errors.New("ctl: invalid stream config")

	// ErrStreamNotActive reports that no generic audio stream is active.
	ErrStreamNotActive = errors.New("ctl: no active audio stream")

	// ErrStreamClosed reports that the audio stream has stopped or the client
	// disconnected. Read/write calls return this error after stream shutdown.
	ErrStreamClosed = errors.New("ctl: audio stream closed")

	// ErrInvalidAudioFrames reports a frame buffer whose layout does not match
	// the stream's input/output channel count.
	ErrInvalidAudioFrames = errors.New("ctl: invalid audio frame buffer")

	// ErrAudioStreamNoInput reports a write to a stream with zero input
	// channels.
	ErrAudioStreamNoInput = errors.New("ctl: audio stream has no input channels")

	// ErrAudioStreamNoOutput reports a read from a stream with zero output
	// channels.
	ErrAudioStreamNoOutput = errors.New("ctl: audio stream has no output channels")
)

// StreamConfig configures the ctl-side audio stream I/O. AudioIn is the number
// of channels sent from the control client to the plugin (the plugin's input
// channels); AudioOut is the number received from the plugin. One direction may
// be zero, but both may not be zero.
//
// FramesPerPacket and SampleRate are independent of the plugin processing block
// size. SendEndpoint overrides the remote UDP destination for outgoing packets
// (defaults to the active instance's UDP endpoint). ReceiveEndpoint overrides
// the expected source UDP endpoint for incoming packets (defaults to
// SendEndpoint, then the active instance endpoint).
type StreamConfig struct {
	Media           proto.MediaType
	AudioIn         uint16
	AudioOut        uint16
	FramesPerPacket uint16
	SampleRate      uint32
	SendEndpoint    *proto.UDPEndpoint
	ReceiveEndpoint *proto.UDPEndpoint

	// InputRingFrames and OutputRingFrames are optional fixed ring capacities
	// in frames. Zero uses DefaultAudioRingPackets * FramesPerPacket. Explicit
	// capacities must be at least FramesPerPacket.
	InputRingFrames  int
	OutputRingFrames int

	// ReorderTimeout is the bounded wait before a future packet is treated as
	// a missing-packet gap. Zero uses DefaultStreamReorderTimeout.
	ReorderTimeout time.Duration

	// MIDIInputEvents and MIDIOutputEvents are optional fixed event-ring
	// capacities for a MIDI stream. Zero uses DefaultMIDIRingEvents. They are
	// rejected for audio streams.
	MIDIInputEvents  int
	MIDIOutputEvents int

	// MIDIReorderPackets is the number of out-of-order MIDI packets buffered
	// while waiting for a missing sequence. Zero uses DefaultMIDIReorderPackets.
	MIDIReorderPackets int

	// StartSamplePos is the stream's initial sample position. It defaults to 0.
	StartSamplePos uint64
}

func cloneStreamConfig(cfg StreamConfig) StreamConfig {
	out := cfg
	out.SendEndpoint = cloneEndpoint(cfg.SendEndpoint)
	out.ReceiveEndpoint = cloneEndpoint(cfg.ReceiveEndpoint)
	if out.Media == "" {
		out.Media = proto.MediaAudio
	}
	return out
}

// AudioStreamStats is a snapshot of generic ctl audio stream packet and ring
// statistics. DroppedPackets is the total of InvalidPackets, WrongSourcePackets,
// OutOfOrderPackets, DuplicatePackets and StalePackets.
type AudioStreamStats struct {
	SentPackets           uint64
	SendErrors            uint64
	ReceivedPackets       uint64
	AcceptedPackets       uint64
	DroppedPackets        uint64
	InvalidPackets        uint64
	WrongSourcePackets    uint64
	OutOfOrderPackets     uint64
	DuplicatePackets      uint64
	StalePackets          uint64
	LostPackets           uint64
	LostFrames            uint64
	SilencePackets        uint64
	DiscontinuityPackets  uint64
	InputOverflowFrames   uint64
	InputUnderflowFrames  uint64
	InputUnderflowPackets uint64
	OutputOverflowFrames  uint64
	OutputUnderflowFrames uint64
	WrittenFrames         uint64
	ReadFrames            uint64
	BufferedInputFrames   int
	BufferedOutputFrames  int
}

type audioStreamMode uint8

const (
	streamModeGeneric audioStreamMode = iota
	streamModePseudo
)

type audioStreamOptions struct {
	client         *Client
	streamID       uint64
	codec          *audio.Codec
	cfg            audio.Config
	conn           *net.UDPConn
	sendAddr       *net.UDPAddr
	expectedSource *net.UDPAddr
	startSamplePos uint64
	mode           audioStreamMode
	reorderTimeout time.Duration
	inputCapacity  int
	outputCapacity int
	pseudo         *pseudoAudioSink
}

type audioStreamIO struct {
	client          *Client
	streamID        uint64
	codec           *audio.Codec
	cfg             audio.Config
	conn            *net.UDPConn
	sendAddr        *net.UDPAddr
	expectedSource  *net.UDPAddr
	startSamplePos  uint64
	sendSamplePos   atomic.Uint64
	frameCount      uint16
	sendChannels    int
	receiveChannels int
	mode            audioStreamMode
	reorderTimeout  time.Duration
	pseudo          *pseudoAudioSink

	stopCh   chan struct{}
	stopOnce sync.Once
	stopDone chan struct{}
	wg       sync.WaitGroup

	readBuf       []byte
	decodeSamples []float32
	sendBuf       []byte
	sendSamples   []float32

	mu     sync.Mutex
	closed bool

	inputRing  *audioRing
	outputRing *audioRing

	stats             AudioStreamStats
	expectedSeq       uint32
	expectedSamplePos uint64
	lastAcceptedSeq   uint32
	lastAcceptedPos   uint64
	hasAccepted       bool
	gapStart          time.Time
}

func validateStreamEndpoint(endpoint *proto.UDPEndpoint, field string) *proto.Error {
	if endpoint == nil {
		return nil
	}
	if strings.TrimSpace(endpoint.Host) == "" {
		return protoError(proto.ErrorCodeInvalidMessage, "%s host is required", field)
	}
	if endpoint.Port == 0 {
		return protoError(proto.ErrorCodeInvalidMessage, "%s port must be between 1 and 65535", field)
	}
	return nil
}

func streamAudioConfig(base audio.Config, sampleRate uint32, frames, in, out uint16) audio.Config {
	cfg := base
	cfg.SampleRate = sampleRate
	cfg.FramesPerPacket = frames
	if in == out {
		cfg.Channels = in
		cfg.SendChannels = 0
		cfg.ReceiveChannels = 0
	} else {
		cfg.Channels = 0
		cfg.SendChannels = in
		cfg.ReceiveChannels = out
	}
	return cfg
}

// resolveStreamConfig validates a caller-provided StreamConfig and fills in
// defaults from the client audio configuration.
func (c *Client) resolveStreamConfig(cfg StreamConfig) (StreamConfig, *proto.Error) {
	out := cloneStreamConfig(cfg)
	if out.Media == "" {
		out.Media = proto.MediaAudio
	}
	if out.Media == proto.MediaMIDI {
		return c.resolveMIDIStreamConfig(out)
	}
	if out.Media != proto.MediaAudio {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream media %q is not supported", out.Media)
	}
	if out.MIDIInputEvents != 0 || out.MIDIOutputEvents != 0 || out.MIDIReorderPackets != 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"MIDI ring fields are not valid for an audio stream")
	}
	if out.FramesPerPacket == 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream framesPerPacket must be positive")
	}
	if out.AudioIn == 0 && out.AudioOut == 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"audio stream requires at least one input or output channel")
	}
	if out.SampleRate == 0 {
		out.SampleRate = c.cfg.Audio.SampleRate
	}
	if out.SampleRate != c.cfg.Audio.SampleRate {
		return StreamConfig{}, protoError(proto.ErrorCodeSampleRateMismatch,
			"stream sample rate %d does not match configured %d",
			out.SampleRate, c.cfg.Audio.SampleRate)
	}
	if perr := validateStreamEndpoint(out.SendEndpoint, "stream.sendEndpoint"); perr != nil {
		return StreamConfig{}, perr
	}
	if perr := validateStreamEndpoint(out.ReceiveEndpoint, "stream.receiveEndpoint"); perr != nil {
		return StreamConfig{}, perr
	}
	streamCfg := streamAudioConfig(c.audioConfig, out.SampleRate, out.FramesPerPacket, out.AudioIn, out.AudioOut)
	if err := streamCfg.Validate(); err != nil {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage, "stream audio configuration: %v", err)
	}
	defaultCapacity := int(out.FramesPerPacket) * DefaultAudioRingPackets
	if defaultCapacity < int(out.FramesPerPacket) {
		defaultCapacity = int(out.FramesPerPacket)
	}
	if out.InputRingFrames == 0 {
		out.InputRingFrames = defaultCapacity
	} else if out.InputRingFrames < int(out.FramesPerPacket) {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream inputRingFrames %d must be at least framesPerPacket %d",
			out.InputRingFrames, out.FramesPerPacket)
	}
	if out.OutputRingFrames == 0 {
		out.OutputRingFrames = defaultCapacity
	} else if out.OutputRingFrames < int(out.FramesPerPacket) {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream outputRingFrames %d must be at least framesPerPacket %d",
			out.OutputRingFrames, out.FramesPerPacket)
	}
	if out.ReorderTimeout < 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream reorderTimeout must not be negative")
	}
	if out.ReorderTimeout == 0 {
		out.ReorderTimeout = DefaultStreamReorderTimeout
	}
	return out, nil
}

func newAudioStreamIO(opts audioStreamOptions) *audioStreamIO {
	receiveChannels := int(opts.cfg.ReceiveChannelCount())
	sendChannels := int(opts.cfg.SendChannelCount())
	frames := int(opts.cfg.FramesPerPacket)
	e := &audioStreamIO{
		client:            opts.client,
		streamID:          opts.streamID,
		codec:             opts.codec,
		cfg:               opts.cfg,
		conn:              opts.conn,
		sendAddr:          opts.sendAddr,
		expectedSource:    opts.expectedSource,
		startSamplePos:    opts.startSamplePos,
		frameCount:        opts.cfg.FramesPerPacket,
		sendChannels:      sendChannels,
		receiveChannels:   receiveChannels,
		mode:              opts.mode,
		reorderTimeout:    opts.reorderTimeout,
		pseudo:            opts.pseudo,
		stopCh:            make(chan struct{}),
		stopDone:          make(chan struct{}),
		readBuf:           make([]byte, opts.cfg.MaxPacketSize+1),
		decodeSamples:     make([]float32, receiveChannels*frames),
		sendBuf:           make([]byte, 0, opts.cfg.SendPacketSize()),
		sendSamples:       make([]float32, sendChannels*frames),
		expectedSamplePos: opts.startSamplePos,
	}
	e.sendSamplePos.Store(opts.startSamplePos)
	if opts.mode == streamModeGeneric {
		e.inputRing = newAudioRing(sendChannels, opts.inputCapacity)
		e.outputRing = newAudioRing(receiveChannels, opts.outputCapacity)
	}
	return e
}

func (e *audioStreamIO) start() {
	if e == nil {
		return
	}
	if e.mode == streamModePseudo {
		if e.sendChannels > 0 {
			e.wg.Add(1)
			go e.runPseudoSender()
		}
	} else if e.sendChannels > 0 {
		e.wg.Add(1)
		go e.runGenericSender()
	}
	// Incoming UDP packets are dispatched by the client's shared UDP receiver
	// to handleUDPPacket so audio and MIDI streams can share one socket.
	go func() {
		e.wg.Wait()
		close(e.stopDone)
	}()
}

func (e *audioStreamIO) stop() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.stopOnce.Do(func() { close(e.stopCh) })
	<-e.stopDone
}

// failFromIO closes the stream after a non-stop receiver error. It does not
// wait for goroutines because it is called from the receive loop itself.
func (e *audioStreamIO) failFromIO() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.stopOnce.Do(func() { close(e.stopCh) })
}

func (e *audioStreamIO) addSendError() {
	e.mu.Lock()
	if !e.closed {
		e.stats.SendErrors++
	}
	e.mu.Unlock()
}

func (e *audioStreamIO) recordRejected(kind string) {
	e.mu.Lock()
	e.stats.ReceivedPackets++
	switch kind {
	case "source":
		e.stats.WrongSourcePackets++
	case "invalid":
		e.stats.InvalidPackets++
	default:
		e.stats.InvalidPackets++
	}
	e.stats.DroppedPackets++
	e.mu.Unlock()
	if e.mode == streamModePseudo && e.client != nil {
		e.client.signalPseudo()
	}
}

func (e *audioStreamIO) runPseudoSender() {
	defer e.wg.Done()
	if !matchesFixtureAudio(e.cfg) {
		return
	}
	for block := 0; block < fixture.Blocks; block++ {
		select {
		case <-e.stopCh:
			return
		default:
		}
		samples, err := fixture.InputBlock(block)
		if err != nil {
			e.addSendError()
			e.client.signalPseudo()
			continue
		}
		packet := audio.AudioPacket{
			StreamID:  e.streamID,
			Sequence:  uint32(block),
			SamplePos: uint64(block * int(e.cfg.FramesPerPacket)),
			Frames:    e.cfg.FramesPerPacket,
			Samples:   samples,
		}
		encoded, err := e.codec.AppendAudio(e.sendBuf[:0], packet)
		if err != nil {
			e.addSendError()
			e.client.signalPseudo()
			continue
		}
		e.sendBuf = encoded
		if _, err := e.conn.WriteToUDP(encoded, e.sendAddr); err != nil {
			select {
			case <-e.stopCh:
				return
			default:
			}
			e.addSendError()
			e.client.signalPseudo()
			continue
		}
		e.mu.Lock()
		if !e.closed {
			e.stats.SentPackets++
		}
		e.mu.Unlock()
		e.client.signalPseudo()
	}
}

func (e *audioStreamIO) runGenericSender() {
	defer e.wg.Done()
	frames := int(e.frameCount)
	interval := time.Duration(frames) * time.Second / time.Duration(e.cfg.SampleRate)
	if interval <= 0 {
		interval = time.Millisecond
	}
	seq := uint32(0)
	samplePos := e.startSamplePos
	next := time.Now().Add(interval)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		wait := time.Until(next)
		if wait > 0 {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
			select {
			case <-e.stopCh:
				return
			case <-timer.C:
			}
		}
		select {
		case <-e.stopCh:
			return
		default:
		}
		e.sendSamplePos.Store(samplePos + uint64(frames))
		e.sendGenericPacket(seq, samplePos)
		seq++
		samplePos += uint64(frames)
		next = next.Add(interval)
		if now := time.Now(); next.Before(now) {
			next = now.Add(interval)
		}
	}
}

func (e *audioStreamIO) sendGenericPacket(seq uint32, samplePos uint64) {
	frames := int(e.frameCount)
	channels := e.sendChannels
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	flags := audio.Flags(0)
	n := e.inputRing.readFlat(e.sendSamples, frames, frames)
	if n < frames {
		for ch := 0; ch < channels; ch++ {
			start := ch*frames + n
			clear(e.sendSamples[start : (ch+1)*frames])
		}
		e.stats.InputUnderflowPackets++
		e.stats.InputUnderflowFrames += uint64(frames - n)
		flags |= audio.FlagSilence
	}
	e.mu.Unlock()

	packet := audio.AudioPacket{
		Flags:     flags,
		StreamID:  e.streamID,
		Sequence:  seq,
		SamplePos: samplePos,
		Frames:    e.frameCount,
		Samples:   e.sendSamples[:channels*frames],
	}
	encoded, err := e.codec.AppendAudio(e.sendBuf[:0], packet)
	if err != nil {
		e.addSendError()
		return
	}
	e.sendBuf = encoded
	if _, err := e.conn.WriteToUDP(encoded, e.sendAddr); err != nil {
		select {
		case <-e.stopCh:
			return
		default:
		}
		e.addSendError()
		return
	}
	e.mu.Lock()
	if !e.closed {
		e.stats.SentPackets++
	}
	e.mu.Unlock()
}

// handleUDPPacket validates and processes one raw audio packet delivered by the
// client's shared UDP receiver. It runs on the receiver goroutine and never
// blocks on plugin or caller work.
func (e *audioStreamIO) handleUDPPacket(data []byte, from *net.UDPAddr) {
	if e == nil {
		return
	}
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return
	}
	if len(data) > len(e.readBuf) {
		e.recordRejected("invalid")
		return
	}
	copy(e.readBuf, data)
	if e.receiveChannels == 0 {
		e.recordRejected("invalid")
		return
	}
	if !udpAddrMatches(e.expectedSource, from) {
		e.recordRejected("source")
		return
	}
	packet, err := e.codec.DecodeAudioInto(e.decodeSamples, e.readBuf[:len(data)], e.streamID)
	if err != nil {
		e.recordRejected("invalid")
		return
	}
	e.processIncoming(packet, time.Now())
}

func udpAddrMatches(expected, actual *net.UDPAddr) bool {
	if expected == nil || actual == nil {
		return false
	}
	if expected.Port != actual.Port {
		return false
	}
	if expected.IP != nil && !expected.IP.Equal(actual.IP) {
		return false
	}
	return true
}

func (e *audioStreamIO) processIncoming(packet audio.AudioPacket, now time.Time) {
	frames := int(e.frameCount)
	e.mu.Lock()
	e.stats.ReceivedPackets++
	if e.closed {
		e.mu.Unlock()
		return
	}
	accepted := false
	missingFrames := 0
	switch {
	case packet.Sequence == e.expectedSeq && packet.SamplePos == e.expectedSamplePos:
		e.gapStart = time.Time{}
		accepted = true
	case packet.SamplePos < e.expectedSamplePos:
		if e.hasAccepted && packet.SamplePos == e.lastAcceptedPos && packet.Sequence == e.lastAcceptedSeq {
			e.stats.DuplicatePackets++
		} else {
			e.stats.StalePackets++
		}
		e.stats.DroppedPackets++
	case packet.SamplePos == e.expectedSamplePos:
		e.stats.OutOfOrderPackets++
		e.stats.DroppedPackets++
	default:
		// Future sample position: drop out-of-order packets, but after the
		// bounded reorder window treat an aligned gap as missing and resync
		// with silence so one lost packet cannot stall the stream forever.
		if e.mode == streamModeGeneric && e.reorderTimeout > 0 {
			if e.gapStart.IsZero() {
				e.gapStart = now
			}
			if now.Sub(e.gapStart) >= e.reorderTimeout {
				delta := packet.SamplePos - e.expectedSamplePos
				if delta%uint64(frames) == 0 &&
					packet.Sequence == e.expectedSeq+uint32(delta/uint64(frames)) {
					missingPackets := delta / uint64(frames)
					e.stats.LostPackets += missingPackets
					e.stats.LostFrames += delta
					fill := delta
					if e.outputRing != nil && fill > uint64(e.outputRing.capacity) {
						fill = uint64(e.outputRing.capacity)
					}
					missingFrames = int(fill)
					e.expectedSamplePos = packet.SamplePos
					e.expectedSeq = packet.Sequence
					e.gapStart = time.Time{}
					accepted = true
				} else {
					e.stats.OutOfOrderPackets++
					e.stats.DroppedPackets++
				}
			} else {
				e.stats.OutOfOrderPackets++
				e.stats.DroppedPackets++
			}
		} else {
			e.stats.OutOfOrderPackets++
			e.stats.DroppedPackets++
		}
	}
	if accepted {
		if e.pseudo != nil {
			e.pseudo.appendLocked(packet.Samples, frames)
		} else if e.outputRing != nil {
			if missingFrames > 0 {
				_, dropped := e.outputRing.writeZeroFlatOverwrite(missingFrames)
				e.stats.OutputOverflowFrames += uint64(dropped)
			}
			_, dropped := e.outputRing.writeFlatOverwrite(packet.Samples, frames, frames)
			e.stats.OutputOverflowFrames += uint64(dropped)
		}
		e.stats.AcceptedPackets++
		if packet.Flags&audio.FlagSilence != 0 {
			e.stats.SilencePackets++
		}
		if packet.Flags&audio.FlagDiscontinuity != 0 {
			e.stats.DiscontinuityPackets++
		}
		e.lastAcceptedSeq = packet.Sequence
		e.lastAcceptedPos = packet.SamplePos
		e.hasAccepted = true
		e.expectedSeq++
		e.expectedSamplePos += uint64(frames)
	}
	e.mu.Unlock()
	if e.mode == streamModePseudo && e.client != nil {
		e.client.signalPseudo()
	}
}

func (e *audioStreamIO) statsSnapshot() AudioStreamStats {
	if e == nil {
		return AudioStreamStats{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	stats := e.stats
	if e.inputRing != nil {
		stats.BufferedInputFrames = e.inputRing.buffered()
	}
	if e.outputRing != nil {
		stats.BufferedOutputFrames = e.outputRing.buffered()
	}
	return stats
}

func (e *audioStreamIO) pseudoOutput() PseudoOutput {
	if e == nil {
		return PseudoOutput{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pseudo == nil {
		return PseudoOutput{}
	}
	return e.pseudo.snapshot(e.streamID, e.cfg, e.stats)
}

func (e *audioStreamIO) writeFlat(samples []float32) (int, error) {
	if e == nil {
		return 0, ErrStreamClosed
	}
	channels := e.sendChannels
	if channels == 0 {
		return 0, ErrAudioStreamNoInput
	}
	if len(samples)%channels != 0 {
		return 0, fmt.Errorf("%w: samples length %d is not a multiple of input channels %d",
			ErrInvalidAudioFrames, len(samples), channels)
	}
	frames := len(samples) / channels
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, ErrStreamClosed
	}
	if frames == 0 {
		return 0, nil
	}
	n := e.inputRing.writeFlat(samples, frames, frames)
	if n < frames {
		e.stats.InputOverflowFrames += uint64(frames - n)
	}
	e.stats.WrittenFrames += uint64(n)
	return n, nil
}

func (e *audioStreamIO) writeChannels(src [][]float32) (int, error) {
	if e == nil {
		return 0, ErrStreamClosed
	}
	channels := e.sendChannels
	if channels == 0 {
		return 0, ErrAudioStreamNoInput
	}
	if len(src) != channels {
		return 0, fmt.Errorf("%w: got %d channels, want %d",
			ErrInvalidAudioFrames, len(src), channels)
	}
	frames := 0
	if channels > 0 {
		frames = len(src[0])
	}
	for ch := 1; ch < channels; ch++ {
		if len(src[ch]) != frames {
			return 0, fmt.Errorf("%w: channel %d has %d frames, want %d",
				ErrInvalidAudioFrames, ch, len(src[ch]), frames)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, ErrStreamClosed
	}
	if frames == 0 {
		return 0, nil
	}
	n := e.inputRing.writeChannels(src, frames)
	if n < frames {
		e.stats.InputOverflowFrames += uint64(frames - n)
	}
	e.stats.WrittenFrames += uint64(n)
	return n, nil
}

func (e *audioStreamIO) readFlat(dst []float32) (int, error) {
	if e == nil {
		return 0, ErrStreamClosed
	}
	channels := e.receiveChannels
	if channels == 0 {
		return 0, ErrAudioStreamNoOutput
	}
	if len(dst)%channels != 0 {
		return 0, fmt.Errorf("%w: destination length %d is not a multiple of output channels %d",
			ErrInvalidAudioFrames, len(dst), channels)
	}
	frames := len(dst) / channels
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, ErrStreamClosed
	}
	if frames == 0 {
		return 0, nil
	}
	n := e.outputRing.readFlat(dst, frames, frames)
	if n < frames {
		for ch := 0; ch < channels; ch++ {
			start := ch*frames + n
			clear(dst[start : (ch+1)*frames])
		}
		e.stats.OutputUnderflowFrames += uint64(frames - n)
	}
	e.stats.ReadFrames += uint64(n)
	return n, nil
}

func (e *audioStreamIO) readChannels(dst [][]float32) (int, error) {
	if e == nil {
		return 0, ErrStreamClosed
	}
	channels := e.receiveChannels
	if channels == 0 {
		return 0, ErrAudioStreamNoOutput
	}
	if len(dst) != channels {
		return 0, fmt.Errorf("%w: got %d channels, want %d",
			ErrInvalidAudioFrames, len(dst), channels)
	}
	frames := len(dst[0])
	for ch := 1; ch < channels; ch++ {
		if len(dst[ch]) != frames {
			return 0, fmt.Errorf("%w: channel %d has %d frames, want %d",
				ErrInvalidAudioFrames, ch, len(dst[ch]), frames)
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, ErrStreamClosed
	}
	if frames == 0 {
		return 0, nil
	}
	n := e.outputRing.readChannels(dst, frames)
	if n < frames {
		for ch := 0; ch < channels; ch++ {
			clear(dst[ch][n:frames])
		}
		e.stats.OutputUnderflowFrames += uint64(frames - n)
	}
	e.stats.ReadFrames += uint64(n)
	return n, nil
}

func (c *Client) currentAudioIO() (*audioStreamIO, error) {
	if c == nil {
		return nil, ErrStreamNotActive
	}
	c.mu.Lock()
	e := c.streamIO
	closed := c.hasClosedAudio
	c.mu.Unlock()
	if e != nil {
		if e.mode == streamModeGeneric {
			return e, nil
		}
		return nil, ErrStreamNotActive
	}
	if closed {
		return nil, ErrStreamClosed
	}
	return nil, ErrStreamNotActive
}

// WriteAudio writes channel-major planar audio frames to the stream's fixed
// input ring without blocking. len(samples) must be a multiple of the configured
// AudioIn channel count; the channel stride is the resulting frame count. It
// returns the number of frames accepted (possibly less than requested when the
// ring is full) and records overflow in AudioStreamStats. If the stream is
// stopped or disconnected it returns 0 and ErrStreamClosed.
func (c *Client) WriteAudio(samples []float32) (int, error) {
	e, err := c.currentAudioIO()
	if err != nil {
		return 0, err
	}
	return e.writeFlat(samples)
}

// WriteAudioChannels writes per-channel slices to the fixed input ring without
// blocking. All channels must have the same length.
func (c *Client) WriteAudioChannels(src [][]float32) (int, error) {
	e, err := c.currentAudioIO()
	if err != nil {
		return 0, err
	}
	return e.writeChannels(src)
}

// ReadAudio reads up to len(dst)/AudioOut frames from the output ring into
// channel-major planar dst without blocking. The channel stride is the requested
// frame count. Missing frames are zero-filled and counted as underflow. It
// returns the number of frames actually read. If the stream is stopped or
// disconnected it returns 0 and ErrStreamClosed.
func (c *Client) ReadAudio(dst []float32) (int, error) {
	e, err := c.currentAudioIO()
	if err != nil {
		return 0, err
	}
	return e.readFlat(dst)
}

// ReadAudioChannels reads up to len(dst[ch]) frames per channel from the output
// ring without blocking. Missing frames on every channel are zero-filled.
func (c *Client) ReadAudioChannels(dst [][]float32) (int, error) {
	e, err := c.currentAudioIO()
	if err != nil {
		return 0, err
	}
	return e.readChannels(dst)
}

// AudioStreamStats returns a snapshot of the active generic audio stream
// statistics, or the final snapshot after the stream stopped. It returns zero
// statistics when no generic audio stream has started.
func (c *Client) AudioStreamStats() AudioStreamStats {
	if c == nil {
		return AudioStreamStats{}
	}
	c.mu.Lock()
	e := c.streamIO
	closed := c.hasClosedAudio
	last := c.lastAudioStats
	c.mu.Unlock()
	if e != nil && e.mode == streamModeGeneric {
		return e.statsSnapshot()
	}
	if closed {
		return last
	}
	return AudioStreamStats{}
}

// AudioSendSamplePos returns the sample position of the next generic audio
// packet the stream sender will build, or false when no generic audio stream
// is active. The JACK bridge uses it to align its own frame timeline with the
// stream timeline at startup.
func (c *Client) AudioSendSamplePos() (uint64, bool) {
	if c == nil {
		return 0, false
	}
	c.mu.Lock()
	e := c.streamIO
	c.mu.Unlock()
	if e == nil || e.mode != streamModeGeneric {
		return 0, false
	}
	return e.sendSamplePos.Load(), true
}

func (c *Client) resolveStreamEndpoints(cfg StreamConfig) (sendAddr, receiveAddr *net.UDPAddr, perr *proto.Error) {
	c.mu.Lock()
	conn := c.udpConn
	var instanceEndpoint *proto.UDPEndpoint
	if c.instance != nil {
		instanceEndpoint = cloneEndpoint(c.instance.UDPEndpoint)
	}
	c.mu.Unlock()
	if conn == nil {
		return nil, nil, protoError(proto.ErrorCodeUDPUnreachable,
			"control client UDP socket is not available")
	}
	sendEndpoint := cloneEndpoint(cfg.SendEndpoint)
	if sendEndpoint == nil {
		sendEndpoint = cloneEndpoint(instanceEndpoint)
	}
	receiveEndpoint := cloneEndpoint(cfg.ReceiveEndpoint)
	if receiveEndpoint == nil {
		if cfg.SendEndpoint != nil {
			receiveEndpoint = cloneEndpoint(cfg.SendEndpoint)
		} else {
			receiveEndpoint = cloneEndpoint(instanceEndpoint)
		}
	}
	if cfg.AudioIn > 0 {
		if sendEndpoint == nil {
			return nil, nil, protoError(proto.ErrorCodeUDPUnreachable,
				"stream send endpoint is missing")
		}
		addr, err := resolveRemoteEndpoint(sendEndpoint)
		if err != nil {
			return nil, nil, protoError(proto.ErrorCodeUDPUnreachable, "%v", err)
		}
		sendAddr = addr
	}
	if cfg.AudioOut > 0 {
		if receiveEndpoint == nil {
			return nil, nil, protoError(proto.ErrorCodeUDPUnreachable,
				"stream receive endpoint is missing")
		}
		addr, err := resolveRemoteEndpoint(receiveEndpoint)
		if err != nil {
			return nil, nil, protoError(proto.ErrorCodeUDPUnreachable, "%v", err)
		}
		receiveAddr = addr
	}
	return sendAddr, receiveAddr, nil
}

// startAudioStreamIO validates and starts the generic audio stream engine for
// streamID using cfg. The client UDP socket must already be bound.
func (c *Client) startAudioStreamIO(streamID uint64, cfg StreamConfig) *proto.Error {
	cfg = cloneStreamConfig(cfg)
	sendAddr, receiveAddr, perr := c.resolveStreamEndpoints(cfg)
	if perr != nil {
		return perr
	}
	c.mu.Lock()
	if c.streamIO != nil {
		c.mu.Unlock()
		return protoError(proto.ErrorCodeConnectionConflict, "control client already has an active stream")
	}
	conn := c.udpConn
	base := c.audioConfig
	c.mu.Unlock()
	if conn == nil {
		return protoError(proto.ErrorCodeUDPUnreachable, "control client UDP socket is not available")
	}
	streamCfg := streamAudioConfig(base, cfg.SampleRate, cfg.FramesPerPacket, cfg.AudioIn, cfg.AudioOut)
	if err := streamCfg.Validate(); err != nil {
		return protoError(proto.ErrorCodeInvalidMessage, "stream audio configuration: %v", err)
	}
	codec, err := audio.NewCodec(streamCfg)
	if err != nil {
		return protoError(proto.ErrorCodeInvalidMessage, "stream audio codec: %v", err)
	}
	engine := newAudioStreamIO(audioStreamOptions{
		client:         c,
		streamID:       streamID,
		codec:          codec,
		cfg:            streamCfg,
		conn:           conn,
		sendAddr:       sendAddr,
		expectedSource: receiveAddr,
		startSamplePos: cfg.StartSamplePos,
		mode:           streamModeGeneric,
		reorderTimeout: cfg.ReorderTimeout,
		inputCapacity:  cfg.InputRingFrames,
		outputCapacity: cfg.OutputRingFrames,
	})
	c.mu.Lock()
	if c.streamIO != nil {
		c.mu.Unlock()
		return protoError(proto.ErrorCodeConnectionConflict, "control client already has an active stream")
	}
	c.streamIO = engine
	c.hasClosedAudio = false
	c.lastAudioStats = AudioStreamStats{}
	c.mu.Unlock()
	engine.start()
	if perr := c.registerUDPHandler(streamID, proto.MediaAudio, engine.handleUDPPacket, engine.failFromIO); perr != nil {
		c.mu.Lock()
		if c.streamIO == engine {
			c.streamIO = nil
		}
		c.mu.Unlock()
		engine.stop()
		return perr
	}
	return nil
}

// stopStreamIO stops whichever pseudo or generic stream is active and records
// its final statistics/snapshot. It is idempotent and safe on nil clients.
func (c *Client) stopStreamIO() {
	if c == nil {
		return
	}
	c.mu.Lock()
	engine := c.streamIO
	c.streamIO = nil
	if engine != nil {
		delete(c.udpHandlers, engine.streamID)
	}
	c.mu.Unlock()
	if engine == nil {
		return
	}
	engine.stop()
	if engine.mode == streamModePseudo {
		out := engine.pseudoOutput()
		c.pseudoMu.Lock()
		c.pseudoLast = out
		c.signalPseudoLocked()
		c.pseudoMu.Unlock()
		return
	}
	stats := engine.statsSnapshot()
	c.mu.Lock()
	c.lastAudioStats = stats
	c.hasClosedAudio = true
	c.mu.Unlock()
}
