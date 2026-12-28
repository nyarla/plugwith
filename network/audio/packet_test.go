package audio

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"testing"
)

const (
	goldenStreamID  uint64 = 0x0102030405060708
	goldenSequence  uint32 = 0x11223344
	goldenSamplePos uint64 = 0x8877665544332211

	goldenHeaderHex = "5057445001010100080706050403020144332211800000041122334455667788"

	goldenPacketHex = "" +
		"5057445001010100080706050403020144332211800000041122334455667788000000000000003f0000803f0000c03f" +
		"0000004000002040000040400000604000008040000090400000a0400000b0400000c0400000d0400000e0400000f040" +
		"000000410000084100001041000018410000204100002841000030410000384100004041000048410000504100005841" +
		"0000604100006841000070410000784100008041000084410000884100008c4100009041000094410000984100009c41" +
		"0000a0410000a4410000a8410000ac410000b0410000b4410000b8410000bc410000c0410000c4410000c8410000cc41" +
		"0000d0410000d4410000d8410000dc410000e0410000e4410000e8410000ec410000f0410000f4410000f8410000fc41" +
		"000000420000024200000442000006420000084200000a4200000c4200000e4200001042000012420000144200001642" +
		"0000184200001a4200001c4200001e42000020420000224200002442000026420000284200002a4200002c4200002e42" +
		"000030420000324200003442000036420000384200003a4200003c4200003e4200004042000042420000444200004642" +
		"0000484200004a4200004c4200004e42000050420000524200005442000056420000584200005a4200005c4200005e42" +
		"000060420000624200006442000066420000684200006a4200006c4200006e4200007042000072420000744200007642" +
		"0000784200007a4200007c4200007e42000080be0000a0bf000010c0000050c0000088c00000a8c00000c8c00000e8c0" +
		"000004c1000014c1000024c1000034c1000044c1000054c1000064c1000074c1000082c100008ac1000092c100009ac1" +
		"0000a2c10000aac10000b2c10000bac10000c2c10000cac10000d2c10000dac10000e2c10000eac10000f2c10000fac1" +
		"000001c2000005c2000009c200000dc2000011c2000015c2000019c200001dc2000021c2000025c2000029c200002dc2" +
		"000031c2000035c2000039c200003dc2000041c2000045c2000049c200004dc2000051c2000055c2000059c200005dc2" +
		"000061c2000065c2000069c200006dc2000071c2000075c2000079c200007dc2008080c2008082c2008084c2008086c2" +
		"008088c200808ac200808cc200808ec2008090c2008092c2008094c2008096c2008098c200809ac200809cc200809ec2" +
		"0080a0c20080a2c20080a4c20080a6c20080a8c20080aac20080acc20080aec20080b0c20080b2c20080b4c20080b6c2" +
		"0080b8c20080bac20080bcc20080bec20080c0c20080c2c20080c4c20080c6c20080c8c20080cac20080ccc20080cec2" +
		"0080d0c20080d2c20080d4c20080d6c20080d8c20080dac20080dcc20080dec20080e0c20080e2c20080e4c20080e6c2" +
		"0080e8c20080eac20080ecc20080eec20080f0c20080f2c20080f4c20080f6c20080f8c20080fac20080fcc20080fec2"
)

func mustHex(t *testing.T, value string) []byte {
	t.Helper()
	data, err := hex.DecodeString(value)
	if err != nil {
		t.Fatalf("decode hex: %v", err)
	}
	return data
}

