package audio

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"
)

func TestPWN306MIDIConfigAndMediaSelection(t *testing.T) {
	cfg := DefaultMIDIConfig()
	if cfg.Media != MediaMIDI || cfg.Channels != 0 || cfg.SendChannels != 0 || cfg.ReceiveChannels != 0 {
		t.Fatalf("DefaultMIDIConfig() = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultMIDIConfig invalid: %v", err)
	}
	if got := DefaultMIDICodec().Config(); got != cfg {
		t.Fatalf("DefaultMIDICodec().Config() = %+v, want %+v", got, cfg)
	}
	if _, err := NewCodec(cfg); err != nil {
		t.Fatalf("NewCodec(DefaultMIDIConfig): %v", err)
	}

	// A zero Media field keeps existing audio Config literals working.
	legacy := Config{
		SampleRate:      48000,
		Channels:        2,
		FramesPerPacket: 128,
		MaxPacketSize:   MaxPacketSize,
		Version:         PacketVersion,
		Magic:           Magic,
	}
	if err := legacy.Validate(); err != nil {
		t.Fatalf("legacy audio config without Media rejected: %v", err)
	}
	zeroMediaCodec, err := NewCodec(legacy)
	if err != nil {
		t.Fatalf("NewCodec(legacy): %v", err)
	}
	if _, err := zeroMediaCodec.EncodeMIDI(validMIDIPacket()); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("audio codec EncodeMIDI error = %v, want ErrInvalidConfig", err)
	}

	// MIDI configs ignore audio channel fields and do not apply the audio
	// payload MTU formula to FramesPerPacket.
	largeFrames := cfg
	largeFrames.FramesPerPacket = 1000
	if err := largeFrames.Validate(); err != nil {
		t.Fatalf("MIDI config with large frames rejected: %v", err)
	}
	invalidMedia := DefaultConfig()
	invalidMedia.Media = Media(3)
	if err := invalidMedia.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("invalid media Validate error = %v, want ErrInvalidConfig", err)
	}

	audioCodec := DefaultCodec()
	midiCodec := DefaultMIDICodec()
	packet := validMIDIPacket()
	encoded, err := midiCodec.EncodeMIDI(packet)
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	if _, err := audioCodec.EncodeMIDI(packet); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("audio codec EncodeMIDI error = %v, want ErrInvalidConfig", err)
	}
	if _, err := audioCodec.DecodeMIDI(encoded, packet.StreamID); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("audio codec DecodeMIDI error = %v, want ErrInvalidConfig", err)
	}
	if _, err := midiCodec.EncodeAudio(AudioPacket{StreamID: 1, Frames: 128}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("midi codec EncodeAudio error = %v, want ErrInvalidConfig", err)
	}
	if _, err := midiCodec.DecodeAudio(encoded, packet.StreamID); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("midi codec DecodeAudio error = %v, want ErrInvalidConfig", err)
	}

	var nilCodec *Codec
	if _, err := nilCodec.EncodeMIDI(packet); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil EncodeMIDI error = %v, want ErrInvalidConfig", err)
	}
	if _, err := nilCodec.DecodeMIDI(encoded, 1); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("nil DecodeMIDI error = %v, want ErrInvalidConfig", err)
	}
	zeroCodec := &Codec{}
	if _, err := zeroCodec.EncodeMIDI(packet); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero EncodeMIDI error = %v, want ErrInvalidConfig", err)
	}
	if _, err := zeroCodec.DecodeMIDI(encoded, 1); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero DecodeMIDI error = %v, want ErrInvalidConfig", err)
	}
	if _, err := midiCodec.DecodeMIDI(encoded, 0); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("zero stream DecodeMIDI error = %v, want ErrInvalidConfig", err)
	}
}

