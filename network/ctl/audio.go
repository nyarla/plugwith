package ctl

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
)

var (
	// ErrPseudoOutputIncomplete reports that the client stopped before the
	// requested number of pseudo output frames arrived.
	ErrPseudoOutputIncomplete = errors.New("ctl: pseudo output incomplete")

	// ErrInvalidPseudoFrames reports a negative pseudo output frame target.
	ErrInvalidPseudoFrames = errors.New("ctl: invalid pseudo output frame count")
)

// PseudoOutput is a snapshot of the ordered audio frames received from the
// remote UDP endpoint. Samples use channel-major planar layout for all Frames:
// Samples[ch*Frames+frame].
type PseudoOutput struct {
	// StreamID is the control-plane stream ID of the audio I/O.
	StreamID uint64 `json:"streamId"`
	// SampleRate is the configured stream sample rate.
	SampleRate uint32 `json:"sampleRate"`
	// Channels is the configured channel count.
	Channels int `json:"channels"`
	// FramesPerPacket is the configured frame count in each UDP packet.
	FramesPerPacket int `json:"framesPerPacket"`
	// Packets is the number of valid packets accumulated in Samples.
	Packets uint64 `json:"packets"`
	// Frames is the number of accumulated audio frames per channel.
	Frames int `json:"frames"`
	// Samples holds Frames * Channels float32 samples in channel-major
	// planar layout.
	Samples []float32 `json:"samples"`
	// Sent is the number of fixed pseudo input packets sent successfully.
	Sent uint64 `json:"sent"`
	// SendErrors is the number of pseudo input packets that could not be sent.
	SendErrors uint64 `json:"sendErrors"`
	// Dropped is the number of received packets rejected by validation,
	// source checking, or sequence/sample-order checking.
	Dropped uint64 `json:"dropped"`
}

func clonePseudoOutput(out PseudoOutput) PseudoOutput {
	if len(out.Samples) > 0 {
		out.Samples = append([]float32(nil), out.Samples...)
	} else {
		out.Samples = nil
	}
	return out
}

func resolveCtlAudioConfig(a config.AudioConfig) (audio.Config, error) {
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

func matchesFixtureAudio(cfg audio.Config) bool {
	return cfg.SampleRate == fixture.SampleRate &&
		int(cfg.Channels) == fixture.Channels &&
		int(cfg.FramesPerPacket) == fixture.FramesPerPacket
}

// pseudoAudioSink accumulates ordered pseudo output frames. The engine holds
// its mutex while appending and snapshotting.
type pseudoAudioSink struct {
	channels [][]float32
	frames   int
	packets  uint64
}

func newPseudoAudioSink(channels, preallocFrames int) *pseudoAudioSink {
	if channels < 0 {
		channels = 0
	}
	if preallocFrames < 0 {
		preallocFrames = 0
	}
	sink := &pseudoAudioSink{channels: make([][]float32, channels)}
	for ch := range sink.channels {
		sink.channels[ch] = make([]float32, 0, preallocFrames)
	}
	return sink
}

func (s *pseudoAudioSink) appendLocked(samples []float32, frames int) {
	if s == nil || frames <= 0 {
		return
	}
	for ch := range s.channels {
		start := ch * frames
		if start+frames > len(samples) {
			return
		}
		s.channels[ch] = append(s.channels[ch], samples[start:start+frames]...)
	}
	s.packets++
	s.frames += frames
}

func (s *pseudoAudioSink) snapshot(streamID uint64, cfg audio.Config, stats AudioStreamStats) PseudoOutput {
	if s == nil {
		return PseudoOutput{}
	}
	channels := len(s.channels)
	frames := s.frames
	samples := make([]float32, channels*frames)
	for ch := 0; ch < channels; ch++ {
		copy(samples[ch*frames:(ch+1)*frames], s.channels[ch][:frames])
	}
	return PseudoOutput{
		StreamID:        streamID,
		SampleRate:      cfg.SampleRate,
		Channels:        channels,
		FramesPerPacket: int(cfg.FramesPerPacket),
		Packets:         s.packets,
		Frames:          frames,
		Samples:         samples,
		Sent:            stats.SentPackets,
		SendErrors:      stats.SendErrors,
		Dropped:         stats.DroppedPackets,
	}
}

func resolveRemoteEndpoint(endpoint *proto.UDPEndpoint) (*net.UDPAddr, error) {
	if endpoint == nil {
		return nil, errors.New("remote UDP endpoint is missing")
	}
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(endpoint.Host, strconv.Itoa(int(endpoint.Port))))
	if err != nil {
		return nil, fmt.Errorf("resolve remote UDP endpoint %s:%d: %w", endpoint.Host, endpoint.Port, err)
	}
	return addr, nil
}