func TestFixedParameters(t *testing.T) {
	if PacketVersion != 1 {
		t.Fatalf("PacketVersion = %d, want 1", PacketVersion)
	}
	if Magic != "PWDP" {
		t.Fatalf("Magic = %q, want PWDP", Magic)
	}
	if HeaderSize != 32 {
		t.Fatalf("HeaderSize = %d, want 32", HeaderSize)
	}
	if SampleRate != 48000 {
		t.Fatalf("SampleRate = %d, want 48000", SampleRate)
	}
	if Channels != 2 {
		t.Fatalf("Channels = %d, want 2", Channels)
	}
	if FramesPerPacket != 128 {
		t.Fatalf("FramesPerPacket = %d, want 128", FramesPerPacket)
	}
	if SampleBytes != 4 {
		t.Fatalf("SampleBytes = %d, want 4", SampleBytes)
	}
	if PayloadSize != 1024 {
		t.Fatalf("PayloadSize = %d, want 1024", PayloadSize)
	}
	if PacketSize != 1056 {
		t.Fatalf("PacketSize = %d, want 1056", PacketSize)
	}
	if MaxPacketSize != 1200 {
		t.Fatalf("MaxPacketSize = %d, want 1200", MaxPacketSize)
	}
	if MaxPayloadSize != 1168 {
		t.Fatalf("MaxPayloadSize = %d, want 1168", MaxPayloadSize)
	}
	if got, want := DefaultConfig(), (Config{
		Media:           MediaAudio,
		SampleRate:      48000,
		Channels:        2,
		FramesPerPacket: 128,
		MaxPacketSize:   1200,
		Version:         PacketVersion,
		Magic:           Magic,
	}); got != want {
		t.Fatalf("DefaultConfig() = %+v, want %+v", got, want)
	}
	cfg := DefaultConfig()
	if cfg.PayloadSize() != PayloadSize {
		t.Fatalf("PayloadSize() = %d, want %d", cfg.PayloadSize(), PayloadSize)
	}
	if cfg.PacketSize() != PacketSize {
		t.Fatalf("PacketSize() = %d, want %d", cfg.PacketSize(), PacketSize)
	}
	if cfg.MaxPayloadSize() != MaxPayloadSize {
		t.Fatalf("MaxPayloadSize() = %d, want %d", cfg.MaxPayloadSize(), MaxPayloadSize)
	}
	if got := DefaultCodec().Config(); got != cfg {
		t.Fatalf("DefaultCodec().Config() = %+v, want %+v", got, cfg)
	}
}

func TestGoldenHeader(t *testing.T) {
	data := mustHex(t, goldenHeaderHex)
	if len(data) != HeaderSize {
		t.Fatalf("golden header length = %d, want %d", len(data), HeaderSize)
	}
	want := Header{
		Media:      MediaAudio,
		Flags:      FlagDiscontinuity,
		StreamID:   goldenStreamID,
		Sequence:   goldenSequence,
		Frames:     FramesPerPacket,
		PayloadLen: uint16(PayloadSize),
		SamplePos:  goldenSamplePos,
	}

	header, err := DecodeHeader(data)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if header != want {
		t.Fatalf("DecodeHeader = %+v, want %+v", header, want)
	}

	encoded, err := EncodeHeader(want)
	if err != nil {
		t.Fatalf("EncodeHeader: %v", err)
	}
	if !bytes.Equal(encoded, data) {
		t.Fatalf("EncodeHeader bytes differ from golden:\n got %x\nwant %x", encoded, data)
	}

	fullHeader, err := DecodeHeader(mustHex(t, goldenPacketHex))
	if err != nil {
		t.Fatalf("DecodeHeader(full packet): %v", err)
	}
	if fullHeader != want {
		t.Fatalf("DecodeHeader(full packet) = %+v, want %+v", fullHeader, want)
	}
}

func TestGoldenAudioPacket(t *testing.T) {
	golden := mustHex(t, goldenPacketHex)
	if len(golden) != PacketSize {
		t.Fatalf("golden packet length = %d, want %d", len(golden), PacketSize)
	}
	packet, err := DecodeAudio(golden, goldenStreamID)
	if err != nil {
		t.Fatalf("DecodeAudio: %v", err)
	}
	if packet.Flags != FlagDiscontinuity {
		t.Fatalf("Flags = %d, want %d", packet.Flags, FlagDiscontinuity)
	}
	if packet.StreamID != goldenStreamID {
		t.Fatalf("StreamID = %#x, want %#x", packet.StreamID, goldenStreamID)
	}
	if packet.Sequence != goldenSequence {
		t.Fatalf("Sequence = %#x, want %#x", packet.Sequence, goldenSequence)
	}
	if packet.SamplePos != goldenSamplePos {
		t.Fatalf("SamplePos = %#x, want %#x", packet.SamplePos, goldenSamplePos)
	}
	if packet.Frames != FramesPerPacket {
		t.Fatalf("Frames = %d, want %d", packet.Frames, FramesPerPacket)
	}
	if len(packet.Samples) != int(Channels)*int(FramesPerPacket) {
		t.Fatalf("Samples length = %d, want %d", len(packet.Samples), int(Channels)*int(FramesPerPacket))
	}
	for frame := 0; frame < int(FramesPerPacket); frame++ {
		wantLeft := float32(frame) * 0.5
		wantRight := -float32(frame) - 0.25
		if got := packet.Samples[frame]; got != wantLeft {
			t.Fatalf("left sample %d = %v, want %v", frame, got, wantLeft)
		}
		if got := packet.Samples[int(FramesPerPacket)+frame]; got != wantRight {
			t.Fatalf("right sample %d = %v, want %v", frame, got, wantRight)
		}
	}

	encoded, err := EncodeAudio(packet)
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	if !bytes.Equal(encoded, golden) {
		t.Fatalf("EncodeAudio bytes differ from golden")
	}
}