func validMIDIPacket() MIDIPacket {
	return MIDIPacket{
		Flags:     FlagDiscontinuity | FlagSilence,
		StreamID:  0x0102030405060708,
		Sequence:  0x11223344,
		SamplePos: 0x8877665544332211,
		Frames:    FramesPerPacket,
		Events: []MIDIEvent{
			{FrameOffset: 0, Data: []byte{0x90, 60, 100}},
			{FrameOffset: 5, Data: []byte{0xB0, 7, 64}},
			{FrameOffset: 127, Data: []byte{0xF0, 0x01, 0x02, 0x7F, 0xF7}},
		},
	}
}

func TestPWN306MIDIGoldenWireFormat(t *testing.T) {
	packet := MIDIPacket{
		Flags:     FlagDiscontinuity,
		StreamID:  1,
		Sequence:  2,
		SamplePos: 3,
		Frames:    FramesPerPacket,
		Events: []MIDIEvent{
			{FrameOffset: 1, Data: []byte{0x90, 0x3C, 0x64}},
			{FrameOffset: 127, Data: []byte{0xF0, 0x01, 0x02, 0xF7}},
		},
	}
	const wantHex = "" +
		"50574450" + // magic
		"01" + // version
		"02" + // media = midi
		"0100" + // flags = discontinuity
		"0100000000000000" + // streamId = 1
		"02000000" + // sequence = 2
		"8000" + // frames = 128
		"0f00" + // payloadLen = 15
		"0300000000000000" + // samplePos = 3
		"0100" + "0300" + "903c64" + // frameOffset 1, length 3, note on
		"7f00" + "0400" + "f00102f7" // frameOffset 127, length 4, SysEx

	encoded, err := EncodeMIDI(packet)
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	want, err := hex.DecodeString(wantHex)
	if err != nil {
		t.Fatalf("decode golden hex: %v", err)
	}
	if !bytes.Equal(encoded, want) {
		t.Fatalf("EncodeMIDI bytes differ from golden:\n got %x\nwant %x", encoded, want)
	}
	if len(encoded) != HeaderSize+15 {
		t.Fatalf("encoded length = %d, want %d", len(encoded), HeaderSize+15)
	}

	decoded, err := DecodeMIDI(encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDI: %v", err)
	}
	if decoded.Flags != packet.Flags || decoded.StreamID != packet.StreamID ||
		decoded.Sequence != packet.Sequence || decoded.SamplePos != packet.SamplePos ||
		decoded.Frames != packet.Frames {
		t.Fatalf("decoded header = %+v, want %+v", decoded, packet)
	}
	if len(decoded.Events) != len(packet.Events) {
		t.Fatalf("decoded events = %d, want %d", len(decoded.Events), len(packet.Events))
	}
	for i := range packet.Events {
		if decoded.Events[i].FrameOffset != packet.Events[i].FrameOffset ||
			!bytes.Equal(decoded.Events[i].Data, packet.Events[i].Data) {
			t.Fatalf("decoded event %d = %+v, want %+v", i, decoded.Events[i], packet.Events[i])
		}
	}

	reencoded, err := EncodeMIDI(decoded)
	if err != nil {
		t.Fatalf("EncodeMIDI(decoded): %v", err)
	}
	if !bytes.Equal(reencoded, encoded) {
		t.Fatalf("re-encoded MIDI packet differs")
	}
}