// startPseudoIO begins the legacy PoC pseudo source/sink on the active client
// UDP socket for streamID. It is a no-op when the client has no active UDP
// socket (for example manually constructed stream-handler test clients) or has
// no active instance endpoint to send to.
func (c *Client) startPseudoIO(streamID uint64) *proto.Error {
	if c == nil || streamID == 0 {
		return nil
	}
	c.mu.Lock()
	conn := c.udpConn
	var endpoint *proto.UDPEndpoint
	if c.instance != nil {
		endpoint = cloneEndpoint(c.instance.UDPEndpoint)
	}
	codec := c.codec
	audioCfg := c.audioConfig
	c.mu.Unlock()
	if conn == nil || endpoint == nil {
		return nil
	}
	if codec == nil {
		var err error
		codec, err = audio.NewCodec(audioCfg)
		if err != nil {
			return protoError(proto.ErrorCodeInvalidMessage, "ctl audio config: %v", err)
		}
	}
	remote, err := resolveRemoteEndpoint(endpoint)
	if err != nil {
		return protoError(proto.ErrorCodeUDPUnreachable, "%v", err)
	}
	preallocFrames := int(audioCfg.FramesPerPacket) * fixture.Blocks
	sink := newPseudoAudioSink(int(audioCfg.ReceiveChannelCount()), preallocFrames)
	engine := newAudioStreamIO(audioStreamOptions{
		client:         c,
		streamID:       streamID,
		codec:          codec,
		cfg:            audioCfg,
		conn:           conn,
		sendAddr:       remote,
		expectedSource: remote,
		startSamplePos: 0,
		mode:           streamModePseudo,
		pseudo:         sink,
	})

	c.mu.Lock()
	if c.streamIO != nil {
		c.mu.Unlock()
		return nil
	}
	c.streamIO = engine
	c.mu.Unlock()

	c.pseudoMu.Lock()
	c.pseudoLast = PseudoOutput{}
	c.signalPseudoLocked()
	c.pseudoMu.Unlock()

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

// stopPseudoIO stops the active pseudo/generic stream. It is kept for the
// existing pseudo I/O call sites and delegates to stopStreamIO.
func (c *Client) stopPseudoIO() {
	c.stopStreamIO()
}

func (c *Client) signalPseudo() {
	if c == nil {
		return
	}
	c.pseudoMu.Lock()
	c.signalPseudoLocked()
	c.pseudoMu.Unlock()
}

func (c *Client) signalPseudoLocked() {
	if c.pseudoNotify == nil {
		c.pseudoNotify = make(chan struct{}, 1)
	}
	select {
	case c.pseudoNotify <- struct{}{}:
	default:
	}
}

func (c *Client) pseudoWaitChan() <-chan struct{} {
	c.pseudoMu.Lock()
	defer c.pseudoMu.Unlock()
	if c.pseudoNotify == nil {
		c.pseudoNotify = make(chan struct{}, 1)
	}
	return c.pseudoNotify
}

// PseudoOutput returns a snapshot of the accumulated pseudo output. While a
// stream is active the live output is returned; after stream stop the final
// snapshot remains available until the next stream starts or the client is
// discarded. The returned sample slice is a copy.
func (c *Client) PseudoOutput() PseudoOutput {
	if c == nil {
		return PseudoOutput{}
	}
	c.mu.Lock()
	engine := c.streamIO
	c.mu.Unlock()
	if engine != nil && engine.mode == streamModePseudo {
		return engine.pseudoOutput()
	}
	c.pseudoMu.Lock()
	last := clonePseudoOutput(c.pseudoLast)
	c.pseudoMu.Unlock()
	return last
}

// WaitPseudoOutput waits until at least frames frames of valid pseudo output
// have been accumulated, ctx is done, or the client terminates. The returned
// snapshot preserves received packets in sequence/sample order.
func (c *Client) WaitPseudoOutput(ctx context.Context, frames int) (PseudoOutput, error) {
	if frames < 0 {
		return PseudoOutput{}, fmt.Errorf("%w: %d", ErrInvalidPseudoFrames, frames)
	}
	if c == nil {
		return PseudoOutput{}, ErrNotRegistered
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		out := c.PseudoOutput()
		if out.Frames >= frames {
			return out, nil
		}
		wait := c.pseudoWaitChan()
		select {
		case <-ctx.Done():
			return c.PseudoOutput(), ctx.Err()
		case <-c.Done():
			out = c.PseudoOutput()
			if out.Frames >= frames {
				return out, nil
			}
			inc := fmt.Errorf("%w: got %d frames, want %d", ErrPseudoOutputIncomplete, out.Frames, frames)
			if err := c.Err(); err != nil {
				return out, errors.Join(inc, err)
			}
			return out, inc
		case <-wait:
		}
	}
}