func TestFlagsRoundTrip(t *testing.T) {
	samples := make([]float32, int(Channels)*int(FramesPerPacket))
	packet := AudioPacket{
		Flags:     FlagDiscontinuity | FlagSilence,
		StreamID:  7,
		Sequence:  9,
		SamplePos: 11,
		Frames:    FramesPerPacket,
		Samples:   samples,
	}
	encoded, err := EncodeAudio(packet)
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	if got := binary.LittleEndian.Uint16(encoded[6:8]); got != uint16(FlagDiscontinuity|FlagSilence) {
		t.Fatalf("flags bytes = %#x, want %#x", got, uint16(FlagDiscontinuity|FlagSilence))
	}
	decoded, err := DecodeAudio(encoded, 7)
	if err != nil {
		t.Fatalf("DecodeAudio: %v", err)
	}
	if decoded.Flags != packet.Flags {
		t.Fatalf("Flags = %#x, want %#x", decoded.Flags, packet.Flags)
	}
	for i, sample := range decoded.Samples {
		if sample != 0 {
			t.Fatalf("sample %d = %v, want 0", i, sample)
		}
	}
}

func TestFloatBitPatternsRoundTrip(t *testing.T) {
	patterns := []uint32{
		0x00000000, // +0
		0x80000000, // -0
		0x7f800000, // +Inf
		0xff800000, // -Inf
		0x7fc12345, // quiet NaN with payload
		0x7fa12345, // signaling NaN with payload
		0x00000001, // smallest subnormal
		0x7f7fffff, // max finite
	}
	samples := make([]float32, int(Channels)*int(FramesPerPacket))
	for i := range samples {
		samples[i] = math.Float32frombits(patterns[i%len(patterns)])
	}
	packet := AudioPacket{
		StreamID: 42,
		Frames:   FramesPerPacket,
		Samples:  samples,
	}
	encoded, err := EncodeAudio(packet)
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	decoded, err := DecodeAudio(encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeAudio: %v", err)
	}
	for i, sample := range decoded.Samples {
		wantBits := patterns[i%len(patterns)]
		if got := math.Float32bits(sample); got != wantBits {
			t.Fatalf("sample %d bits = %#08x, want %#08x", i, got, wantBits)
		}
	}
}