func TestPWN306MIDIRoundTripMinimalAndMaxPayload(t *testing.T) {
	minimal := MIDIPacket{
		StreamID: 7,
		Sequence: 8,
		Frames:   FramesPerPacket,
		Events:   []MIDIEvent{{FrameOffset: 127, Data: []byte{0xF8}}},
	}
	encoded, err := EncodeMIDI(minimal)
	if err != nil {
		t.Fatalf("EncodeMIDI(minimal): %v", err)
	}
	if len(encoded) != HeaderSize+MIDIEventHeaderSize+1 {
		t.Fatalf("minimal packet length = %d, want %d", len(encoded), HeaderSize+MIDIEventHeaderSize+1)
	}
	decoded, err := DecodeMIDI(encoded, minimal.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDI(minimal): %v", err)
	}
	if len(decoded.Events) != 1 || decoded.Events[0].FrameOffset != 127 ||
		!bytes.Equal(decoded.Events[0].Data, []byte{0xF8}) {
		t.Fatalf("decoded minimal events = %+v", decoded.Events)
	}

	maxDataLen := MaxPayloadSize - MIDIEventHeaderSize
	maxSysEx := make([]byte, maxDataLen)
	maxSysEx[0] = 0xF0
	maxSysEx[len(maxSysEx)-1] = 0xF7
	maxPacket := MIDIPacket{
		StreamID: 9,
		Sequence: 10,
		Frames:   FramesPerPacket,
		Events:   []MIDIEvent{{FrameOffset: 0, Data: maxSysEx}},
	}
	encoded, err = EncodeMIDI(maxPacket)
	if err != nil {
		t.Fatalf("EncodeMIDI(max SysEx): %v", err)
	}
	if len(encoded) != MaxPacketSize {
		t.Fatalf("max SysEx packet length = %d, want %d", len(encoded), MaxPacketSize)
	}
	decoded, err = DecodeMIDI(encoded, maxPacket.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDI(max SysEx): %v", err)
	}
	if len(decoded.Events) != 1 || !bytes.Equal(decoded.Events[0].Data, maxSysEx) {
		t.Fatalf("decoded max SysEx mismatch")
	}

	// One byte over the single-event payload limit is not fragmented.
	oversized := make([]byte, maxDataLen+1)
	oversized[0] = 0xF0
	oversized[len(oversized)-1] = 0xF7
	packet := maxPacket
	packet.Events = []MIDIEvent{{FrameOffset: 0, Data: oversized}}
	if _, err := EncodeMIDI(packet); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("EncodeMIDI(oversized SysEx) error = %v, want ErrInvalidPacket", err)
	}

	// Smaller custom MTU boundaries use the same per-event and total checks.
	smallCfg := DefaultMIDIConfig()
	smallCfg.MaxPacketSize = HeaderSize + 32
	smallCodec, err := NewCodec(smallCfg)
	if err != nil {
		t.Fatalf("NewCodec(small MIDI): %v", err)
	}
	smallMax := 32 - MIDIEventHeaderSize
	smallSysEx := make([]byte, smallMax)
	smallSysEx[0] = 0xF0
	smallSysEx[len(smallSysEx)-1] = 0xF7
	if _, err := smallCodec.EncodeMIDI(MIDIPacket{
		StreamID: 1, Frames: FramesPerPacket,
		Events: []MIDIEvent{{FrameOffset: 0, Data: smallSysEx}},
	}); err != nil {
		t.Fatalf("EncodeMIDI(small boundary): %v", err)
	}
	tooLarge := make([]byte, smallMax+1)
	tooLarge[0] = 0xF0
	tooLarge[len(tooLarge)-1] = 0xF7
	if _, err := smallCodec.EncodeMIDI(MIDIPacket{
		StreamID: 1, Frames: FramesPerPacket,
		Events: []MIDIEvent{{FrameOffset: 0, Data: tooLarge}},
	}); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("EncodeMIDI(small oversized) error = %v, want ErrInvalidPacket", err)
	}
	// Multiple valid events whose combined payload exceeds the limit fail too.
	event := []byte{0x90, 60, 100}
	if _, err := smallCodec.EncodeMIDI(MIDIPacket{
		StreamID: 1, Frames: FramesPerPacket,
		Events: []MIDIEvent{
			{FrameOffset: 0, Data: event},
			{FrameOffset: 1, Data: event},
			{FrameOffset: 2, Data: event},
			{FrameOffset: 3, Data: event},
			{FrameOffset: 4, Data: event},
		},
	}); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("EncodeMIDI(combined oversized) error = %v, want ErrInvalidPacket", err)
	}
}

