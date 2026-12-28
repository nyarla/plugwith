package audio

import (
	"encoding/binary"
	"fmt"
	"math"
)

// Codec encodes and decodes UDP audio packets using a fixed Config.
type Codec struct {
	config Config
}

// NewCodec validates config and returns a Codec.
func NewCodec(config Config) (*Codec, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &Codec{config: config}, nil
}

var defaultCodec = &Codec{config: DefaultConfig()}

// DefaultCodec returns the shared codec configured with the default PoC
// parameters. Callers that need other parameters construct a Codec with
// NewCodec.
func DefaultCodec() *Codec {
	return defaultCodec
}

// Config returns a copy of the codec's configuration.
func (c *Codec) Config() Config {
	if c == nil {
		return Config{}
	}
	return c.config
}

func (c *Codec) validConfig() (Config, error) {
	if c == nil {
		return Config{}, fmt.Errorf("%w: codec is nil", ErrInvalidConfig)
	}
	if err := c.config.Validate(); err != nil {
		return Config{}, err
	}
	return c.config, nil
}

// ValidateHeader checks header fields against the codec's configured limits.
func (c *Codec) ValidateHeader(h Header) error {
	cfg, err := c.validConfig()
	if err != nil {
		return err
	}
	return validateHeader(h, cfg)
}

func validateHeader(h Header, cfg Config) error {
	if !h.Media.valid() {
		return invalidf("media %d is not audio or midi", h.Media)
	}
	if h.Flags&^knownFlags != 0 {
		return invalidf("unknown flags 0x%04x", uint16(h.Flags))
	}
	if h.StreamID == 0 {
		return invalidf("stream id must be non-zero")
	}
	if h.Frames == 0 {
		return invalidf("frames must be positive")
	}
	if int(h.PayloadLen) > cfg.MaxPayloadSize() {
		return invalidf("payload length %d exceeds %d bytes", h.PayloadLen, cfg.MaxPayloadSize())
	}
	return nil
}

// EncodeHeader serializes one fixed-size UDP packet header.
func (c *Codec) EncodeHeader(h Header) ([]byte, error) {
	cfg, err := c.validConfig()
	if err != nil {
		return nil, err
	}
	if err := validateHeader(h, cfg); err != nil {
		return nil, err
	}
	dst := make([]byte, HeaderSize)
	putHeader(dst, h, cfg)
	return dst, nil
}

// DecodeHeader parses a packet header from the first HeaderSize bytes of data.
// Total packet length is validated by DecodeAudio.
func (c *Codec) DecodeHeader(data []byte) (Header, error) {
	cfg, err := c.validConfig()
	if err != nil {
		return Header{}, err
	}
	return decodeHeader(data, cfg)
}

func decodeHeader(data []byte, cfg Config) (Header, error) {
	if len(data) < HeaderSize {
		return Header{}, invalidf("truncated header: got %d bytes, want at least %d", len(data), HeaderSize)
	}
	if string(data[:4]) != cfg.Magic {
		return Header{}, invalidf("magic mismatch")
	}
	if data[4] != cfg.Version {
		return Header{}, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedVersion, data[4], cfg.Version)
	}
	h := Header{
		Media:      Media(data[5]),
		Flags:      Flags(binary.LittleEndian.Uint16(data[6:8])),
		StreamID:   binary.LittleEndian.Uint64(data[8:16]),
		Sequence:   binary.LittleEndian.Uint32(data[16:20]),
		Frames:     binary.LittleEndian.Uint16(data[20:22]),
		PayloadLen: binary.LittleEndian.Uint16(data[22:24]),
		SamplePos:  binary.LittleEndian.Uint64(data[24:32]),
	}
	if err := validateHeader(h, cfg); err != nil {
		return Header{}, err
	}
	return h, nil
}

// EncodeAudio encodes one audio packet. The payload is float32 planar
// little-endian data in channel-major order.
func (c *Codec) EncodeAudio(p AudioPacket) ([]byte, error) {
	return c.AppendAudio(nil, p)
}

// AppendAudio appends one encoded audio packet to dst. dst is unchanged when
// validation fails.
func (c *Codec) AppendAudio(dst []byte, p AudioPacket) ([]byte, error) {
	cfg, err := c.validConfig()
	if err != nil {
		return dst, err
	}
	if err := validateAudioPacket(p, cfg); err != nil {
		return dst, err
	}
	payloadLen := cfg.SendPayloadSize()
	start := len(dst)
	total := HeaderSize + payloadLen
	if cap(dst)-start < total {
		grown := make([]byte, start+total)
		copy(grown, dst)
		dst = grown
	} else {
		dst = dst[:start+total]
	}
	h := Header{
		Media:      MediaAudio,
		Flags:      p.Flags,
		StreamID:   p.StreamID,
		Sequence:   p.Sequence,
		Frames:     p.Frames,
		PayloadLen: uint16(payloadLen),
		SamplePos:  p.SamplePos,
	}
	putHeader(dst[start:start+HeaderSize], h, cfg)
	payload := dst[start+HeaderSize : start+total]
	for i, sample := range p.Samples {
		offset := i * SampleBytes
		binary.LittleEndian.PutUint32(payload[offset:offset+SampleBytes], math.Float32bits(sample))
	}
	return dst, nil
}

// DecodeAudio decodes one audio packet for streamID. It returns a newly
// allocated Samples slice.
func (c *Codec) DecodeAudio(data []byte, streamID uint64) (AudioPacket, error) {
	return c.DecodeAudioInto(nil, data, streamID)
}