func TestHeaderValidation(t *testing.T) {
	codec := DefaultCodec()
	valid := Header{
		Media:      MediaAudio,
		StreamID:   1,
		Frames:     1,
		PayloadLen: 1,
	}
	if err := codec.ValidateHeader(valid); err != nil {
		t.Fatalf("valid header rejected: %v", err)
	}

	midi := valid
	midi.Media = MediaMIDI
	encodedMIDI, err := EncodeHeader(midi)
	if err != nil {
		t.Fatalf("EncodeHeader(midi): %v", err)
	}
	decodedMIDI, err := DecodeHeader(encodedMIDI)
	if err != nil {
		t.Fatalf("DecodeHeader(midi): %v", err)
	}
	if decodedMIDI != midi {
		t.Fatalf("decoded midi header = %+v, want %+v", decodedMIDI, midi)
	}

	maxPayload := valid
	maxPayload.PayloadLen = MaxPayloadSize
	if err := codec.ValidateHeader(maxPayload); err != nil {
		t.Fatalf("max payload header rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*Header)
	}{
		{name: "media zero", mutate: func(h *Header) { h.Media = 0 }},
		{name: "unknown media", mutate: func(h *Header) { h.Media = 3 }},
		{name: "unknown flags", mutate: func(h *Header) { h.Flags = 4 }},
		{name: "zero stream", mutate: func(h *Header) { h.StreamID = 0 }},
		{name: "zero frames", mutate: func(h *Header) { h.Frames = 0 }},
		{name: "payload too large", mutate: func(h *Header) { h.PayloadLen = MaxPayloadSize + 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := valid
			tc.mutate(&h)
			if err := codec.ValidateHeader(h); !errors.Is(err, ErrInvalidPacket) {
				t.Fatalf("ValidateHeader error = %v, want ErrInvalidPacket", err)
			}
			if _, err := codec.EncodeHeader(h); !errors.Is(err, ErrInvalidPacket) {
				t.Fatalf("EncodeHeader error = %v, want ErrInvalidPacket", err)
			}
		})
	}
}

func TestConfigValidation(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatalf("DefaultConfig invalid: %v", err)
	}
	if _, err := NewCodec(DefaultConfig()); err != nil {
		t.Fatalf("NewCodec(DefaultConfig): %v", err)
	}
	maxConfig := DefaultConfig()
	maxConfig.Channels = 2
	maxConfig.FramesPerPacket = 146
	if err := maxConfig.Validate(); err != nil {
		t.Fatalf("max packet config rejected: %v", err)
	}
	maxSingleChannel := DefaultConfig()
	maxSingleChannel.Channels = 1
	maxSingleChannel.FramesPerPacket = 292
	if err := maxSingleChannel.Validate(); err != nil {
		t.Fatalf("max single-channel config rejected: %v", err)
	}
	larger := DefaultConfig()
	larger.Channels = 2
	larger.FramesPerPacket = 200
	larger.MaxPacketSize = 2000
	if err := larger.Validate(); err != nil {
		t.Fatalf("larger configured packet rejected: %v", err)
	}
	invalid := func(mutate func(*Config)) Config {
		cfg := DefaultConfig()
		mutate(&cfg)
		return cfg
	}
	cases := []struct {
		name   string
		config Config
	}{
		{name: "zero sample rate", config: invalid(func(c *Config) { c.SampleRate = 0 })},
		{name: "zero channels", config: invalid(func(c *Config) { c.Channels = 0 })},
		{name: "zero frames", config: invalid(func(c *Config) { c.FramesPerPacket = 0 })},
		{name: "zero version", config: invalid(func(c *Config) { c.Version = 0 })},
		{name: "magic too short", config: invalid(func(c *Config) { c.Magic = "ABC" })},
		{name: "magic too long", config: invalid(func(c *Config) { c.Magic = "ABCDE" })},
		{name: "max packet equals header", config: invalid(func(c *Config) { c.MaxPacketSize = HeaderSize })},
		{name: "max packet below header", config: invalid(func(c *Config) { c.MaxPacketSize = HeaderSize - 1 })},
		{name: "payload too large", config: invalid(func(c *Config) { c.FramesPerPacket = 147 })},
		{name: "payload exceeds configured max", config: invalid(func(c *Config) { c.MaxPacketSize = 1055 })},
		{name: "max channels and frames", config: invalid(func(c *Config) {
			c.Channels = 65535
			c.FramesPerPacket = 65535
		})},
		{name: "max packet exceeds payload field", config: invalid(func(c *Config) {
			c.MaxPacketSize = HeaderSize + int(math.MaxUint16) + 1
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.config.Validate(); !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("Validate error = %v, want ErrInvalidConfig", err)
			}
			codec, err := NewCodec(tc.config)
			if !errors.Is(err, ErrInvalidConfig) || codec != nil {
				t.Fatalf("NewCodec = (%v, %v), want (nil, ErrInvalidConfig)", codec, err)
			}
		})
	}
}

