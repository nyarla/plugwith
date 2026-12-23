package audio

import (
	"encoding/binary"
	"fmt"
	"math"
)

// EncodeHeader serializes one fixed-size UDP packet header.
func EncodeHeader(h Header) ([]byte, error) {
	if err := h.Validate(); err != nil {
		return nil, err
	}
	dst := make([]byte, HeaderSize)
	putHeader(dst, h)
	return dst, nil
}

// DecodeHeader parses a packet header from the first HeaderSize bytes of data.
// Total packet length is validated by DecodeAudio.
func DecodeHeader(data []byte) (Header, error) {
	if len(data) < HeaderSize {
		return Header{}, invalidf("truncated header: got %d bytes, want at least %d", len(data), HeaderSize)
	}
	if string(data[:len(Magic)]) != Magic {
		return Header{}, invalidf("magic mismatch")
	}
	if data[4] != PacketVersion {
		return Header{}, fmt.Errorf("%w: got %d, want %d", ErrUnsupportedVersion, data[4], PacketVersion)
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
	if err := h.Validate(); err != nil {
		return Header{}, err
	}
	return h, nil
}

// EncodeAudio encodes one audio packet using format. The payload is float32
// planar little-endian data in channel-major order.
func EncodeAudio(p AudioPacket, format Format) ([]byte, error) {
	return AppendAudio(nil, p, format)
}

// AppendAudio appends one encoded audio packet to dst. dst is unchanged when
// validation fails.
func AppendAudio(dst []byte, p AudioPacket, format Format) ([]byte, error) {
	if err := format.Validate(); err != nil {
		return dst, err
	}
	if err := validateAudioPacket(p, format); err != nil {
		return dst, err
	}
	payloadLen := int(p.Frames) * int(format.Channels) * SampleBytes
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
	putHeader(dst[start:start+HeaderSize], h)
	payload := dst[start+HeaderSize : start+total]
	for i, sample := range p.Samples {
		offset := i * SampleBytes
		binary.LittleEndian.PutUint32(payload[offset:offset+SampleBytes], math.Float32bits(sample))
	}
	return dst, nil
}

// DecodeAudio decodes one audio packet for streamID using format. It returns
// a newly allocated Samples slice.
func DecodeAudio(data []byte, format Format, streamID uint64) (AudioPacket, error) {
	return DecodeAudioInto(nil, data, format, streamID)
}

// DecodeAudioInto decodes one audio packet for streamID using format. When
// dst has enough capacity its backing array is reused for Samples; otherwise
// a bounded slice is allocated after all header and length checks pass.
func DecodeAudioInto(dst []float32, data []byte, format Format, streamID uint64) (AudioPacket, error) {
	if err := format.Validate(); err != nil {
		return AudioPacket{}, err
	}
	if streamID == 0 {
		return AudioPacket{}, fmt.Errorf("%w: stream id must be non-zero", ErrInvalidConfig)
	}
	h, err := DecodeHeader(data)
	if err != nil {
		return AudioPacket{}, err
	}
	if h.Media != MediaAudio {
		return AudioPacket{}, invalidf("media %d is not audio", h.Media)
	}
	if h.StreamID != streamID {
		return AudioPacket{}, fmt.Errorf("%w: got %d, want %d", ErrUnknownStream, h.StreamID, streamID)
	}
	if h.Frames != format.FramesPerPacket {
		return AudioPacket{}, invalidf("frames %d does not match frames per packet %d", h.Frames, format.FramesPerPacket)
	}
	expectedPayload := int(h.Frames) * int(format.Channels) * SampleBytes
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
	sampleCount := int(h.Frames) * int(format.Channels)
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

func validateAudioPacket(p AudioPacket, format Format) error {
	if p.Flags&^knownFlags != 0 {
		return invalidf("unknown flags 0x%04x", uint16(p.Flags))
	}
	if p.StreamID == 0 {
		return invalidf("stream id must be non-zero")
	}
	if p.Frames == 0 {
		return invalidf("frames must be positive")
	}
	if p.Frames != format.FramesPerPacket {
		return invalidf("frames %d does not match frames per packet %d", p.Frames, format.FramesPerPacket)
	}
	wantSamples := int(format.Channels) * int(format.FramesPerPacket)
	if len(p.Samples) != wantSamples {
		return invalidf("samples length %d does not match %d channels x %d frames", len(p.Samples), format.Channels, format.FramesPerPacket)
	}
	return nil
}

func putHeader(dst []byte, h Header) {
	copy(dst[:len(Magic)], Magic)
	dst[4] = PacketVersion
	dst[5] = byte(h.Media)
	binary.LittleEndian.PutUint16(dst[6:8], uint16(h.Flags))
	binary.LittleEndian.PutUint64(dst[8:16], h.StreamID)
	binary.LittleEndian.PutUint32(dst[16:20], h.Sequence)
	binary.LittleEndian.PutUint16(dst[20:22], h.Frames)
	binary.LittleEndian.PutUint16(dst[22:24], h.PayloadLen)
	binary.LittleEndian.PutUint64(dst[24:32], h.SamplePos)
}
