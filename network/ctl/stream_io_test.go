package ctl

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
)

func newTestStreamEngine(t *testing.T, in, out, frames uint16, inputCap, outputCap int, reorder time.Duration) (*Client, *audioStreamIO) {
	t.Helper()
	base := audio.DefaultConfig()
	cfg := streamAudioConfig(base, 48000, frames, in, out)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate stream config: %v", err)
	}
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	engine := newAudioStreamIO(audioStreamOptions{
		streamID:       7,
		codec:          codec,
		cfg:            cfg,
		mode:           streamModeGeneric,
		reorderTimeout: reorder,
		inputCapacity:  inputCap,
		outputCapacity: outputCap,
	})
	c := &Client{
		cfg:          config.DefaultCtlConfig(),
		audioConfig:  base,
		streamIO:     engine,
		pseudoNotify: make(chan struct{}, 1),
	}
	return c, engine
}

func TestPWN304StreamIOReadWriteOverflowUnderflowAndPacketValidation(t *testing.T) {
	c, engine := newTestStreamEngine(t, 1, 1, 4, 8, 8, 10*time.Millisecond)

	// Input ring overflow: capacity 8 frames, write 12 frames.
	input := make([]float32, 12)
	for i := range input {
		input[i] = float32(i + 1)
	}
	if n, err := c.WriteAudio(input); err != nil || n != 8 {
		t.Fatalf("WriteAudio = (%d, %v), want (8, nil)", n, err)
	}
	stats := c.AudioStreamStats()
	if stats.InputOverflowFrames != 4 || stats.WrittenFrames != 8 || stats.BufferedInputFrames != 8 {
		t.Fatalf("stats after write overflow = %+v", stats)
	}
	if n, err := c.WriteAudio([]float32{99, 100}); err != nil || n != 0 {
		t.Fatalf("WriteAudio full = (%d, %v), want (0, nil)", n, err)
	}
	stats = c.AudioStreamStats()
	if stats.InputOverflowFrames != 6 {
		t.Fatalf("input overflow after full write = %d, want 6", stats.InputOverflowFrames)
	}

	// Output ring underflow returns zero-filled frames.
	dst := make([]float32, 4)
	for i := range dst {
		dst[i] = 7
	}
	if n, err := c.ReadAudio(dst); err != nil || n != 0 {
		t.Fatalf("ReadAudio empty = (%d, %v), want (0, nil)", n, err)
	}
	for i, v := range dst {
		if v != 0 {
			t.Fatalf("underflow dst[%d] = %v, want 0", i, v)
		}
	}
	stats = c.AudioStreamStats()
	if stats.OutputUnderflowFrames != 4 {
		t.Fatalf("output underflow = %d, want 4", stats.OutputUnderflowFrames)
	}

	now := time.Unix(100, 0)
	packet := func(seq uint32, pos uint64, samples []float32) audio.AudioPacket {
		return audio.AudioPacket{
			StreamID:  engine.streamID,
			Sequence:  seq,
			SamplePos: pos,
			Frames:    4,
			Samples:   samples,
		}
	}
	// Accept seq0, then reject duplicate seq0.
	engine.processIncoming(packet(0, 0, []float32{1, 2, 3, 4}), now)
	engine.processIncoming(packet(0, 0, []float32{1, 2, 3, 4}), now)
	// Accept seq1 and seq2; seq2 overwrites the oldest 4 frames in the
	// 8-frame output ring.
	engine.processIncoming(packet(1, 4, []float32{5, 6, 7, 8}), now)
	engine.processIncoming(packet(2, 8, []float32{9, 10, 11, 12}), now)
	stats = c.AudioStreamStats()
	if stats.AcceptedPackets != 3 || stats.DuplicatePackets != 1 || stats.DroppedPackets != 1 ||
		stats.OutputOverflowFrames != 4 || stats.BufferedOutputFrames != 8 {
		t.Fatalf("stats after overflow packets = %+v", stats)
	}
	out := make([]float32, 8)
	if n, err := c.ReadAudio(out); err != nil || n != 8 {
		t.Fatalf("ReadAudio overflow = (%d, %v), want (8, nil)", n, err)
	}
	want := []float32{5, 6, 7, 8, 9, 10, 11, 12}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("overflow output[%d] = %v, want %v", i, out[i], want[i])
		}
	}

	// Stale, duplicate last accepted, and out-of-order packets are dropped.
	engine.processIncoming(packet(0, 0, []float32{1, 2, 3, 4}), now)
	engine.processIncoming(packet(2, 8, []float32{9, 10, 11, 12}), now)
	engine.processIncoming(packet(4, 16, []float32{13, 14, 15, 16}), now)
	engine.processIncoming(packet(4, 16, []float32{13, 14, 15, 16}), now.Add(5*time.Millisecond))
	stats = c.AudioStreamStats()
	if stats.StalePackets != 1 || stats.DuplicatePackets != 2 ||
		stats.OutOfOrderPackets != 2 || stats.DroppedPackets != 5 {
		t.Fatalf("stats after stale/dup/out-of-order = %+v", stats)
	}
	// After the reorder timeout the aligned gap (seq3) is filled with silence
	// and seq4 is accepted.
	engine.processIncoming(packet(4, 16, []float32{13, 14, 15, 16}), now.Add(15*time.Millisecond))
	stats = c.AudioStreamStats()
	if stats.AcceptedPackets != 4 || stats.LostPackets != 1 || stats.LostFrames != 4 ||
		stats.BufferedOutputFrames != 8 {
		t.Fatalf("stats after gap recovery = %+v", stats)
	}
	gapOut := make([]float32, 8)
	if n, err := c.ReadAudio(gapOut); err != nil || n != 8 {
		t.Fatalf("ReadAudio gap = (%d, %v), want (8, nil)", n, err)
	}
	wantGap := []float32{0, 0, 0, 0, 13, 14, 15, 16}
	for i := range wantGap {
		if gapOut[i] != wantGap[i] {
			t.Fatalf("gap output[%d] = %v, want %v", i, gapOut[i], wantGap[i])
		}
	}

	// Closed stream returns errors safely.
	engine.mu.Lock()
	engine.closed = true
	engine.mu.Unlock()
	if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteAudio closed = (%d, %v), want ErrStreamClosed", n, err)
	}
	if n, err := c.ReadAudio(make([]float32, 4)); !errors.Is(err, ErrStreamClosed) || n != 0 {
		t.Fatalf("ReadAudio closed = (%d, %v), want ErrStreamClosed", n, err)
	}
}