func TestMaxPacketSizeBoundary(t *testing.T) {
	config := DefaultConfig()
	config.Channels = 2
	config.FramesPerPacket = 146
	codec, err := NewCodec(config)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	samples := make([]float32, int(config.Channels)*int(config.FramesPerPacket))
	for i := range samples {
		samples[i] = float32(i)
	}
	packet := AudioPacket{
		StreamID:  3,
		Sequence:  4,
		SamplePos: 5,
		Frames:    config.FramesPerPacket,
		Samples:   samples,
	}
	encoded, err := codec.EncodeAudio(packet)
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	if len(encoded) != MaxPacketSize {
		t.Fatalf("encoded length = %d, want %d", len(encoded), MaxPacketSize)
	}
	decoded, err := codec.DecodeAudio(encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeAudio: %v", err)
	}
	if len(decoded.Samples) != len(samples) {
		t.Fatalf("decoded samples = %d, want %d", len(decoded.Samples), len(samples))
	}
	for i := range samples {
		if decoded.Samples[i] != samples[i] {
			t.Fatalf("sample %d = %v, want %v", i, decoded.Samples[i], samples[i])
		}
	}
}

func TestCodecCustomConfig(t *testing.T) {
	config := Config{
		SampleRate:      44100,
		Channels:        1,
		FramesPerPacket: 4,
		MaxPacketSize:   48,
		Version:         7,
		Magic:           "TEST",
	}
	codec, err := NewCodec(config)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	if got := codec.Config(); got != config {
		t.Fatalf("Config() = %+v, want %+v", got, config)
	}
	if config.PayloadSize() != 16 || config.PacketSize() != 48 || config.MaxPayloadSize() != 16 {
		t.Fatalf("derived sizes = payload %d, packet %d, max payload %d", config.PayloadSize(), config.PacketSize(), config.MaxPayloadSize())
	}

	samples := []float32{1.25, -2.5, 3.75, -4}
	packet := AudioPacket{
		Flags:     FlagDiscontinuity,
		StreamID:  99,
		Sequence:  12,
		SamplePos: 42,
		Frames:    4,
		Samples:   samples,
	}
	encoded, err := codec.EncodeAudio(packet)
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	if len(encoded) != 48 {
		t.Fatalf("encoded length = %d, want 48", len(encoded))
	}
	if string(encoded[:4]) != "TEST" {
		t.Fatalf("magic = %q, want TEST", encoded[:4])
	}
	if encoded[4] != 7 {
		t.Fatalf("version = %d, want 7", encoded[4])
	}
	if got := binary.LittleEndian.Uint16(encoded[20:22]); got != 4 {
		t.Fatalf("frames = %d, want 4", got)
	}
	if got := binary.LittleEndian.Uint16(encoded[22:24]); got != 16 {
		t.Fatalf("payload length = %d, want 16", got)
	}

	decoded, err := codec.DecodeAudio(encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeAudio: %v", err)
	}
	if decoded.Flags != packet.Flags || decoded.StreamID != packet.StreamID ||
		decoded.Sequence != packet.Sequence || decoded.SamplePos != packet.SamplePos ||
		decoded.Frames != packet.Frames {
		t.Fatalf("decoded packet = %+v, want header from %+v", decoded, packet)
	}
	for i, want := range samples {
		if decoded.Samples[i] != want {
			t.Fatalf("sample %d = %v, want %v", i, decoded.Samples[i], want)
		}
	}

	if _, err := DefaultCodec().DecodeAudio(encoded, packet.StreamID); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("default codec error = %v, want ErrInvalidPacket for custom magic", err)
	}
	sameMagic := config
	sameMagic.Version = PacketVersion
	defaultVersion, err := NewCodec(sameMagic)
	if err != nil {
		t.Fatalf("NewCodec(sameMagic): %v", err)
	}
	if _, err := defaultVersion.DecodeAudio(encoded, packet.StreamID); !errors.Is(err, ErrUnsupportedVersion) {
		t.Fatalf("default version error = %v, want ErrUnsupportedVersion", err)
	}

	if err := codec.ValidateHeader(Header{
		Media:      MediaAudio,
		StreamID:   1,
		Frames:     4,
		PayloadLen: 16,
	}); err != nil {
		t.Fatalf("ValidateHeader(custom max): %v", err)
	}
	if err := codec.ValidateHeader(Header{
		Media:      MediaAudio,
		StreamID:   1,
		Frames:     4,
		PayloadLen: 17,
	}); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("ValidateHeader(over custom max) error = %v, want ErrInvalidPacket", err)
	}
	if _, err := codec.EncodeAudio(AudioPacket{StreamID: 1, Frames: 5, Samples: samples}); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("EncodeAudio(wrong frames) error = %v, want ErrInvalidPacket", err)
	}
}