func TestPWN306MIDIMessageValidation(t *testing.T) {
	valid := [][]byte{
		{0x80, 0, 0},
		{0x8F, 127, 0},
		{0x90, 60, 100},
		{0x9F, 0, 127},
		{0xA0, 1, 2},
		{0xAF, 127, 127},
		{0xB0, 7, 64},
		{0xBF, 0, 0},
		{0xC0, 0},
		{0xCF, 127},
		{0xD0, 0},
		{0xDF, 127},
		{0xE0, 0, 64},
		{0xEF, 127, 127},
		{0xF0, 0xF7},
		{0xF0, 0x7F, 0x00, 0xF7},
		{0xF1, 0},
		{0xF1, 127},
		{0xF2, 0, 0},
		{0xF2, 127, 127},
		{0xF3, 0},
		{0xF3, 127},
		{0xF6},
		{0xF8},
		{0xFE},
		{0xFF},
	}
	for _, data := range valid {
		packet := MIDIPacket{
			StreamID: 1,
			Frames:   FramesPerPacket,
			Events:   []MIDIEvent{{FrameOffset: 0, Data: data}},
		}
		encoded, err := EncodeMIDI(packet)
		if err != nil {
			t.Fatalf("EncodeMIDI(valid % x): %v", data, err)
		}
		decoded, err := DecodeMIDI(encoded, 1)
		if err != nil {
			t.Fatalf("DecodeMIDI(valid % x): %v", data, err)
		}
		if len(decoded.Events) != 1 || !bytes.Equal(decoded.Events[0].Data, data) {
			t.Fatalf("decoded valid % x = %+v", data, decoded.Events)
		}
	}

	invalid := []struct {
		name string
		data []byte
	}{
		{name: "empty", data: nil},
		{name: "data byte status", data: []byte{0x7F}},
		{name: "note too short", data: []byte{0x90, 60}},
		{name: "note too long", data: []byte{0x90, 60, 100, 0}},
		{name: "note data high bit", data: []byte{0x90, 60, 0x80}},
		{name: "program too short", data: []byte{0xC0}},
		{name: "program too long", data: []byte{0xC0, 5, 0}},
		{name: "program data high bit", data: []byte{0xC0, 0x80}},
		{name: "pitch bend too long", data: []byte{0xE0, 0, 0, 0}},
		{name: "f1 too short", data: []byte{0xF1}},
		{name: "f1 too long", data: []byte{0xF1, 0, 0}},
		{name: "f2 too short", data: []byte{0xF2, 1}},
		{name: "f2 too long", data: []byte{0xF2, 1, 2, 3}},
		{name: "f3 too long", data: []byte{0xF3, 1, 2}},
		{name: "undefined f4", data: []byte{0xF4}},
		{name: "undefined f5", data: []byte{0xF5}},
		{name: "f6 with data", data: []byte{0xF6, 0}},
		{name: "lone f7", data: []byte{0xF7}},
		{name: "realtime with data", data: []byte{0xF8, 0}},
		{name: "sysex single byte", data: []byte{0xF0}},
		{name: "sysex unterminated", data: []byte{0xF0, 0x01}},
		{name: "sysex interior status", data: []byte{0xF0, 0x01, 0x80, 0xF7}},
		{name: "sysex interior f7", data: []byte{0xF0, 0xF7, 0xF7}},
		{name: "sysex trailing after f7", data: []byte{0xF0, 0x01, 0xF7, 0x00}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			packet := MIDIPacket{
				StreamID: 1,
				Frames:   FramesPerPacket,
				Events:   []MIDIEvent{{FrameOffset: 0, Data: tc.data}},
			}
			prefix := []byte("pre")
			got, err := AppendMIDI(prefix, packet)
			if !errors.Is(err, ErrInvalidPacket) {
				t.Fatalf("AppendMIDI error = %v, want ErrInvalidPacket", err)
			}
			if !bytes.Equal(got, prefix) {
				t.Fatalf("AppendMIDI changed dst on error: %x", got)
			}
		})
	}
}