func TestPWN304StreamIOOneWayAndShapeErrors(t *testing.T) {
	// Output-only stream: writes are rejected, reads use output channels.
	outOnly, _ := newTestStreamEngine(t, 0, 2, 4, 4, 8, 0)
	if n, err := outOnly.WriteAudio(nil); !errors.Is(err, ErrAudioStreamNoInput) || n != 0 {
		t.Fatalf("output-only WriteAudio = (%d, %v), want ErrAudioStreamNoInput", n, err)
	}
	if n, err := outOnly.WriteAudioChannels(nil); !errors.Is(err, ErrAudioStreamNoInput) || n != 0 {
		t.Fatalf("output-only WriteAudioChannels = (%d, %v), want ErrAudioStreamNoInput", n, err)
	}
	if n, err := outOnly.ReadAudio([]float32{1, 2, 3}); !errors.Is(err, ErrInvalidAudioFrames) || n != 0 {
		t.Fatalf("ReadAudio bad shape = (%d, %v), want ErrInvalidAudioFrames", n, err)
	}
	if n, err := outOnly.ReadAudioChannels([][]float32{{1, 2}}); !errors.Is(err, ErrInvalidAudioFrames) || n != 0 {
		t.Fatalf("ReadAudioChannels bad shape = (%d, %v), want ErrInvalidAudioFrames", n, err)
	}
	// Valid empty/short read fills silence and reports underflow.
	dst := make([]float32, 8)
	if n, err := outOnly.ReadAudio(dst); err != nil || n != 0 {
		t.Fatalf("output-only ReadAudio = (%d, %v), want (0, nil)", n, err)
	}
	for i, v := range dst {
		if v != 0 {
			t.Fatalf("output-only silence[%d] = %v", i, v)
		}
	}

	// Input-only stream: reads are rejected, writes accept frames.
	inOnly, _ := newTestStreamEngine(t, 2, 0, 4, 8, 4, 0)
	if n, err := inOnly.ReadAudio(nil); !errors.Is(err, ErrAudioStreamNoOutput) || n != 0 {
		t.Fatalf("input-only ReadAudio = (%d, %v), want ErrAudioStreamNoOutput", n, err)
	}
	if n, err := inOnly.ReadAudioChannels(nil); !errors.Is(err, ErrAudioStreamNoOutput) || n != 0 {
		t.Fatalf("input-only ReadAudioChannels = (%d, %v), want ErrAudioStreamNoOutput", n, err)
	}
	if n, err := inOnly.WriteAudio([]float32{1, 2, 3}); !errors.Is(err, ErrInvalidAudioFrames) || n != 0 {
		t.Fatalf("WriteAudio bad shape = (%d, %v), want ErrInvalidAudioFrames", n, err)
	}
	if n, err := inOnly.WriteAudioChannels([][]float32{{1, 2}}); !errors.Is(err, ErrInvalidAudioFrames) || n != 0 {
		t.Fatalf("WriteAudioChannels bad shape = (%d, %v), want ErrInvalidAudioFrames", n, err)
	}
	// 2 channels x 3 frames fit in the 8-frame ring.
	if n, err := inOnly.WriteAudio([]float32{1, 2, 3, 4, 5, 6}); err != nil || n != 3 {
		t.Fatalf("WriteAudio = (%d, %v), want (3, nil)", n, err)
	}
	if stats := inOnly.AudioStreamStats(); stats.BufferedInputFrames != 3 || stats.WrittenFrames != 3 {
		t.Fatalf("input-only stats = %+v", stats)
	}

	// Nil client / never started returns safe errors.
	var nilClient *Client
	if n, err := nilClient.WriteAudio(nil); !errors.Is(err, ErrStreamNotActive) || n != 0 {
		t.Fatalf("nil WriteAudio = (%d, %v), want ErrStreamNotActive", n, err)
	}
	if n, err := nilClient.ReadAudio(nil); !errors.Is(err, ErrStreamNotActive) || n != 0 {
		t.Fatalf("nil ReadAudio = (%d, %v), want ErrStreamNotActive", n, err)
	}
	never := &Client{cfg: config.DefaultCtlConfig()}
	if _, err := never.WriteAudio([]float32{1}); !errors.Is(err, ErrStreamNotActive) {
		t.Fatalf("never started WriteAudio error = %v", err)
	}
	never.hasClosedAudio = true
	if _, err := never.WriteAudio([]float32{1}); !errors.Is(err, ErrStreamClosed) {
		t.Fatalf("closed WriteAudio error = %v", err)
	}
}