func validAudioPacket() AudioPacket {
	return AudioPacket{
		StreamID: 1,
		Frames:   FramesPerPacket,
		Samples:  make([]float32, int(Channels)*int(FramesPerPacket)),
	}
}

func TestEncodeAudioErrors(t *testing.T) {
	cases := []struct {
		name   string
		packet func() AudioPacket
		want   error
	}{
		{
			name: "zero stream",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.StreamID = 0
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "unknown flags",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.Flags = 4
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "zero frames",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.Frames = 0
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "short frames",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.Frames = FramesPerPacket - 1
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "long frames",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.Frames = FramesPerPacket + 1
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "short samples",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.Samples = p.Samples[:len(p.Samples)-1]
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "long samples",
			packet: func() AudioPacket {
				p := validAudioPacket()
				p.Samples = append(p.Samples, 0)
				return p
			},
			want: ErrInvalidPacket,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			packet := tc.packet()
			encoded, err := EncodeAudio(packet)
			if !errors.Is(err, tc.want) {
				t.Fatalf("EncodeAudio error = %v, want %v", err, tc.want)
			}
			if encoded != nil {
				t.Fatalf("EncodeAudio returned %d bytes on error", len(encoded))
			}
			prefix := []byte("pre")
			appended, err := AppendAudio(prefix, packet)
			if !errors.Is(err, tc.want) {
				t.Fatalf("AppendAudio error = %v, want %v", err, tc.want)
			}
			if !bytes.Equal(appended, prefix) {
				t.Fatalf("AppendAudio changed dst on error: %x", appended)
			}
		})
	}
}

func TestCodecInvalidState(t *testing.T) {
	golden := mustHex(t, goldenPacketHex)
	var nilCodec *Codec
	if got := nilCodec.Config(); got != (Config{}) {
		t.Fatalf("nil Config() = %+v, want zero", got)
	}
	if err := nilCodec.ValidateHeader(Header{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil ValidateHeader error = %v, want ErrInvalidConfig", err)
	}
	if _, err := nilCodec.EncodeHeader(Header{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil EncodeHeader error = %v, want ErrInvalidConfig", err)
	}
	if _, err := nilCodec.DecodeHeader(golden); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil DecodeHeader error = %v, want ErrInvalidConfig", err)
	}
	if _, err := nilCodec.EncodeAudio(AudioPacket{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil EncodeAudio error = %v, want ErrInvalidConfig", err)
	}
	if _, err := nilCodec.DecodeAudio(golden, goldenStreamID); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil DecodeAudio error = %v, want ErrInvalidConfig", err)
	}

	zero := &Codec{}
	if _, err := zero.EncodeHeader(Header{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero EncodeHeader error = %v, want ErrInvalidConfig", err)
	}
	if _, err := zero.DecodeHeader(golden); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero DecodeHeader error = %v, want ErrInvalidConfig", err)
	}
	if _, err := zero.EncodeAudio(AudioPacket{}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero EncodeAudio error = %v, want ErrInvalidConfig", err)
	}
	if _, err := zero.DecodeAudio(golden, goldenStreamID); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero DecodeAudio error = %v, want ErrInvalidConfig", err)
	}

	packet, err := DefaultCodec().DecodeAudio(golden, 0)
	if !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero stream DecodeAudio error = %v, want ErrInvalidConfig", err)
	}
	if packet.StreamID != 0 || packet.Frames != 0 || packet.Samples != nil {
		t.Fatalf("DecodeAudio returned partial packet on error: %+v", packet)
	}
}

