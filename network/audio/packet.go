// Package audio defines the UDP audio packet format and codec shared by the
// control client and plugin host processes.
//
// PWN-001 fixes the media=midi payload format and validation limits in
// docs/network/spec.md (section "任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様
// （PWN-001 で確定）"). This package currently implements the NET-003 audio
// codec only; PWN-306 adds the MIDI codec without changing the audio format.
package audio

import (
	"errors"
	"fmt"
	"math"
)

const (
	// PacketVersion is the default UDP audio packet format version.
	PacketVersion uint8 = 1

	// Magic is the default plugwith data-plane packet magic.
	Magic = "PWDP"

	// HeaderSize is the fixed packet header size in bytes. The 32-byte header
	// layout is part of the wire format.
	HeaderSize = 32

	// SampleRate is the default stream sample rate.
	SampleRate uint32 = 48000

	// Channels is the default stream channel count.
	Channels uint16 = 2

	// FramesPerPacket is the default number of frames in one audio packet.
	FramesPerPacket uint16 = 128

	// SampleBytes is the size of one little-endian float32 audio sample.
	SampleBytes = 4

	// PayloadSize is the default audio payload size in bytes.
	PayloadSize = int(FramesPerPacket) * int(Channels) * SampleBytes

	// PacketSize is the default UDP audio packet size in bytes.
	PacketSize = HeaderSize + PayloadSize

	// MaxPacketSize is the default maximum UDP payload accepted for one data
	// packet. It stays below the IPv6 minimum MTU after IP and UDP headers.
	MaxPacketSize = 1200

	// MaxPayloadSize is the default maximum payload carried by one data packet.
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
	// MediaMIDI is the MIDI media value. PWN-001 fixes the MIDI 1.0 event
	// payload format (u16 frameOffset, u16 length, data[length]); the current
	// audio codec still rejects MIDI until PWN-306 implements its codec.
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

// Config configures a Codec. The zero value is invalid; start from
// DefaultConfig and replace the parameters that differ. The 32-byte header
// layout and float32 planar sample encoding remain fixed wire format.
//
// Channels is the legacy symmetric channel count. For asymmetric audio
// streams, SendChannels and ReceiveChannels specify the encoded (send) and
// decoded (receive) channel counts independently. When either directional
// field is non-zero it takes precedence over Channels, and one direction may
// be zero (for example a generator with 0 inputs and 2 outputs). When both
// directional fields are zero, Channels is used for both directions.
type Config struct {
	SampleRate      uint32
	Channels        uint16
	SendChannels    uint16
	ReceiveChannels uint16
	FramesPerPacket uint16
	MaxPacketSize   int
	Version         uint8
	Magic           string
}

// DefaultConfig returns the default PoC configuration.
func DefaultConfig() Config {
	return Config{
		SampleRate:      SampleRate,
		Channels:        Channels,
		FramesPerPacket: FramesPerPacket,
		MaxPacketSize:   MaxPacketSize,
		Version:         PacketVersion,
		Magic:           Magic,
	}
}

func (c Config) directionalChannels() bool {
	return c.SendChannels != 0 || c.ReceiveChannels != 0
}

func (c Config) sendChannels() uint16 {
	if c.directionalChannels() {
		return c.SendChannels
	}
	return c.Channels
}

func (c Config) receiveChannels() uint16 {
	if c.directionalChannels() {
		return c.ReceiveChannels
	}
	return c.Channels
}

// SendChannelCount returns the resolved channel count used for encoded
// packets.
func (c Config) SendChannelCount() uint16 {
	return c.sendChannels()
}

// ReceiveChannelCount returns the resolved channel count expected for decoded
// packets.
func (c Config) ReceiveChannelCount() uint16 {
	return c.receiveChannels()
}

func (c Config) payloadSizeFor(channels uint16) int {
	return int(c.FramesPerPacket) * int(channels) * SampleBytes
}

// PayloadSize returns the fixed audio payload size implied by the send
// channels and frames per packet.
func (c Config) PayloadSize() int {
	return c.payloadSizeFor(c.sendChannels())
}

// SendPayloadSize returns the fixed payload size for encoded audio packets.
func (c Config) SendPayloadSize() int {
	return c.payloadSizeFor(c.sendChannels())
}

// ReceivePayloadSize returns the fixed payload size for decoded audio packets.
func (c Config) ReceivePayloadSize() int {
	return c.payloadSizeFor(c.receiveChannels())
}

// PacketSize returns the full packet size implied by the send channels and
// frames per packet.
func (c Config) PacketSize() int {
	return HeaderSize + c.PayloadSize()
}

// SendPacketSize returns the full encoded packet size for audio packets.
func (c Config) SendPacketSize() int {
	return HeaderSize + c.SendPayloadSize()
}

// ReceivePacketSize returns the full decoded packet size for audio packets.
func (c Config) ReceivePacketSize() int {
	return HeaderSize + c.ReceivePayloadSize()
}

// MaxPayloadSize returns the maximum payload allowed by MaxPacketSize.
func (c Config) MaxPayloadSize() int {
	return c.MaxPacketSize - HeaderSize
}

// Validate checks that the configured parameters describe a valid codec.
func (c Config) Validate() error {
	if c.SampleRate == 0 {
		return fmt.Errorf("%w: sample rate must be positive", ErrInvalidConfig)
	}
	sendChannels := c.sendChannels()
	receiveChannels := c.receiveChannels()
	if sendChannels == 0 && receiveChannels == 0 {
		return fmt.Errorf("%w: channels must be positive", ErrInvalidConfig)
	}
	if c.FramesPerPacket == 0 {
		return fmt.Errorf("%w: frames per packet must be positive", ErrInvalidConfig)
	}
	if c.Version == 0 {
		return fmt.Errorf("%w: version must be positive", ErrInvalidConfig)
	}
	if len(c.Magic) != 4 {
		return fmt.Errorf("%w: magic must be 4 bytes", ErrInvalidConfig)
	}
	if c.MaxPacketSize <= HeaderSize {
		return fmt.Errorf("%w: max packet size %d must exceed header size %d", ErrInvalidConfig, c.MaxPacketSize, HeaderSize)
	}
	if uint64(c.MaxPacketSize) > uint64(HeaderSize)+math.MaxUint16 {
		return fmt.Errorf("%w: max packet size %d exceeds payload length field capacity", ErrInvalidConfig, c.MaxPacketSize)
	}
	maxPayload := uint64(c.MaxPacketSize - HeaderSize)
	for _, channels := range []uint16{sendChannels, receiveChannels} {
		if channels == 0 {
			continue
		}
		payload := uint64(c.FramesPerPacket) * uint64(channels) * SampleBytes
		if payload > maxPayload {
			return fmt.Errorf("%w: payload %d exceeds %d bytes", ErrInvalidConfig, payload, maxPayload)
		}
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