func TestPWN304ResolveStreamConfigValidation(t *testing.T) {
	c := &Client{
		cfg:         config.DefaultCtlConfig(),
		audioConfig: audio.DefaultConfig(),
	}
	valid := StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128}
	if _, perr := c.resolveStreamConfig(valid); perr != nil {
		t.Fatalf("valid config rejected: %v", perr)
	}
	tests := []struct {
		name string
		cfg  StreamConfig
		code proto.ErrorCode
	}{
		{name: "zero channels", cfg: StreamConfig{FramesPerPacket: 128}, code: proto.ErrorCodeInvalidMessage},
		{name: "zero frames", cfg: StreamConfig{AudioIn: 2, AudioOut: 2}, code: proto.ErrorCodeInvalidMessage},
		{name: "sample rate mismatch", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, SampleRate: 44100}, code: proto.ErrorCodeSampleRateMismatch},
		{name: "midi audio channels", cfg: StreamConfig{Media: proto.MediaMIDI, AudioIn: 1, FramesPerPacket: 128, SampleRate: 48000}, code: proto.ErrorCodeInvalidMessage},
		{name: "mtu", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 147}, code: proto.ErrorCodeInvalidMessage},
		{name: "small input ring", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, InputRingFrames: 64}, code: proto.ErrorCodeInvalidMessage},
		{name: "small output ring", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, OutputRingFrames: 64}, code: proto.ErrorCodeInvalidMessage},
		{name: "negative reorder", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, ReorderTimeout: -1}, code: proto.ErrorCodeInvalidMessage},
		{name: "bad send endpoint", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, SendEndpoint: &proto.UDPEndpoint{Host: "127.0.0.1"}}, code: proto.ErrorCodeInvalidMessage},
		{name: "bad receive endpoint", cfg: StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, ReceiveEndpoint: &proto.UDPEndpoint{Port: 1234}}, code: proto.ErrorCodeInvalidMessage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, perr := c.resolveStreamConfig(tt.cfg)
			if perr == nil || perr.Code != tt.code {
				t.Fatalf("resolveStreamConfig error = %v, want %s", perr, tt.code)
			}
		})
	}
}