func TestAppendAudioReusesBuffer(t *testing.T) {
	golden := mustHex(t, goldenPacketHex)
	packet, err := DecodeAudio(golden, goldenStreamID)
	if err != nil {
		t.Fatalf("DecodeAudio: %v", err)
	}
	dst := make([]byte, 3, 3+PacketSize+8)
	copy(dst, "pre")
	got, err := AppendAudio(dst, packet)
	if err != nil {
		t.Fatalf("AppendAudio: %v", err)
	}
	if len(got) != 3+PacketSize {
		t.Fatalf("AppendAudio length = %d, want %d", len(got), 3+PacketSize)
	}
	if string(got[:3]) != "pre" {
		t.Fatalf("AppendAudio prefix = %q, want pre", got[:3])
	}
	if !bytes.Equal(got[3:], golden) {
		t.Fatalf("AppendAudio payload differs from golden")
	}
	if &got[0] != &dst[0] {
		t.Fatalf("AppendAudio did not reuse dst backing array")
	}

	small := make([]byte, 3, 3)
	copy(small, "new")
	grown, err := AppendAudio(small, packet)
	if err != nil {
		t.Fatalf("AppendAudio(grow): %v", err)
	}
	if string(small) != "new" {
		t.Fatalf("AppendAudio modified source prefix: %q", small)
	}
	if string(grown[:3]) != "new" || !bytes.Equal(grown[3:], golden) {
		t.Fatalf("AppendAudio(grow) content mismatch")
	}
	if &grown[0] == &small[0] {
		t.Fatalf("AppendAudio(grow) unexpectedly reused insufficient capacity")
	}
}

func TestDecodeAudioIntoReusesBuffer(t *testing.T) {
	golden := mustHex(t, goldenPacketHex)
	dst := make([]float32, 4, int(Channels)*int(FramesPerPacket))
	packet, err := DecodeAudioInto(dst, golden, goldenStreamID)
	if err != nil {
		t.Fatalf("DecodeAudioInto: %v", err)
	}
	if len(packet.Samples) != int(Channels)*int(FramesPerPacket) {
		t.Fatalf("Samples length = %d, want %d", len(packet.Samples), int(Channels)*int(FramesPerPacket))
	}
	if &packet.Samples[0] != &dst[0] {
		t.Fatalf("DecodeAudioInto did not reuse dst backing array")
	}

	before := append([]float32(nil), dst...)
	if _, err := DecodeAudioInto(dst, golden[:len(golden)-1], goldenStreamID); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("DecodeAudioInto truncated error = %v, want ErrInvalidPacket", err)
	}
	for i := range before {
		if dst[i] != before[i] {
			t.Fatalf("dst[%d] changed on decode error: got %v, want %v", i, dst[i], before[i])
		}
	}
	if cap(dst) < int(Channels)*int(FramesPerPacket) {
		t.Fatalf("dst cap = %d, want at least %d", cap(dst), int(Channels)*int(FramesPerPacket))
	}

	small := make([]float32, 2, 4)
	beforeSmall := append([]float32(nil), small...)
	allocated, err := DecodeAudioInto(small, golden, goldenStreamID)
	if err != nil {
		t.Fatalf("DecodeAudioInto(allocate): %v", err)
	}
	if len(allocated.Samples) != int(Channels)*int(FramesPerPacket) {
		t.Fatalf("allocated samples length = %d, want %d", len(allocated.Samples), int(Channels)*int(FramesPerPacket))
	}
	if &allocated.Samples[0] == &small[0] {
		t.Fatalf("DecodeAudioInto unexpectedly reused insufficient capacity")
	}
	for i := range beforeSmall {
		if small[i] != beforeSmall[i] {
			t.Fatalf("small dst[%d] changed on allocation: got %v, want %v", i, small[i], beforeSmall[i])
		}
	}
}