// DecodeAudioInto decodes one audio packet for streamID. When dst has enough
// capacity its backing array is reused for Samples; otherwise a bounded slice
// is allocated after all header and length checks pass.
func (c *Codec) DecodeAudioInto(dst []float32, data []byte, streamID uint64) (AudioPacket, error) {
	cfg, err := c.validConfig()
	if err != nil {
		return AudioPacket{}, err
	}
	if streamID == 0 {
		return AudioPacket{}, fmt.Errorf("%w: stream id must be non-zero", ErrInvalidConfig)
	}
	receiveChannels := cfg.receiveChannels()
	if receiveChannels == 0 {
		return AudioPacket{}, fmt.Errorf("%w: receive channels must be positive", ErrInvalidConfig)
	}
	h, err := decodeHeader(data, cfg)
	if err != nil {
		return AudioPacket{}, err
	}
	if h.Media != MediaAudio {
		return AudioPacket{}, invalidf("media %d is not audio", h.Media)
	}
	if h.StreamID != streamID {
		return AudioPacket{}, fmt.Errorf("%w: got %d, want %d", ErrUnknownStream, h.StreamID, streamID)
	}
	if h.Frames != cfg.FramesPerPacket {
		return AudioPacket{}, invalidf("frames %d does not match frames per packet %d", h.Frames, cfg.FramesPerPacket)
	}
	expectedPayload := cfg.ReceivePayloadSize()
	if int(h.PayloadLen) != expectedPayload {
		return AudioPacket{}, invalidf("payload length %d does not match expected %d", h.PayloadLen, expectedPayload)
	}
	wantLen := HeaderSize + expectedPayload
	if len(data) < wantLen {
		return AudioPacket{}, invalidf("truncated payload: got %d bytes, want %d", len(data), wantLen)
	}
	if len(data) > wantLen {
		return AudioPacket{}, invalidf("trailing data: got %d bytes, want %d", len(data), wantLen)
	}
	sampleCount := int(h.Frames) * int(receiveChannels)
	var samples []float32
	if cap(dst) >= sampleCount {
		samples = dst[:sampleCount]
	} else {
		samples = make([]float32, sampleCount)
	}
	payload := data[HeaderSize:wantLen]
	for i := range samples {
		offset := i * SampleBytes
		samples[i] = math.Float32frombits(binary.LittleEndian.Uint32(payload[offset : offset+SampleBytes]))
	}
	return AudioPacket{
		Flags:     h.Flags,
		StreamID:  h.StreamID,
		Sequence:  h.Sequence,
		SamplePos: h.SamplePos,
		Frames:    h.Frames,
		Samples:   samples,
	}, nil
}

func validateAudioPacket(p AudioPacket, cfg Config) error {
	sendChannels := cfg.sendChannels()
	if sendChannels == 0 {
		return fmt.Errorf("%w: send channels must be positive", ErrInvalidConfig)
	}
	if p.Flags&^knownFlags != 0 {
		return invalidf("unknown flags 0x%04x", uint16(p.Flags))
	}
	if p.StreamID == 0 {
		return invalidf("stream id must be non-zero")
	}
	if p.Frames == 0 {
		return invalidf("frames must be positive")
	}
	if p.Frames != cfg.FramesPerPacket {
		return invalidf("frames %d does not match frames per packet %d", p.Frames, cfg.FramesPerPacket)
	}
	wantSamples := int(sendChannels) * int(cfg.FramesPerPacket)
	if len(p.Samples) != wantSamples {
		return invalidf("samples length %d does not match %d channels x %d frames", len(p.Samples), sendChannels, cfg.FramesPerPacket)
	}
	return nil
}

func putHeader(dst []byte, h Header, cfg Config) {
	copy(dst[:4], cfg.Magic)
	dst[4] = cfg.Version
	dst[5] = byte(h.Media)
	binary.LittleEndian.PutUint16(dst[6:8], uint16(h.Flags))
	binary.LittleEndian.PutUint64(dst[8:16], h.StreamID)
	binary.LittleEndian.PutUint32(dst[16:20], h.Sequence)
	binary.LittleEndian.PutUint16(dst[20:22], h.Frames)
	binary.LittleEndian.PutUint16(dst[22:24], h.PayloadLen)
	binary.LittleEndian.PutUint64(dst[24:32], h.SamplePos)
}

// EncodeHeader serializes one header using DefaultCodec.
func EncodeHeader(h Header) ([]byte, error) {
	return DefaultCodec().EncodeHeader(h)
}

// DecodeHeader parses a header using DefaultCodec.
func DecodeHeader(data []byte) (Header, error) {
	return DefaultCodec().DecodeHeader(data)
}

// EncodeAudio encodes one audio packet using DefaultCodec.
func EncodeAudio(p AudioPacket) ([]byte, error) {
	return DefaultCodec().EncodeAudio(p)
}

// AppendAudio appends one encoded audio packet using DefaultCodec.
func AppendAudio(dst []byte, p AudioPacket) ([]byte, error) {
	return DefaultCodec().AppendAudio(dst, p)
}

// DecodeAudio decodes one audio packet using DefaultCodec.
func DecodeAudio(data []byte, streamID uint64) (AudioPacket, error) {
	return DefaultCodec().DecodeAudio(data, streamID)
}

// DecodeAudioInto decodes one audio packet using DefaultCodec.
func DecodeAudioInto(dst []float32, data []byte, streamID uint64) (AudioPacket, error) {
	return DefaultCodec().DecodeAudioInto(dst, data, streamID)
}