func TestPWN306EncodeMIDIErrors(t *testing.T) {
	valid := validMIDIPacket()
	cases := []struct {
		name   string
		packet func() MIDIPacket
		want   error
	}{
		{
			name: "unknown flags",
			packet: func() MIDIPacket {
				p := valid
				p.Flags = 4
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "zero stream",
			packet: func() MIDIPacket {
				p := valid
				p.StreamID = 0
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "zero frames",
			packet: func() MIDIPacket {
				p := valid
				p.Frames = 0
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "frames mismatch",
			packet: func() MIDIPacket {
				p := valid
				p.Frames = FramesPerPacket - 1
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "no events",
			packet: func() MIDIPacket {
				p := valid
				p.Events = nil
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "frame offset equals frames",
			packet: func() MIDIPacket {
				p := valid
				p.Events = []MIDIEvent{{FrameOffset: FramesPerPacket, Data: []byte{0x90, 60, 100}}}
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "empty event data",
			packet: func() MIDIPacket {
				p := valid
				p.Events = []MIDIEvent{{FrameOffset: 0, Data: []byte{}}}
				return p
			},
			want: ErrInvalidPacket,
		},
		{
			name: "invalid event data",
			packet: func() MIDIPacket {
				p := valid
				p.Events = []MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 0x80, 0}}}
				return p
			},
			want: ErrInvalidPacket,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			packet := tc.packet()
			encoded, err := EncodeMIDI(packet)
			if !errors.Is(err, tc.want) {
				t.Fatalf("EncodeMIDI error = %v, want %v", err, tc.want)
			}
			if encoded != nil {
				t.Fatalf("EncodeMIDI returned %d bytes on error", len(encoded))
			}
			prefix := []byte("pre")
			appended, err := AppendMIDI(prefix, packet)
			if !errors.Is(err, tc.want) {
				t.Fatalf("AppendMIDI error = %v, want %v", err, tc.want)
			}
			if !bytes.Equal(appended, prefix) {
				t.Fatalf("AppendMIDI changed dst on error: %x", appended)
			}
		})
	}
}

func midiWirePacket(t *testing.T, cfg Config, h Header, payload []byte) []byte {
	t.Helper()
	h.Media = MediaMIDI
	h.PayloadLen = uint16(len(payload))
	codec, err := NewCodec(cfg)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	header, err := codec.EncodeHeader(h)
	if err != nil {
		t.Fatalf("EncodeHeader: %v", err)
	}
	return append(header, payload...)
}

func TestPWN306DecodeMIDIInvalidPackets(t *testing.T) {
	valid := MIDIPacket{
		Flags:     FlagDiscontinuity,
		StreamID:  1,
		Sequence:  2,
		SamplePos: 3,
		Frames:    FramesPerPacket,
		Events: []MIDIEvent{
			{FrameOffset: 1, Data: []byte{0x90, 0x3C, 0x64}},
			{FrameOffset: 127, Data: []byte{0xF0, 0x01, 0x02, 0xF7}},
		},
	}
	golden, err := EncodeMIDI(valid)
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	clone := func() []byte { return append([]byte(nil), golden...) }
	mutate := func(fn func([]byte)) []byte {
		data := clone()
		fn(data)
		return data
	}
	setU16 := func(offset int, value uint16) []byte {
		return mutate(func(data []byte) { binary.LittleEndian.PutUint16(data[offset:offset+2], value) })
	}
	baseHeader := Header{
		Flags:     FlagDiscontinuity,
		StreamID:  1,
		Sequence:  2,
		Frames:    FramesPerPacket,
		SamplePos: 3,
	}
	wire := func(payload []byte) []byte {
		return midiWirePacket(t, DefaultMIDIConfig(), baseHeader, payload)
	}
	makePayload := func(parts ...[]byte) []byte {
		var out []byte
		for _, part := range parts {
			out = append(out, part...)
		}
		return out
	}
	eventHeader := func(frameOffset, length uint16) []byte {
		b := make([]byte, MIDIEventHeaderSize)
		binary.LittleEndian.PutUint16(b[0:2], frameOffset)
		binary.LittleEndian.PutUint16(b[2:4], length)
		return b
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
		{name: "audio media rejected by midi decoder", data: mutate(func(b []byte) { b[5] = byte(MediaAudio) }), want: ErrInvalidPacket},
		{name: "unknown media", data: mutate(func(b []byte) { b[5] = 3 }), want: ErrInvalidPacket},
		{name: "unknown flags", data: mutate(func(b []byte) { b[6] = 0x04 }), want: ErrInvalidPacket},
		{name: "zero stream", data: mutate(func(b []byte) {
			for i := 8; i < 16; i++ {
				b[i] = 0
			}
		}), want: ErrInvalidPacket},
		{name: "unknown stream", data: mutate(func(b []byte) { b[9] ^= 1 }), want: ErrUnknownStream},
		{name: "zero frames", data: setU16(20, 0), want: ErrInvalidPacket},
		{name: "short frames", data: setU16(20, FramesPerPacket-1), want: ErrInvalidPacket},
		{name: "long frames", data: setU16(20, FramesPerPacket+1), want: ErrInvalidPacket},
		{name: "payload length zero", data: setU16(22, 0), want: ErrInvalidPacket},
		{name: "payload length short header only", data: golden[:HeaderSize], want: ErrInvalidPacket},
		{name: "payload length exceeds max", data: setU16(22, uint16(MaxPayloadSize+1)), want: ErrInvalidPacket},
		{name: "payload length max mismatch", data: setU16(22, MaxPayloadSize), want: ErrInvalidPacket},
		{name: "payload length too small", data: setU16(22, 14), want: ErrInvalidPacket},
		{name: "payload length too large", data: setU16(22, 16), want: ErrInvalidPacket},
		{name: "truncated payload by one", data: golden[:len(golden)-1], want: ErrInvalidPacket},
		{name: "header only", data: golden[:HeaderSize], want: ErrInvalidPacket},
		{name: "trailing byte", data: append(clone(), 0), want: ErrInvalidPacket},
		{name: "oversized valid prefix", data: append(clone(), make([]byte, MaxPacketSize-len(golden)+1)...), want: ErrInvalidPacket},
		{name: "oversized invalid buffer", data: make([]byte, MaxPacketSize+1), want: ErrInvalidPacket},
		{name: "truncated event header", data: wire([]byte{1, 0}), want: ErrInvalidPacket},
		{name: "zero event length", data: wire(eventHeader(0, 0)), want: ErrInvalidPacket},
		{name: "truncated event data", data: wire(makePayload(eventHeader(0, 4), []byte{0x90, 0x3C, 0x64})), want: ErrInvalidPacket},
		{name: "frame offset equals frames", data: wire(makePayload(eventHeader(FramesPerPacket, 3), []byte{0x90, 0x3C, 0x64})), want: ErrInvalidPacket},
		{name: "frame offset exceeds frames", data: wire(makePayload(eventHeader(FramesPerPacket+1, 3), []byte{0x90, 0x3C, 0x64})), want: ErrInvalidPacket},
		{name: "invalid midi data", data: wire(makePayload(eventHeader(0, 3), []byte{0x90, 0x3C, 0x80})), want: ErrInvalidPacket},
		{name: "unterminated sysex", data: wire(makePayload(eventHeader(0, 2), []byte{0xF0, 0x01})), want: ErrInvalidPacket},
		{name: "truncated second event header", data: wire(makePayload(eventHeader(0, 3), []byte{0x90, 0x3C, 0x64}, []byte{1, 0})), want: ErrInvalidPacket},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			packet, err := DecodeMIDI(tc.data, valid.StreamID)
			if !errors.Is(err, tc.want) {
				t.Fatalf("DecodeMIDI error = %v, want %v", err, tc.want)
			}
			if packet.StreamID != 0 || packet.Sequence != 0 || packet.SamplePos != 0 ||
				packet.Frames != 0 || packet.Flags != 0 || packet.Events != nil {
				t.Fatalf("DecodeMIDI returned partial packet on error: %+v", packet)
			}
			events := make([]MIDIEvent, 4)
			events[0] = MIDIEvent{FrameOffset: 9, Data: []byte{0xAA, 0xBB, 0xCC, 0xDD}}
			packet, err = DecodeMIDIInto(events, tc.data, valid.StreamID)
			if !errors.Is(err, tc.want) {
				t.Fatalf("DecodeMIDIInto error = %v, want %v", err, tc.want)
			}
			if packet.Events != nil {
				t.Fatalf("DecodeMIDIInto returned partial events on error: %+v", packet.Events)
			}
			if events[0].FrameOffset != 9 || !bytes.Equal(events[0].Data, []byte{0xAA, 0xBB, 0xCC, 0xDD}) {
				t.Fatalf("DecodeMIDIInto changed dst on error: %+v", events[0])
			}
		})
	}
}

