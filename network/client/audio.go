package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
)

var (
	// ErrPseudoOutputIncomplete reports that the client stopped before the
	// requested number of pseudo output frames arrived.
	ErrPseudoOutputIncomplete = errors.New("client: pseudo output incomplete")

	// ErrInvalidPseudoFrames reports a negative pseudo output frame target.
	ErrInvalidPseudoFrames = errors.New("client: invalid pseudo output frame count")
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

func resolveClientAudioConfig(a config.AudioConfig) (audio.Config, error) {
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

// clientAudio owns the per-stream pseudo input sender, UDP receiver, and
// accumulated output buffers. The Client owns the underlying UDP socket and
// closes it when the stream stops or the client terminates.
type clientAudio struct {
	client   *Client
	streamID uint64
	codec    *audio.Codec
	cfg      audio.Config
	conn     *net.UDPConn
	remote   *net.UDPAddr

	stopCh   chan struct{}
	stopOnce sync.Once
	done     chan struct{}

	readBuf       []byte
	decodeSamples []float32
	sendBuf       []byte

	mu         sync.Mutex
	channels   [][]float32
	received   uint64
	frames     int
	sent       uint64
	sendErrors uint64
	dropped    uint64
}

func newClientAudio(c *Client, streamID uint64, codec *audio.Codec, cfg audio.Config, conn *net.UDPConn, remote *net.UDPAddr) *clientAudio {
	channels := int(cfg.Channels)
	frames := int(cfg.FramesPerPacket)
	sampleCount := channels * frames
	preallocFrames := frames * fixture.Blocks
	a := &clientAudio{
		client:        c,
		streamID:      streamID,
		codec:         codec,
		cfg:           cfg,
		conn:          conn,
		remote:        remote,
		stopCh:        make(chan struct{}),
		done:          make(chan struct{}),
		readBuf:       make([]byte, cfg.MaxPacketSize+1),
		decodeSamples: make([]float32, sampleCount),
		sendBuf:       make([]byte, 0, cfg.PacketSize()),
		channels:      make([][]float32, channels),
	}
	for ch := 0; ch < channels; ch++ {
		a.channels[ch] = make([]float32, 0, preallocFrames)
	}
	return a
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

// startPseudoIO begins pseudo input/output on the active client UDP socket for
// streamID. It is a no-op when the client has no active UDP socket (for
// example manually constructed stream-handler test clients) or has no active
// instance endpoint to send to.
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
			return protoError(proto.ErrorCodeInvalidMessage, "client audio config: %v", err)
		}
	}
	remote, err := resolveRemoteEndpoint(endpoint)
	if err != nil {
		return protoError(proto.ErrorCodeUDPUnreachable, "%v", err)
	}

	c.pseudoMu.Lock()
	if c.pseudo != nil {
		c.pseudoMu.Unlock()
		return nil
	}
	a := newClientAudio(c, streamID, codec, audioCfg, conn, remote)
	c.pseudo = a
	c.pseudoLast = PseudoOutput{}
	c.signalPseudoLocked()
	c.pseudoMu.Unlock()

	go a.run()
	return nil
}

