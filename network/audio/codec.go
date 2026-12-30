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

var (
	defaultCodec     = &Codec{config: DefaultConfig()}
	defaultMIDICodec = &Codec{config: DefaultMIDIConfig()}
)

// DefaultCodec returns the shared audio codec configured with the default PoC
// parameters. Callers that need other parameters construct a Codec with
// NewCodec.
func DefaultCodec() *Codec {
	return defaultCodec
}

// DefaultMIDICodec returns the shared MIDI codec configured with the default
// header parameters and MIDI media. Callers that need other frame or MTU
// limits construct a Codec from DefaultMIDIConfig with NewCodec.
func DefaultMIDICodec() *Codec {
	return defaultMIDICodec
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

func requireMedia(cfg Config, want Media) error {
	if got := cfg.resolvedMedia(); got != want {
		return fmt.Errorf("%w: codec media is %d, want %d", ErrInvalidConfig, got, want)
	}
	return nil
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
	if err := requireMedia(cfg, MediaAudio); err != nil {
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
	if err := requireMedia(cfg, MediaAudio); err != nil {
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

// EncodeMIDI encodes one MIDI packet. Each event is written as u16
// frameOffset, u16 length, and length bytes of raw MIDI 1.0 data in
// little-endian order. Events exceeding the packet MTU limit are rejected;
// SysEx messages are never fragmented.
func (c *Codec) EncodeMIDI(p MIDIPacket) ([]byte, error) {
	return c.AppendMIDI(nil, p)
}

// AppendMIDI appends one encoded MIDI packet to dst. dst is unchanged when
// validation fails.
func (c *Codec) AppendMIDI(dst []byte, p MIDIPacket) ([]byte, error) {
	cfg, err := c.validConfig()
	if err != nil {
		return dst, err
	}
	if err := requireMedia(cfg, MediaMIDI); err != nil {
		return dst, err
	}
	payloadLen, err := validateMIDIPacket(p, cfg)
	if err != nil {
		return dst, err
	}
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
		Media:      MediaMIDI,
		Flags:      p.Flags,
		StreamID:   p.StreamID,
		Sequence:   p.Sequence,
		Frames:     p.Frames,
		PayloadLen: uint16(payloadLen),
		SamplePos:  p.SamplePos,
	}
	putHeader(dst[start:start+HeaderSize], h, cfg)
	payload := dst[start+HeaderSize : start+total]
	pos := 0
	for _, event := range p.Events {
		binary.LittleEndian.PutUint16(payload[pos:pos+2], event.FrameOffset)
		binary.LittleEndian.PutUint16(payload[pos+2:pos+4], uint16(len(event.Data)))
		pos += MIDIEventHeaderSize
		copy(payload[pos:pos+len(event.Data)], event.Data)
		pos += len(event.Data)
	}
	return dst, nil
}

// DecodeMIDI decodes one MIDI packet for streamID. It returns newly allocated
// Events and event data slices.
func (c *Codec) DecodeMIDI(data []byte, streamID uint64) (MIDIPacket, error) {
	return c.DecodeMIDIInto(nil, data, streamID)
}

// DecodeMIDIInto decodes one MIDI packet for streamID into the caller-provided
// event buffer. When dst has enough capacity its backing array is reused for
// Events; existing Data slices with enough capacity are also reused for event
// data, otherwise bounded slices are allocated after all header, payload and
// MIDI message checks pass. No input or output buffer is modified on error.
func (c *Codec) DecodeMIDIInto(dst []MIDIEvent, data []byte, streamID uint64) (MIDIPacket, error) {
	cfg, err := c.validConfig()
	if err != nil {
		return MIDIPacket{}, err
	}
	if err := requireMedia(cfg, MediaMIDI); err != nil {
		return MIDIPacket{}, err
	}
	if streamID == 0 {
		return MIDIPacket{}, fmt.Errorf("%w: stream id must be non-zero", ErrInvalidConfig)
	}
	h, err := decodeHeader(data, cfg)
	if err != nil {
		return MIDIPacket{}, err
	}
	if h.Media != MediaMIDI {
		return MIDIPacket{}, invalidf("media %d is not midi", h.Media)
	}
	if h.StreamID != streamID {
		return MIDIPacket{}, fmt.Errorf("%w: got %d, want %d", ErrUnknownStream, h.StreamID, streamID)
	}
	if h.Frames != cfg.FramesPerPacket {
		return MIDIPacket{}, invalidf("frames %d does not match frames per packet %d", h.Frames, cfg.FramesPerPacket)
	}
	if h.PayloadLen == 0 {
		return MIDIPacket{}, invalidf("midi payload must contain at least one event")
	}
	wantLen := HeaderSize + int(h.PayloadLen)
	if len(data) < wantLen {
		return MIDIPacket{}, invalidf("truncated payload: got %d bytes, want %d", len(data), wantLen)
	}
	if len(data) > wantLen {
		return MIDIPacket{}, invalidf("trailing data: got %d bytes, want %d", len(data), wantLen)
	}
	payload := data[HeaderSize:wantLen]
	eventCount, err := validateMIDIPayload(payload, h.Frames)
	if err != nil {
		return MIDIPacket{}, err
	}
	var events []MIDIEvent
	if cap(dst) >= eventCount {
		events = dst[:eventCount]
	} else {
		events = make([]MIDIEvent, eventCount)
	}
	pos := 0
	for i := 0; i < eventCount; i++ {
		frameOffset := binary.LittleEndian.Uint16(payload[pos : pos+2])
		length := int(binary.LittleEndian.Uint16(payload[pos+2 : pos+4]))
		pos += MIDIEventHeaderSize
		eventData := payload[pos : pos+length]
		pos += length
		var copied []byte
		if cap(events[i].Data) >= length {
			copied = events[i].Data[:length]
		} else {
			copied = make([]byte, length)
		}
		copy(copied, eventData)
		events[i] = MIDIEvent{FrameOffset: frameOffset, Data: copied}
	}
	return MIDIPacket{
		Flags:     h.Flags,
		StreamID:  h.StreamID,
		Sequence:  h.Sequence,
		SamplePos: h.SamplePos,
		Frames:    h.Frames,
		Events:    events,
	}, nil
}

func validateMIDIPacket(p MIDIPacket, cfg Config) (int, error) {
	if p.Flags&^knownFlags != 0 {
		return 0, invalidf("unknown flags 0x%04x", uint16(p.Flags))
	}
	if p.StreamID == 0 {
		return 0, invalidf("stream id must be non-zero")
	}
	if p.Frames == 0 {
		return 0, invalidf("frames must be positive")
	}
	if p.Frames != cfg.FramesPerPacket {
		return 0, invalidf("frames %d does not match frames per packet %d", p.Frames, cfg.FramesPerPacket)
	}
	if len(p.Events) == 0 {
		return 0, invalidf("midi packet must contain at least one event")
	}
	maxPayload := cfg.MaxPayloadSize()
	total := 0
	for i, event := range p.Events {
		if event.FrameOffset >= p.Frames {
			return 0, invalidf("midi event %d frame offset %d is not less than frames %d", i, event.FrameOffset, p.Frames)
		}
		if len(event.Data) == 0 {
			return 0, invalidf("midi event %d data must not be empty", i)
		}
		if len(event.Data) > maxPayload-MIDIEventHeaderSize {
			return 0, invalidf("midi event %d data length %d exceeds packet payload limit %d", i, len(event.Data), maxPayload-MIDIEventHeaderSize)
		}
		if err := validateMIDIData(event.Data); err != nil {
			return 0, fmt.Errorf("midi event %d: %w", i, err)
		}
		eventSize := MIDIEventHeaderSize + len(event.Data)
		if total > maxPayload-eventSize {
			return 0, invalidf("midi payload exceeds %d bytes", maxPayload)
		}
		total += eventSize
	}
	return total, nil
}

func validateMIDIPayload(payload []byte, frames uint16) (int, error) {
	pos := 0
	count := 0
	for pos < len(payload) {
		if len(payload)-pos < MIDIEventHeaderSize {
			return 0, invalidf("truncated midi event header at payload offset %d", pos)
		}
		frameOffset := int(binary.LittleEndian.Uint16(payload[pos : pos+2]))
		length := int(binary.LittleEndian.Uint16(payload[pos+2 : pos+4]))
		pos += MIDIEventHeaderSize
		if length == 0 {
			return 0, invalidf("midi event %d length must be positive", count)
		}
		if frameOffset >= int(frames) {
			return 0, invalidf("midi event %d frame offset %d is not less than frames %d", count, frameOffset, frames)
		}
		if length > len(payload)-pos {
			return 0, invalidf("truncated midi event %d data: got %d bytes, want %d", count, len(payload)-pos, length)
		}
		if err := validateMIDIData(payload[pos : pos+length]); err != nil {
			return 0, fmt.Errorf("midi event %d: %w", count, err)
		}
		pos += length
		count++
	}
	if count == 0 {
		return 0, invalidf("midi payload must contain at least one event")
	}
	return count, nil
}

func validateMIDIData(data []byte) error {
	if len(data) == 0 {
		return invalidf("MIDI message data must not be empty")
	}
	status := data[0]
	if status < 0x80 {
		return invalidf("MIDI status byte 0x%02x is below 0x80", status)
	}
	if status == 0xF0 {
		if len(data) < 2 {
			return invalidf("SysEx message must be at least 2 bytes")
		}
		if data[len(data)-1] != 0xF7 {
			return invalidf("SysEx message must end with 0xF7")
		}
		for i := 1; i < len(data)-1; i++ {
			if data[i] >= 0x80 {
				return invalidf("SysEx data byte 0x%02x at index %d is not 7-bit", data[i], i)
			}
		}
		return nil
	}
	var want int
	switch {
	case status >= 0x80 && status <= 0xBF,
		status >= 0xE0 && status <= 0xEF,
		status == 0xF2:
		want = 3
	case status >= 0xC0 && status <= 0xDF,
		status == 0xF1,
		status == 0xF3:
		want = 2
	case status == 0xF6,
		status >= 0xF8 && status <= 0xFF:
		want = 1
	default:
		return invalidf("undefined MIDI status byte 0x%02x", status)
	}
	if len(data) != want {
		return invalidf("MIDI message with status 0x%02x has length %d, want %d", status, len(data), want)
	}
	for i := 1; i < len(data); i++ {
		if data[i] >= 0x80 {
			return invalidf("MIDI data byte 0x%02x at index %d is not 7-bit", data[i], i)
		}
	}
	return nil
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

// EncodeMIDI encodes one MIDI packet using DefaultMIDICodec.
func EncodeMIDI(p MIDIPacket) ([]byte, error) {
	return DefaultMIDICodec().EncodeMIDI(p)
}

// AppendMIDI appends one encoded MIDI packet using DefaultMIDICodec.
func AppendMIDI(dst []byte, p MIDIPacket) ([]byte, error) {
	return DefaultMIDICodec().AppendMIDI(dst, p)
}

// DecodeMIDI decodes one MIDI packet using DefaultMIDICodec.
func DecodeMIDI(data []byte, streamID uint64) (MIDIPacket, error) {
	return DefaultMIDICodec().DecodeMIDI(data, streamID)
}

// DecodeMIDIInto decodes one MIDI packet using DefaultMIDICodec.
func DecodeMIDIInto(dst []MIDIEvent, data []byte, streamID uint64) (MIDIPacket, error) {
	return DefaultMIDICodec().DecodeMIDIInto(dst, data, streamID)
}