func TestPWN306DecodeMIDIIntoReusesBuffers(t *testing.T) {
	packet := validMIDIPacket()
	encoded, err := EncodeMIDI(packet)
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	dst := make([]MIDIEvent, len(packet.Events))
	first, err := DecodeMIDIInto(dst, encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDIInto(first): %v", err)
	}
	if &first.Events[0] != &dst[0] {
		t.Fatalf("DecodeMIDIInto did not reuse dst event backing array")
	}
	firstEventData := first.Events[0].Data
	firstSysExData := first.Events[2].Data
	if &first.Events[0].Data[0] != &firstEventData[0] || &first.Events[2].Data[0] != &firstSysExData[0] {
		t.Fatalf("unexpected initial event data storage")
	}

	second, err := DecodeMIDIInto(first.Events, encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDIInto(second): %v", err)
	}
	if &second.Events[0] != &first.Events[0] {
		t.Fatalf("DecodeMIDIInto did not reuse event slice on second decode")
	}
	if &second.Events[0].Data[0] != &firstEventData[0] {
		t.Fatalf("DecodeMIDIInto did not reuse note event data buffer")
	}
	if &second.Events[2].Data[0] != &firstSysExData[0] {
		t.Fatalf("DecodeMIDIInto did not reuse SysEx event data buffer")
	}

	// Decoded data is copied out of the source packet buffer.
	corrupted := append([]byte(nil), encoded...)
	third, err := DecodeMIDIInto(second.Events, corrupted, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDIInto(third): %v", err)
	}
	for i := range corrupted {
		corrupted[i] = 0
	}
	if !bytes.Equal(third.Events[0].Data, packet.Events[0].Data) ||
		!bytes.Equal(third.Events[2].Data, packet.Events[2].Data) {
		t.Fatalf("decoded event data aliases input packet buffer")
	}

	// A smaller destination is not reused and does not modify the caller's
	// slice.
	small := []MIDIEvent{{FrameOffset: 7, Data: []byte{0x80, 1, 2}}}
	smallCopy := small[0]
	allocated, err := DecodeMIDIInto(small, encoded, packet.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDIInto(allocate): %v", err)
	}
	if &allocated.Events[0] == &small[0] {
		t.Fatalf("DecodeMIDIInto unexpectedly reused insufficient event capacity")
	}
	if small[0].FrameOffset != smallCopy.FrameOffset || !bytes.Equal(small[0].Data, smallCopy.Data) {
		t.Fatalf("DecodeMIDIInto modified insufficient dst: %+v", small[0])
	}

	// A capacity with an existing Data slice reuses it independently of the
	// event slice allocation.
	oneEvent := MIDIPacket{
		StreamID: 1,
		Frames:   FramesPerPacket,
		Events:   []MIDIEvent{{FrameOffset: 2, Data: []byte{0x90, 1, 2}}},
	}
	smallEncoded, err := EncodeMIDI(oneEvent)
	if err != nil {
		t.Fatalf("EncodeMIDI(one): %v", err)
	}
	reuseData := make([]byte, 0, 8)
	reuseDst := []MIDIEvent{{Data: reuseData}}
	reused, err := DecodeMIDIInto(reuseDst, smallEncoded, oneEvent.StreamID)
	if err != nil {
		t.Fatalf("DecodeMIDIInto(data reuse): %v", err)
	}
	if &reused.Events[0] != &reuseDst[0] || cap(reused.Events[0].Data) != 8 {
		t.Fatalf("DecodeMIDIInto did not reuse existing data capacity: %+v", reused.Events[0])
	}
}

