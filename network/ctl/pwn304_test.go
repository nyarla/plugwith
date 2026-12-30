package ctl_test

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
)

func pwn304PeerCodec(t *testing.T, sampleRate uint32, frames, sendChannels, receiveChannels uint16) *audio.Codec {
	t.Helper()
	cfg := audio.DefaultConfig()
	cfg.SampleRate = sampleRate
	cfg.FramesPerPacket = frames
	if sendChannels == receiveChannels {
		cfg.Channels = sendChannels
		cfg.SendChannels = 0
		cfg.ReceiveChannels = 0
	} else {
		cfg.Channels = 0
		cfg.SendChannels = sendChannels
		cfg.ReceiveChannels = receiveChannels
	}
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("peer codec for send=%d receive=%d: %v", sendChannels, receiveChannels, err)
	}
	return codec
}

func pwn304Setup(t *testing.T, ports proto.AudioPorts) (*ctl.Client, *fakeAgent, *net.UDPConn, *proto.UDPEndpoint) {
	t.Helper()
	_, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	agent.setPorts(ports)
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen peer UDP: %v", err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	endpoint := &proto.UDPEndpoint{
		Host: "127.0.0.1",
		Port: uint16(peer.LocalAddr().(*net.UDPAddr).Port),
	}
	agent.setEndpoint(endpoint)
	cfg := testCtlConfig(t, url)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{})
	if err != nil {
		t.Fatalf("ctl.Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.CreateSession(context.Background(), "pwn304"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP,
		Path:   testPluginPath,
	}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	return c, agent, peer, endpoint
}

func pwn304ClientAddr(t *testing.T, c *ctl.Client) *net.UDPAddr {
	t.Helper()
	endpoint := c.LocalEndpoint()
	if endpoint == nil {
		t.Fatal("client local UDP endpoint is nil")
	}
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(endpoint.Host, strconv.Itoa(int(endpoint.Port))))
	if err != nil {
		t.Fatalf("resolve client endpoint: %v", err)
	}
	return addr
}

func pwn304ReadLoop(peer *net.UDPConn, codec *audio.Codec, frames, channels uint16, streamID uint64) (<-chan audio.AudioPacket, <-chan error) {
	packets := make(chan audio.AudioPacket, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(packets)
		readBuf := make([]byte, audio.MaxPacketSize+16)
		decodeSamples := make([]float32, int(channels)*int(frames))
		for {
			n, _, err := peer.ReadFromUDP(readBuf)
			if err != nil {
				errs <- err
				return
			}
			packet, err := codec.DecodeAudioInto(decodeSamples, readBuf[:n], streamID)
			if err != nil {
				errs <- err
				return
			}
			packet.Samples = append([]float32(nil), packet.Samples...)
			select {
			case packets <- packet:
			default:
			}
		}
	}()
	return packets, errs
}

