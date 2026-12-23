// Package audio defines the UDP audio packet format and codec shared by the
// network client and worker processes.
package audio

import (
	"errors"
	"fmt"
)

const (
	// PacketVersion is the supported UDP audio packet format version.
	PacketVersion uint8 = 1

	// Magic identifies a plugwith data-plane packet.
	Magic = "PWDP"

	// HeaderSize is the fixed packet header size in bytes.
	HeaderSize = 32

	// SampleRate is the fixed PoC stream sample rate.
	SampleRate uint32 = 48000

	// Channels is the fixed PoC stream channel count.
	Channels uint16 = 2

	// FramesPerPacket is the fixed PoC number of frames in one audio packet.
	FramesPerPacket uint16 = 128

	// SampleBytes is the size of one little-endian float32 audio sample.
	SampleBytes = 4

	// PayloadSize is the fixed PoC audio payload size in bytes.
	PayloadSize = int(FramesPerPacket) * int(Channels) * SampleBytes

	// PacketSize is the fixed PoC UDP audio packet size in bytes.
	PacketSize = HeaderSize + PayloadSize

	// MaxPacketSize is the maximum UDP payload accepted for one data packet.
	// It stays below the IPv6 minimum MTU after IP and UDP headers.
	MaxPacketSize = 1200

	// MaxPayloadSize is the maximum payload carried by one data packet.
	MaxPayloadSize = MaxPacketSize - HeaderSize
)

var (
	// ErrInvalidConfig reports an invalid stream format or decoder config.
	ErrInvalidConfig = errors.New("audio: invalid config")
	// ErrInvalidPacket reports a malformed or truncated data packet.
	ErrInvalidPacket = errors.New("audio: invalid packet")
	// ErrUnsupportedVersion reports an unknown packet format version.
	ErrUnsupportedVersion = errors.New("audio: unsupported packet version")
	// ErrUnknownStream reports a packet for a stream the decoder does not serve.
	ErrUnknownStream = errors.New("audio: unknown stream")
)

// Media identifies the data carried by a packet.
type Media uint8

const (
	// MediaAudio is float32 planar audio.
	MediaAudio Media = 1
	// MediaMIDI is the reserved MIDI media value; the PoC audio codec does
	// not decode MIDI payloads.
	MediaMIDI Media = 2
)

func (m Media) valid() bool {
	return m == MediaAudio || m == MediaMIDI
}

// Flags carries per-packet data-plane markers.
type Flags uint16

const (
	// FlagDiscontinuity marks a break before this packet.
	FlagDiscontinuity Flags = 1 << 0
	// FlagSilence marks a packet representing silence.
	FlagSilence Flags = 1 << 1

	knownFlags = FlagDiscontinuity | FlagSilence
)

// Format is the stream configuration needed by the audio packet codec.
// SampleRate is not encoded on the wire; it is negotiated in stream.open.
type Format struct {
	SampleRate      uint32
	Channels        uint16
	FramesPerPacket uint16
}

// DefaultFormat returns the fixed PoC stream format.
func DefaultFormat() Format {
	return Format{
		SampleRate:      SampleRate,
		Channels:        Channels,
		FramesPerPacket: FramesPerPacket,
	}
}

// Validate checks that f is a positive stream format whose fixed-size packet
// fits in MaxPacketSize.
func (f Format) Validate() error {
	if f.SampleRate == 0 {
		return fmt.Errorf("%w: sample rate must be positive", ErrInvalidConfig)
	}
	if f.Channels == 0 {
		return fmt.Errorf("%w: channels must be positive", ErrInvalidConfig)
	}
	if f.FramesPerPacket == 0 {
		return fmt.Errorf("%w: frames per packet must be positive", ErrInvalidConfig)
	}
	payload := uint64(f.FramesPerPacket) * uint64(f.Channels) * SampleBytes
	if payload > MaxPayloadSize {
		return fmt.Errorf("%w: payload %d exceeds %d bytes", ErrInvalidConfig, payload, MaxPayloadSize)
	}
	return nil
}

// Header is the fixed 32-byte UDP packet header.
type Header struct {
	Media      Media
	Flags      Flags
	StreamID   uint64
	Sequence   uint32
	Frames     uint16
	PayloadLen uint16
	SamplePos  uint64
}

// Validate checks header fields independent of the audio stream format.
func (h Header) Validate() error {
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
	if int(h.PayloadLen) > MaxPayloadSize {
		return invalidf("payload length %d exceeds %d bytes", h.PayloadLen, MaxPayloadSize)
	}
	return nil
}

// AudioPacket is one decoded or to-be-encoded audio packet.
// Samples use planar channel-major layout: Samples[ch*Frames+frame].
type AudioPacket struct {
	Flags     Flags
	StreamID  uint64
	Sequence  uint32
	SamplePos uint64
	Frames    uint16
	Samples   []float32
}

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidPacket, fmt.Sprintf(format, args...))
}