func TestDecodeAudioInvalidPackets(t *testing.T) {
	golden := mustHex(t, goldenPacketHex)
	clone := func() []byte {
		return append([]byte(nil), golden...)
	}
	mutate := func(fn func([]byte)) []byte {
		data := clone()
		fn(data)
		return data
	}
	setU16 := func(offset int, value uint16) []byte {
		return mutate(func(data []byte) {
			binary.LittleEndian.PutUint16(data[offset:offset+2], value)
		})
	}

	cases := []struct {
		name string
		data []byte
		want error
	}{
		{name: "empty", data: nil, want: ErrInvalidPacket},
		{name: "short header", data: golden[:HeaderSize-1], want: ErrInvalidPacket},
		{name: "bad magic", data: mutate(func(b []byte) { b[0] = 'X' }), want: ErrInvalidPacket},
		{name: "version zero", data: mutate(func(b []byte) { b[4] = 0 }), want: ErrUnsupportedVersion},
		{name: "version two", data: mutate(func(b []byte) { b[4] = 2 }), want: ErrUnsupportedVersion},
		{name: "midi media rejected by audio decoder", data: mutate(func(b []byte) { b[5] = byte(MediaMIDI) }), want: ErrInvalidPacket},
		{name: "unknown media", data: mutate(func(b []byte) { b[5] = 3 }), want: ErrInvalidPacket},
		{name: "unknown flags", data: mutate(func(b []byte) { b[6] = 0x04 }), want: ErrInvalidPacket},
		{name: "zero stream", data: mutate(func(b []byte) {
			for i := 8; i < 16; i++ {
				b[i] = 0
			}
		}), want: ErrInvalidPacket},
		{name: "unknown stream", data: mutate(func(b []byte) { b[8] ^= 1 }), want: ErrUnknownStream},
		{name: "zero frames", data: setU16(20, 0), want: ErrInvalidPacket},
		{name: "short frames", data: setU16(20, FramesPerPacket-1), want: ErrInvalidPacket},
		{name: "long frames", data: setU16(20, FramesPerPacket+1), want: ErrInvalidPacket},
		{name: "payload length zero", data: setU16(22, 0), want: ErrInvalidPacket},
		{name: "payload length short", data: setU16(22, uint16(PayloadSize-1)), want: ErrInvalidPacket},
		{name: "payload length long", data: setU16(22, uint16(PayloadSize+1)), want: ErrInvalidPacket},
		{name: "payload length exceeds max", data: setU16(22, 0xffff), want: ErrInvalidPacket},
		{name: "payload length max mismatch", data: setU16(22, MaxPayloadSize), want: ErrInvalidPacket},
		{name: "truncated payload by one", data: golden[:len(golden)-1], want: ErrInvalidPacket},
		{name: "header only", data: golden[:HeaderSize], want: ErrInvalidPacket},
		{name: "trailing byte", data: append(clone(), 0), want: ErrInvalidPacket},
		{name: "trailing payload", data: append(clone(), make([]byte, 17)...), want: ErrInvalidPacket},
		{name: "oversized valid prefix", data: append(clone(), make([]byte, MaxPacketSize-len(golden)+1)...), want: ErrInvalidPacket},
		{name: "oversized invalid buffer", data: make([]byte, MaxPacketSize+1), want: ErrInvalidPacket},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			packet, err := DecodeAudio(tc.data, goldenStreamID)
			if !errors.Is(err, tc.want) {
				t.Fatalf("DecodeAudio error = %v, want %v", err, tc.want)
			}
			if packet.StreamID != 0 || packet.Frames != 0 || packet.Samples != nil {
				t.Fatalf("DecodeAudio returned partial packet on error: %+v", packet)
			}
		})
	}
}

func FuzzDecodeAudio(f *testing.F) {
	golden, err := hex.DecodeString(goldenPacketHex)
	if err != nil {
		f.Fatalf("decode golden hex: %v", err)
	}
	f.Add(golden)
	f.Add([]byte{})
	badVersion := append([]byte(nil), golden...)
	badVersion[4] = 2
	f.Add(badVersion)
	hugeLength := append([]byte(nil), golden[:HeaderSize]...)
	binary.LittleEndian.PutUint16(hugeLength[22:24], 0xffff)
	f.Add(hugeLength)

	f.Fuzz(func(t *testing.T, data []byte) {
		packet, err := DecodeAudio(data, goldenStreamID)
		if err != nil {
			if packet.StreamID != 0 || packet.Frames != 0 || packet.Samples != nil {
				t.Fatalf("DecodeAudio returned partial packet on error: %+v", packet)
			}
			return
		}
		if len(packet.Samples) != int(Channels)*int(FramesPerPacket) {
			t.Fatalf("Samples length = %d, want %d", len(packet.Samples), int(Channels)*int(FramesPerPacket))
		}
		encoded, err := EncodeAudio(packet)
		if err != nil {
			t.Fatalf("EncodeAudio(decoded): %v", err)
		}
		if len(encoded) != len(data) {
			t.Fatalf("re-encoded length = %d, want %d", len(encoded), len(data))
		}
	})
}