func TestPWN306AppendMIDIReusesBuffer(t *testing.T) {
	packet := validMIDIPacket()
	want, err := EncodeMIDI(packet)
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	dst := make([]byte, 3, 3+len(want)+8)
	copy(dst, "pre")
	got, err := AppendMIDI(dst, packet)
	if err != nil {
		t.Fatalf("AppendMIDI: %v", err)
	}
	if len(got) != 3+len(want) {
		t.Fatalf("AppendMIDI length = %d, want %d", len(got), 3+len(want))
	}
	if string(got[:3]) != "pre" || !bytes.Equal(got[3:], want) {
		t.Fatalf("AppendMIDI content mismatch")
	}
	if &got[0] != &dst[0] {
		t.Fatalf("AppendMIDI did not reuse dst backing array")
	}

	small := []byte("new")
	grown, err := AppendMIDI(small, packet)
	if err != nil {
		t.Fatalf("AppendMIDI(grow): %v", err)
	}
	if string(small) != "new" {
		t.Fatalf("AppendMIDI modified source prefix: %q", small)
	}
	if string(grown[:3]) != "new" || !bytes.Equal(grown[3:], want) {
		t.Fatalf("AppendMIDI(grow) content mismatch")
	}
	if &grown[0] == &small[0] {
		t.Fatalf("AppendMIDI(grow) unexpectedly reused insufficient capacity")
	}
}