func pwn304WaitStats(t *testing.T, c *ctl.Client, what string, cond func(ctl.AudioStreamStats) bool) ctl.AudioStreamStats {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		stats := c.AudioStreamStats()
		if cond(stats) {
			return stats
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; stats=%+v", what, stats)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func pwn304SendPacket(t *testing.T, peer *net.UDPConn, dst *net.UDPAddr, codec *audio.Codec, packet audio.AudioPacket) {
	t.Helper()
	encoded, err := codec.EncodeAudio(packet)
	if err != nil {
		t.Fatalf("encode output packet seq=%d: %v", packet.Sequence, err)
	}
	if _, err := peer.WriteToUDP(encoded, dst); err != nil {
		t.Fatalf("write output packet seq=%d: %v", packet.Sequence, err)
	}
}

func pwn304OutputPacket(streamID uint64, frames uint16, seq uint32, base float32, channels int) audio.AudioPacket {
	samples := make([]float32, channels*int(frames))
	for ch := 0; ch < channels; ch++ {
		for i := 0; i < int(frames); i++ {
			value := base + float32(i)
			if ch%2 == 1 {
				value = -value
			}
			samples[ch*int(frames)+i] = value
		}
	}
	return audio.AudioPacket{
		StreamID:  streamID,
		Sequence:  seq,
		SamplePos: uint64(seq) * uint64(frames),
		Frames:    frames,
		Samples:   samples,
	}
}

func TestPWN304CtlAudioStreamAsymmetricWriteReadAndPacketValidation(t *testing.T) {
	const (
		frames     = uint16(16)
		sampleRate = uint32(48000)
	)
	c, agent, peer, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 1, AudioOut: 2})
	streamCfg := ctl.StreamConfig{
		AudioIn:          1,
		AudioOut:         2,
		FramesPerPacket:  frames,
		SampleRate:       sampleRate,
		InputRingFrames:  64,
		OutputRingFrames: 64,
		ReorderTimeout:   20 * time.Millisecond,
	}
	connInfo, err := c.CreateConnection(context.Background(), streamCfg)
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}
	if connInfo.StreamID == 0 || c.ActiveStreamID() != connInfo.StreamID {
		t.Fatalf("connection info = %+v, active stream = %d", connInfo, c.ActiveStreamID())
	}
	agent.mu.Lock()
	openPayload := agent.openPayload
	agent.mu.Unlock()
	if openPayload == nil || openPayload.Media != proto.MediaAudio ||
		openPayload.Channels != 0 ||
		openPayload.AudioIn == nil || *openPayload.AudioIn != 1 ||
		openPayload.AudioOut == nil || *openPayload.AudioOut != 2 ||
		openPayload.SampleRate != sampleRate || openPayload.FramesPerPacket != frames {
		t.Fatalf("agent stream.open payload = %+v", openPayload)
	}
	if openPayload.SendEndpoint == nil || openPayload.ReceiveEndpoint == nil {
		t.Fatalf("agent stream.open endpoints = %+v", openPayload)
	}

	codecIn := pwn304PeerCodec(t, sampleRate, frames, 0, 1)
	packets, readErrs := pwn304ReadLoop(peer, codecIn, frames, 1, connInfo.StreamID)

	input := make([]float32, 2*int(frames))
	for i := range input {
		input[i] = float32(i + 1)
	}
	if n, err := c.WriteAudio(input); err != nil || n != len(input) {
		t.Fatalf("WriteAudio = (%d, %v), want (%d, nil)", n, err, len(input))
	}

	var dataPackets []audio.AudioPacket
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for len(dataPackets) < 2 {
		select {
		case packet := <-packets:
			if packet.Frames != frames || packet.SamplePos != uint64(packet.Sequence)*uint64(frames) {
				t.Fatalf("input packet metadata = %+v", packet)
			}
			if packet.Flags&audio.FlagSilence != 0 {
				for i, sample := range packet.Samples {
					if sample != 0 {
						t.Fatalf("silent packet sample[%d] = %v, want 0", i, sample)
					}
				}
				continue
			}
			dataPackets = append(dataPackets, packet)
		case err := <-readErrs:
			t.Fatalf("read input packets: %v", err)
		case <-deadline.C:
			t.Fatalf("timed out waiting for data packets; got %d", len(dataPackets))
		}
	}
	if dataPackets[1].Sequence != dataPackets[0].Sequence+1 {
		t.Fatalf("data packet sequences = %d, %d, want consecutive",
			dataPackets[0].Sequence, dataPackets[1].Sequence)
	}
	for i, sample := range dataPackets[0].Samples {
		if sample != float32(i+1) {
			t.Fatalf("first data packet sample[%d] = %v, want %v", i, sample, float32(i+1))
		}
	}
	for i, sample := range dataPackets[1].Samples {
		want := float32(int(frames) + i + 1)
		if sample != want {
			t.Fatalf("second data packet sample[%d] = %v, want %v", i, sample, want)
		}
	}
	// After the two written packets are consumed, the sender must keep sending
	// silence packets with continuous sequence/sample positions.
	seenSilence := false
	for !seenSilence {
		select {
		case packet := <-packets:
			if packet.SamplePos != uint64(packet.Sequence)*uint64(frames) {
				t.Fatalf("post-data packet metadata = %+v", packet)
			}
			if packet.Sequence > dataPackets[1].Sequence {
				if packet.Flags&audio.FlagSilence == 0 {
					t.Fatalf("post-data packet flags = %+v, want silence", packet)
				}
				for i, sample := range packet.Samples {
					if sample != 0 {
						t.Fatalf("post-data silent sample[%d] = %v, want 0", i, sample)
					}
				}
				seenSilence = true
			}
		case err := <-readErrs:
			t.Fatalf("read input packets: %v", err)
		case <-deadline.C:
			t.Fatal("timed out waiting for silence packet")
		}
	}
	pwn304WaitStats(t, c, "input underflow", func(s ctl.AudioStreamStats) bool {
		return s.InputUnderflowPackets >= 1 && s.InputUnderflowFrames >= uint64(frames)
	})

	dst := pwn304ClientAddr(t, c)
	codecOut := pwn304PeerCodec(t, sampleRate, frames, 2, 0)
	output0 := pwn304OutputPacket(connInfo.StreamID, frames, 0, 100, 2)
	output1 := pwn304OutputPacket(connInfo.StreamID, frames, 1, 200, 2)
	pwn304SendPacket(t, peer, dst, codecOut, output0)
	pwn304SendPacket(t, peer, dst, codecOut, output1)
	pwn304WaitStats(t, c, "two output packets", func(s ctl.AudioStreamStats) bool {
		return s.AcceptedPackets >= 2 && s.BufferedOutputFrames == 2*int(frames)
	})

	// Read an arbitrary number of frames that does not align to packet
	// boundaries, splitting the two received packets across calls.
	read10 := make([]float32, 2*10)
	if n, err := c.ReadAudio(read10); err != nil || n != 10 {
		t.Fatalf("ReadAudio(10) = (%d, %v), want (10, nil)", n, err)
	}
	for i := 0; i < 10; i++ {
		if read10[i] != 100+float32(i) || read10[10+i] != -(100+float32(i)) {
			t.Fatalf("read10 mismatch at %d: (%v, %v)", i, read10[i], read10[10+i])
		}
	}
	read6 := make([]float32, 2*6)
	if n, err := c.ReadAudio(read6); err != nil || n != 6 {
		t.Fatalf("ReadAudio(6) = (%d, %v), want (6, nil)", n, err)
	}
	for i := 0; i < 6; i++ {
		want := 110 + float32(i)
		if read6[i] != want || read6[6+i] != -want {
			t.Fatalf("read6 mismatch at %d: (%v, %v), want (+, %v)", i, read6[i], read6[6+i], want)
		}
	}
	read16 := make([]float32, 2*int(frames))
	if n, err := c.ReadAudio(read16); err != nil || n != int(frames) {
		t.Fatalf("ReadAudio(16) = (%d, %v), want (%d, nil)", n, err, frames)
	}
	for i := 0; i < int(frames); i++ {
		want := 200 + float32(i)
		if read16[i] != want || read16[int(frames)+i] != -want {
			t.Fatalf("read16 mismatch at %d: (%v, %v), want (+, %v)",
				i, read16[i], read16[int(frames)+i], want)
		}
	}
	emptyRead := make([]float32, 2*8)
	for i := range emptyRead {
		emptyRead[i] = 9
	}
	if n, err := c.ReadAudio(emptyRead); err != nil || n != 0 {
		t.Fatalf("ReadAudio(empty) = (%d, %v), want (0, nil)", n, err)
	}
	for i, sample := range emptyRead {
		if sample != 0 {
			t.Fatalf("empty read sample[%d] = %v, want 0", i, sample)
		}
	}

	// Packet validation: duplicate, stale, out-of-order, then aligned missing
	// packet recovery after ReorderTimeout.
	pwn304SendPacket(t, peer, dst, codecOut, output1)
	pwn304WaitStats(t, c, "duplicate packet", func(s ctl.AudioStreamStats) bool {
		return s.DuplicatePackets >= 1
	})
	pwn304SendPacket(t, peer, dst, codecOut, output0)
	pwn304WaitStats(t, c, "stale packet", func(s ctl.AudioStreamStats) bool {
		return s.StalePackets >= 1
	})
	future := pwn304OutputPacket(connInfo.StreamID, frames, 3, 300, 2)
	pwn304SendPacket(t, peer, dst, codecOut, future)
	pwn304WaitStats(t, c, "out-of-order packet", func(s ctl.AudioStreamStats) bool {
		return s.OutOfOrderPackets >= 1
	})
	time.Sleep(25 * time.Millisecond)
	pwn304SendPacket(t, peer, dst, codecOut, future)
	stats := pwn304WaitStats(t, c, "missing packet recovery", func(s ctl.AudioStreamStats) bool {
		return s.AcceptedPackets >= 3 && s.LostPackets >= 1 && s.BufferedOutputFrames == 2*int(frames)
	})
	if stats.LostFrames != uint64(frames) {
		t.Fatalf("lost frames = %d, want %d", stats.LostFrames, frames)
	}
	recovered := make([]float32, 2*2*int(frames))
	if n, err := c.ReadAudio(recovered); err != nil || n != 2*int(frames) {
		t.Fatalf("ReadAudio(recovered) = (%d, %v), want (%d, nil)", n, err, 2*int(frames))
	}
	stride := 2 * int(frames)
	for i := 0; i < int(frames); i++ {
		if recovered[i] != 0 || recovered[stride+i] != 0 {
			t.Fatalf("gap silence at %d = (%v, %v), want 0", i, recovered[i], recovered[stride+i])
		}
	}
	for i := 0; i < int(frames); i++ {
		want := 300 + float32(i)
		if recovered[int(frames)+i] != want || recovered[stride+int(frames)+i] != -want {
			t.Fatalf("recovered sample at %d = (%v, %v), want +%v",
				i, recovered[int(frames)+i], recovered[stride+int(frames)+i], want)
		}
	}

	if n, err := c.ReadAudio([]float32{1, 2, 3}); !errors.Is(err, ctl.ErrInvalidAudioFrames) || n != 0 {
		t.Fatalf("ReadAudio bad shape = (%d, %v), want ErrInvalidAudioFrames", n, err)
	}
	if n, err := c.WriteAudioChannels([][]float32{{1}, {2}}); !errors.Is(err, ctl.ErrInvalidAudioFrames) || n != 0 {
		t.Fatalf("WriteAudioChannels bad shape = (%d, %v), want ErrInvalidAudioFrames", n, err)
	}

	if _, err := c.RemoveConnection(context.Background()); err != nil {
		t.Fatalf("RemoveConnection: %v", err)
	}
	if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteAudio after stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	if n, err := c.ReadAudio(make([]float32, 2*4)); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("ReadAudio after stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	stoppedStats := c.AudioStreamStats()
	if stoppedStats.AcceptedPackets < 3 || stoppedStats.DuplicatePackets < 1 ||
		stoppedStats.StalePackets < 1 || stoppedStats.OutOfOrderPackets < 1 ||
		stoppedStats.LostPackets < 1 || stoppedStats.DroppedPackets < 3 {
		t.Fatalf("final stats = %+v", stoppedStats)
	}
	udpCfg := c.Config().UDP
	probe, err := net.ListenUDP("udp", &net.UDPAddr{
		IP:   net.ParseIP(udpCfg.BindHost),
		Port: int(udpCfg.PortMin),
	})
	if err != nil {
		t.Fatalf("client UDP socket remained bound after stream stop: %v", err)
	}
	_ = probe.Close()
}