func TestPWN402AudioSendSamplePosReportsNextBlock(t *testing.T) {
	receiver, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen receiver: %v", err)
	}
	defer receiver.Close()
	sender, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen sender: %v", err)
	}
	defer sender.Close()
	base := audio.DefaultConfig()
	base.SampleRate = 20
	base.FramesPerPacket = 4
	base.Channels = 1
	cfg := streamAudioConfig(base, base.SampleRate, base.FramesPerPacket, 1, 1)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	engine := newAudioStreamIO(audioStreamOptions{
		streamID:       7,
		codec:          codec,
		cfg:            cfg,
		conn:           sender,
		sendAddr:       receiver.LocalAddr().(*net.UDPAddr),
		mode:           streamModeGeneric,
		inputCapacity:  8,
		outputCapacity: 8,
	})
	c := &Client{streamIO: engine, audioConfig: base}
	engine.start()
	defer engine.stop()
	if err := receiver.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, audio.MaxPacketSize)
	n, _, err := receiver.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("ReadFromUDP: %v", err)
	}
	header, err := codec.DecodeHeader(buf[:n])
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	next, ok := c.AudioSendSamplePos()
	if !ok {
		t.Fatal("AudioSendSamplePos reported no active stream")
	}
	want := header.SamplePos + uint64(cfg.FramesPerPacket)
	if next != want {
		t.Fatalf("AudioSendSamplePos = %d, want next block %d (sent %d)", next, want, header.SamplePos)
	}
}

func TestPWN402MIDISendSamplePosReportsNextBlock(t *testing.T) {
	base := audio.DefaultConfig()
	base.SampleRate = 20
	base.FramesPerPacket = 4
	cfg := midiCodecConfig(base, base.SampleRate, base.FramesPerPacket)
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	engine := newMIDIStreamIO(midiStreamOptions{
		streamID:        7,
		codec:           codec,
		cfg:             cfg,
		reorderTimeout:  10 * time.Millisecond,
		inputCapacity:   4,
		outputCapacity:  4,
		reorderCapacity: 4,
	})
	c := &Client{midiIO: engine}
	next, ok := c.MIDISendSamplePos()
	if !ok || next != 0 {
		t.Fatalf("initial MIDISendSamplePos = (%d, %v), want (0, true)", next, ok)
	}
	engine.sendNextBlock()
	next, ok = c.MIDISendSamplePos()
	if !ok || next != uint64(cfg.FramesPerPacket) {
		t.Fatalf("MIDISendSamplePos after tick = (%d, %v), want (%d, true)",
			next, ok, cfg.FramesPerPacket)
	}
	engine.sendNextBlock()
	next, ok = c.MIDISendSamplePos()
	if !ok || next != 2*uint64(cfg.FramesPerPacket) {
		t.Fatalf("MIDISendSamplePos after second tick = (%d, %v), want (%d, true)",
			next, ok, 2*cfg.FramesPerPacket)
	}
}