func FuzzDecodeMIDI(f *testing.F) {
	encoded, err := EncodeMIDI(validMIDIPacket())
	if err != nil {
		f.Fatalf("EncodeMIDI: %v", err)
	}
	f.Add(encoded)
	f.Add([]byte{})
	badVersion := append([]byte(nil), encoded...)
	badVersion[4] = 2
	f.Add(badVersion)
	hugeLength := append([]byte(nil), encoded[:HeaderSize]...)
	binary.LittleEndian.PutUint16(hugeLength[22:24], 0xffff)
	f.Add(hugeLength)

	f.Fuzz(func(t *testing.T, data []byte) {
		packet, err := DecodeMIDI(data, 0x0102030405060708)
		if err != nil {
			if packet.StreamID != 0 || packet.Sequence != 0 || packet.SamplePos != 0 ||
				packet.Frames != 0 || packet.Flags != 0 || packet.Events != nil {
				t.Fatalf("DecodeMIDI returned partial packet on error: %+v", packet)
			}
			return
		}
		if len(packet.Events) == 0 {
			t.Fatalf("DecodeMIDI returned zero events")
		}
		for i, event := range packet.Events {
			if event.FrameOffset >= packet.Frames {
				t.Fatalf("event %d frameOffset = %d, frames = %d", i, event.FrameOffset, packet.Frames)
			}
			if len(event.Data) == 0 {
				t.Fatalf("event %d has empty data", i)
			}
		}
		reencoded, err := EncodeMIDI(packet)
		if err != nil {
			t.Fatalf("EncodeMIDI(decoded): %v", err)
		}
		if len(reencoded) != len(data) {
			t.Fatalf("re-encoded length = %d, want %d", len(reencoded), len(data))
		}
	})
}