func TestPWN304CtlAudioStreamOneWayAndOutputRingOverflow(t *testing.T) {
	const (
		frames     = uint16(16)
		sampleRate = uint32(48000)
	)

	t.Run("input only", func(t *testing.T) {
		c, _, peer, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 1, AudioOut: 0})
		connInfo, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
			AudioIn:         1,
			AudioOut:        0,
			FramesPerPacket: frames,
			SampleRate:      sampleRate,
		})
		if err != nil {
			t.Fatalf("CreateConnection: %v", err)
		}
		if n, err := c.ReadAudio(nil); !errors.Is(err, ctl.ErrAudioStreamNoOutput) || n != 0 {
			t.Fatalf("input-only ReadAudio = (%d, %v), want ErrAudioStreamNoOutput", n, err)
		}
		codecIn := pwn304PeerCodec(t, sampleRate, frames, 0, 1)
		packets, errs := pwn304ReadLoop(peer, codecIn, frames, 1, connInfo.StreamID)
		input := make([]float32, frames)
		for i := range input {
			input[i] = float32(i + 1)
		}
		if n, err := c.WriteAudio(input); err != nil || n != len(input) {
			t.Fatalf("WriteAudio = (%d, %v), want (%d, nil)", n, err, len(input))
		}
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case packet := <-packets:
				if packet.Flags&audio.FlagSilence != 0 {
					continue
				}
				for i, sample := range packet.Samples {
					if sample != float32(i+1) {
						t.Fatalf("input-only sample[%d] = %v, want %v", i, sample, float32(i+1))
					}
				}
				pwn304WaitStats(t, c, "input-only send", func(s ctl.AudioStreamStats) bool {
					return s.SentPackets >= 1
				})
				if _, err := c.RemoveConnection(context.Background()); err != nil {
					t.Fatalf("RemoveConnection: %v", err)
				}
				if n, err := c.ReadAudio(nil); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
					t.Fatalf("ReadAudio after stop = (%d, %v), want ErrStreamClosed", n, err)
				}
				return
			case err := <-errs:
				t.Fatalf("read input packet: %v", err)
			case <-deadline.C:
				t.Fatal("timed out waiting for input-only packet")
			}
		}
	})

	t.Run("output only", func(t *testing.T) {
		c, _, peer, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 0, AudioOut: 1})
		connInfo, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
			AudioIn:          0,
			AudioOut:         1,
			FramesPerPacket:  frames,
			SampleRate:       sampleRate,
			InputRingFrames:  16,
			OutputRingFrames: int(frames), // exactly one packet; overflow drops oldest
		})
		if err != nil {
			t.Fatalf("CreateConnection: %v", err)
		}
		if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrAudioStreamNoInput) || n != 0 {
			t.Fatalf("output-only WriteAudio = (%d, %v), want ErrAudioStreamNoInput", n, err)
		}
		dst := pwn304ClientAddr(t, c)
		codecOut := pwn304PeerCodec(t, sampleRate, frames, 1, 0)
		for seq := uint32(0); seq < 3; seq++ {
			packet := pwn304OutputPacket(connInfo.StreamID, frames, seq, float32((seq+1)*100), 1)
			pwn304SendPacket(t, peer, dst, codecOut, packet)
		}
		stats := pwn304WaitStats(t, c, "output ring overflow", func(s ctl.AudioStreamStats) bool {
			return s.AcceptedPackets >= 3 && s.BufferedOutputFrames == int(frames)
		})
		if stats.OutputOverflowFrames != 2*uint64(frames) {
			t.Fatalf("output overflow frames = %d, want %d", stats.OutputOverflowFrames, 2*frames)
		}
		out := make([]float32, frames)
		if n, err := c.ReadAudio(out); err != nil || n != int(frames) {
			t.Fatalf("ReadAudio(latest) = (%d, %v), want (%d, nil)", n, err, frames)
		}
		for i, sample := range out {
			if sample != 300+float32(i) {
				t.Fatalf("latest output[%d] = %v, want %v", i, sample, 300+float32(i))
			}
		}
		if n, err := c.ReadAudio(out); err != nil || n != 0 {
			t.Fatalf("ReadAudio(empty) = (%d, %v), want (0, nil)", n, err)
		}
		for i, sample := range out {
			if sample != 0 {
				t.Fatalf("underflow output[%d] = %v, want 0", i, sample)
			}
		}
		if _, err := c.RemoveConnection(context.Background()); err != nil {
			t.Fatalf("RemoveConnection: %v", err)
		}
	})
}