func (c *Client) stopPseudoIO() {
	if c == nil {
		return
	}
	c.pseudoMu.Lock()
	a := c.pseudo
	c.pseudo = nil
	c.pseudoMu.Unlock()
	if a == nil {
		return
	}
	a.stop()
	out := a.snapshot()
	c.pseudoMu.Lock()
	c.pseudoLast = out
	c.signalPseudoLocked()
	c.pseudoMu.Unlock()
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
	c.pseudoMu.Lock()
	a := c.pseudo
	if a != nil {
		c.pseudoMu.Unlock()
		return a.snapshot()
	}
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

func (a *clientAudio) run() {
	defer close(a.done)
	a.sendPseudoInput()
	a.receiveLoop()
}

func (a *clientAudio) sendPseudoInput() {
	if !matchesFixtureAudio(a.cfg) {
		return
	}
	for block := 0; block < fixture.Blocks; block++ {
		select {
		case <-a.stopCh:
			return
		default:
		}
		samples, err := fixture.InputBlock(block)
		if err != nil {
			a.recordSendError()
			continue
		}
		packet := audio.AudioPacket{
			StreamID:  a.streamID,
			Sequence:  uint32(block),
			SamplePos: uint64(block * int(a.cfg.FramesPerPacket)),
			Frames:    a.cfg.FramesPerPacket,
			Samples:   samples,
		}
		encoded, err := a.codec.AppendAudio(a.sendBuf[:0], packet)
		if err != nil {
			a.recordSendError()
			continue
		}
		a.sendBuf = encoded
		if _, err := a.conn.WriteToUDP(encoded, a.remote); err != nil {
			select {
			case <-a.stopCh:
				return
			default:
			}
			a.recordSendError()
			continue
		}
		a.mu.Lock()
		a.sent++
		a.mu.Unlock()
		a.client.signalPseudo()
	}
}

func (a *clientAudio) recordSendError() {
	a.mu.Lock()
	a.sendErrors++
	a.mu.Unlock()
	a.client.signalPseudo()
}

func (a *clientAudio) receiveLoop() {
	for {
		n, from, err := a.conn.ReadFromUDP(a.readBuf)
		if err != nil {
			return
		}
		select {
		case <-a.stopCh:
			return
		default:
		}
		if !a.remoteMatches(from) {
			a.recordDrop()
			continue
		}
		packet, err := a.codec.DecodeAudioInto(a.decodeSamples, a.readBuf[:n], a.streamID)
		if err != nil {
			a.recordDrop()
			continue
		}
		if err := a.appendPacket(packet); err != nil {
			a.recordDrop()
			continue
		}
		a.client.signalPseudo()
	}
}

func (a *clientAudio) remoteMatches(from *net.UDPAddr) bool {
	if from == nil || a.remote == nil {
		return false
	}
	if from.Port != a.remote.Port {
		return false
	}
	if a.remote.IP != nil && !a.remote.IP.Equal(from.IP) {
		return false
	}
	return true
}

func (a *clientAudio) appendPacket(packet audio.AudioPacket) error {
	frames := int(a.cfg.FramesPerPacket)
	channels := int(a.cfg.Channels)
	if packet.Frames != a.cfg.FramesPerPacket || len(packet.Samples) != channels*frames {
		return errors.New("unexpected packet shape")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if uint64(packet.Sequence) != a.received {
		return fmt.Errorf("out-of-order sequence %d, want %d", packet.Sequence, a.received)
	}
	if packet.SamplePos != uint64(a.frames) {
		return fmt.Errorf("out-of-order sample position %d, want %d", packet.SamplePos, a.frames)
	}
	for ch := 0; ch < channels; ch++ {
		start := ch * frames
		a.channels[ch] = append(a.channels[ch], packet.Samples[start:start+frames]...)
	}
	a.received++
	a.frames += frames
	return nil
}

func (a *clientAudio) recordDrop() {
	a.mu.Lock()
	a.dropped++
	a.mu.Unlock()
	a.client.signalPseudo()
}

func (a *clientAudio) snapshot() PseudoOutput {
	a.mu.Lock()
	defer a.mu.Unlock()
	channels := int(a.cfg.Channels)
	frames := a.frames
	samples := make([]float32, channels*frames)
	for ch := 0; ch < channels; ch++ {
		copy(samples[ch*frames:(ch+1)*frames], a.channels[ch][:frames])
	}
	return PseudoOutput{
		StreamID:        a.streamID,
		SampleRate:      a.cfg.SampleRate,
		Channels:        channels,
		FramesPerPacket: int(a.cfg.FramesPerPacket),
		Packets:         a.received,
		Frames:          frames,
		Samples:         samples,
		Sent:            a.sent,
		SendErrors:      a.sendErrors,
		Dropped:         a.dropped,
	}
}

func (a *clientAudio) stop() {
	if a == nil {
		return
	}
	a.stopOnce.Do(func() { close(a.stopCh) })
	a.client.closeUDP()
	<-a.done
}
