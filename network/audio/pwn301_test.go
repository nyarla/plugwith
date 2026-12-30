package audio

import (
	"errors"
	"testing"
)

func TestPWN301DirectionalConfigValidationAndSizes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.FramesPerPacket = 128
	cfg.Channels = 0
	cfg.SendChannels = 2
	cfg.ReceiveChannels = 1
	if err := cfg.Validate(); err != nil {
		t.Fatalf("directional config rejected: %v", err)
	}
	if cfg.SendChannelCount() != 2 || cfg.ReceiveChannelCount() != 1 {
		t.Fatalf("directional channel counts = %d/%d, want 2/1", cfg.SendChannelCount(), cfg.ReceiveChannelCount())
	}
	if cfg.SendPayloadSize() != 1024 || cfg.ReceivePayloadSize() != 512 {
		t.Fatalf("directional payload sizes = %d/%d, want 1024/512", cfg.SendPayloadSize(), cfg.ReceivePayloadSize())
	}
	if cfg.PayloadSize() != 1024 || cfg.PacketSize() != 1056 || cfg.SendPacketSize() != 1056 || cfg.ReceivePacketSize() != 544 {
		t.Fatalf("directional packet sizes = payload %d packet %d send %d recv %d",
			cfg.PayloadSize(), cfg.PacketSize(), cfg.SendPacketSize(), cfg.ReceivePacketSize())
	}

	for _, tc := range []struct {
		name             string
		send, receive    uint16
		frames           uint16
		wantErr, wantNil bool
	}{
		{name: "send only", send: 2, receive: 0, frames: 128},
		{name: "receive only", send: 0, receive: 2, frames: 128},
		{name: "both zero channels", send: 0, receive: 0, frames: 128, wantErr: true},
		{name: "send exceeds mtu", send: 3, receive: 2, frames: 146, wantErr: true},
		{name: "receive exceeds mtu", send: 2, receive: 3, frames: 146, wantErr: true},
		{name: "both boundaries", send: 2, receive: 2, frames: 146},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig()
			c.Channels = 0
			c.SendChannels = tc.send
			c.ReceiveChannels = tc.receive
			c.FramesPerPacket = tc.frames
			err := c.Validate()
			if tc.wantErr && !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Validate error = %v, want ErrInvalidConfig", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Validate error = %v, want nil", err)
			}
		})
	}
}

func TestPWN301AsymmetricAudioEncodeDecode(t *testing.T) {
	const (
		sampleRate = uint32(48000)
		frames     = uint16(4)
		streamID   = uint64(9)
	)
	maxPacket := HeaderSize + 2*int(frames)*SampleBytes
	codecCfg := Config{
		SampleRate:      sampleRate,
		SendChannels:    2,
		ReceiveChannels: 1,
		FramesPerPacket: frames,
		MaxPacketSize:   maxPacket,
		Version:         PacketVersion,
		Magic:           Magic,
	}
	codec, err := NewCodec(codecCfg)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	sendSamples := []float32{1, 2, 3, 4, -1, -2, -3, -4}
	encoded, err := codec.EncodeAudio(AudioPacket{
		Flags:     FlagDiscontinuity,
		StreamID:  streamID,
		Sequence:  3,
		SamplePos: 12,
		Frames:    frames,
		Samples:   sendSamples,
	})
	if err != nil {
		t.Fatalf("EncodeAudio(send 2ch): %v", err)
	}
	if len(encoded) != HeaderSize+2*int(frames)*SampleBytes {
		t.Fatalf("encoded length = %d, want %d", len(encoded), HeaderSize+2*int(frames)*SampleBytes)
	}
	// The same codec expects receive=1 channel, so the 2-channel packet is
	// rejected by payload length validation.
	if _, err := codec.DecodeAudio(encoded, streamID); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("DecodeAudio(2ch packet with receive=1) error = %v, want ErrInvalidPacket", err)
	}

	// A peer that sends 1 channel round-trips through this codec's receive
	// direction while preserving frame/sample metadata.
	inCfg := codecCfg
	inCfg.SendChannels = 1
	inCfg.ReceiveChannels = 0
	inCodec, err := NewCodec(inCfg)
	if err != nil {
		t.Fatalf("NewCodec(input): %v", err)
	}
	inSamples := []float32{0.5, -0.5, 1.5, -1.5}
	inPacket, err := inCodec.EncodeAudio(AudioPacket{
		Flags:     FlagSilence,
		StreamID:  streamID,
		Sequence:  4,
		SamplePos: 16,
		Frames:    frames,
		Samples:   inSamples,
	})
	if err != nil {
		t.Fatalf("EncodeAudio(send 1ch): %v", err)
	}
	decoded, err := codec.DecodeAudio(inPacket, streamID)
	if err != nil {
		t.Fatalf("DecodeAudio(receive 1ch): %v", err)
	}
	if decoded.Flags != FlagSilence || decoded.StreamID != streamID || decoded.Sequence != 4 ||
		decoded.SamplePos != 16 || decoded.Frames != frames {
		t.Fatalf("decoded header = %+v", decoded)
	}
	if len(decoded.Samples) != len(inSamples) {
		t.Fatalf("decoded samples = %d, want %d", len(decoded.Samples), len(inSamples))
	}
	for i := range inSamples {
		if decoded.Samples[i] != inSamples[i] {
			t.Fatalf("sample %d = %v, want %v", i, decoded.Samples[i], inSamples[i])
		}
	}

	// Zero-channel directions reject operations in that direction.
	sendOnlyCfg := codecCfg
	sendOnlyCfg.SendChannels = 2
	sendOnlyCfg.ReceiveChannels = 0
	sendOnly, err := NewCodec(sendOnlyCfg)
	if err != nil {
		t.Fatalf("NewCodec(send only): %v", err)
	}
	if _, err := sendOnly.DecodeAudio(inPacket, streamID); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("DecodeAudio with receive=0 error = %v, want ErrInvalidConfig", err)
	}
	receiveOnlyCfg := codecCfg
	receiveOnlyCfg.SendChannels = 0
	receiveOnlyCfg.ReceiveChannels = 1
	receiveOnly, err := NewCodec(receiveOnlyCfg)
	if err != nil {
		t.Fatalf("NewCodec(receive only): %v", err)
	}
	if _, err := receiveOnly.EncodeAudio(AudioPacket{
		StreamID: streamID, Frames: frames, Samples: inSamples,
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("EncodeAudio with send=0 error = %v, want ErrInvalidConfig", err)
	}

	// Payload length is validated against the receive direction's channel
	// count, not the send direction's.
	wrongLen := append([]byte(nil), inPacket...)
	wrongLen[22] = byte(2 * frames * SampleBytes)
	if _, err := codec.DecodeAudio(wrongLen, streamID); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("DecodeAudio(wrong receive payloadLen) error = %v, want ErrInvalidPacket", err)
	}
}