func TestPWN304CtlAudioStreamConfigValidationOverWire(t *testing.T) {
	_, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	cfg := testCtlConfig(t, url)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	if _, err := c.CreateSession(context.Background(), "validation"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP,
		Path:   testPluginPath,
	}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	_ = agent
	cases := []struct {
		name string
		cfg  ctl.StreamConfig
		code proto.ErrorCode
	}{
		{
			name: "zero channels",
			cfg:  ctl.StreamConfig{FramesPerPacket: 128, SampleRate: 48000},
			code: proto.ErrorCodeInvalidMessage,
		},
		{
			name: "zero frames",
			cfg:  ctl.StreamConfig{AudioIn: 2, AudioOut: 2, SampleRate: 48000},
			code: proto.ErrorCodeInvalidMessage,
		},
		{
			name: "sample rate mismatch",
			cfg:  ctl.StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 128, SampleRate: 44100},
			code: proto.ErrorCodeSampleRateMismatch,
		},
		{
			name: "mtu exceeded",
			cfg:  ctl.StreamConfig{AudioIn: 2, AudioOut: 2, FramesPerPacket: 147, SampleRate: 48000},
			code: proto.ErrorCodeInvalidMessage,
		},
		{
			name: "midi audio channels",
			cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, AudioIn: 1, FramesPerPacket: 128, SampleRate: 48000},
			code: proto.ErrorCodeInvalidMessage,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.CreateConnection(context.Background(), tc.cfg)
			perr, ok := proto.AsError(err)
			if !ok || perr == nil || perr.Code != tc.code {
				t.Fatalf("CreateConnection error = %v, want %s", err, tc.code)
			}
			if c.Connection() != nil || c.ActiveStreamID() != 0 {
				t.Fatalf("connection state left after invalid config: conn=%#v stream=%d",
					c.Connection(), c.ActiveStreamID())
			}
		})
	}
}

func TestPWN304CtlCreateConnectionFailureClearsPendingAndPreservesLegacy(t *testing.T) {
	c, _, _, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 2, AudioOut: 2})
	// First connection closes the client UDP socket when removed (existing PoC
	// lifecycle), so a later generic stream.start fails at endpoint resolution.
	if _, err := c.CreateConnection(context.Background()); err != nil {
		t.Fatalf("initial legacy CreateConnection: %v", err)
	}
	if _, err := c.RemoveConnection(context.Background()); err != nil {
		t.Fatalf("initial legacy RemoveConnection: %v", err)
	}
	streamCfg := ctl.StreamConfig{
		AudioIn:         2,
		AudioOut:        2,
		FramesPerPacket: 16,
		SampleRate:      48000,
	}
	for attempt := 1; attempt <= 2; attempt++ {
		_, err := c.CreateConnection(context.Background(), streamCfg)
		perr, ok := proto.AsError(err)
		if !ok || perr == nil || perr.Code != proto.ErrorCodeUDPUnreachable {
			t.Fatalf("generic CreateConnection attempt %d error = %v, want udp_unreachable", attempt, err)
		}
		if c.Connection() != nil || c.ActiveStreamID() != 0 {
			t.Fatalf("state left after generic failure attempt %d: conn=%#v stream=%d",
				attempt, c.Connection(), c.ActiveStreamID())
		}
	}
	// A stale pending generic config must not be consumed by a later legacy
	// pseudo stream.start.
	if _, err := c.CreateConnection(context.Background()); err != nil {
		t.Fatalf("legacy CreateConnection after generic failures: %v", err)
	}
	if _, err := c.RemoveConnection(context.Background()); err != nil {
		t.Fatalf("legacy RemoveConnection after generic failures: %v", err)
	}
}
