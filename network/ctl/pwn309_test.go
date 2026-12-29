package ctl_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/proto"
)

func pwn309MIDICodec(t *testing.T, frames uint16) *audio.Codec {
	t.Helper()
	cfg := audio.DefaultMIDIConfig()
	cfg.FramesPerPacket = frames
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("MIDI codec: %v", err)
	}
	return codec
}

func pwn309EncodeMIDI(t *testing.T, codec *audio.Codec, streamID uint64, seq uint32, samplePos uint64, frames uint16, events []audio.MIDIEvent) []byte {
	t.Helper()
	raw, err := codec.EncodeMIDI(audio.MIDIPacket{
		StreamID:  streamID,
		Sequence:  seq,
		SamplePos: samplePos,
		Frames:    frames,
		Events:    events,
	})
	if err != nil {
		t.Fatalf("encode MIDI seq=%d: %v", seq, err)
	}
	return raw
}

func pwn309WaitMIDIStats(t *testing.T, c *ctl.Client, what string, cond func(ctl.MIDIStreamStats) bool) ctl.MIDIStreamStats {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		stats := c.MIDIStreamStats()
		if cond(stats) {
			return stats
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; stats=%+v", what, stats)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestPWN309CtlMIDIStreamSendReceiveValidationAndCleanup(t *testing.T) {
	const (
		frames     = uint16(2400)
		sampleRate = uint32(48000)
	)
	c, agent, peer, _ := pwn304Setup(t, proto.AudioPorts{MidiIn: 1, MidiOut: 1})
	connInfo, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaMIDI,
		FramesPerPacket:  frames,
		SampleRate:       sampleRate,
		MIDIInputEvents:  8,
		MIDIOutputEvents: 8,
	})
	if err != nil {
		t.Fatalf("CreateConnection MIDI: %v", err)
	}
	if connInfo.StreamID == 0 || c.ActiveStreamID() != connInfo.StreamID ||
		c.ActiveStreamIDForMedia(proto.MediaMIDI) != connInfo.StreamID {
		t.Fatalf("MIDI connection = %+v, active=%d midi=%d",
			connInfo, c.ActiveStreamID(), c.ActiveStreamIDForMedia(proto.MediaMIDI))
	}
	if c.ConnectionForMedia(proto.MediaMIDI) == nil || c.ConnectionForMedia(proto.MediaAudio) != nil {
		t.Fatalf("connections audio=%+v midi=%+v",
			c.ConnectionForMedia(proto.MediaAudio), c.ConnectionForMedia(proto.MediaMIDI))
	}
	agent.mu.Lock()
	openPayload := agent.openPayload
	agent.mu.Unlock()
	if openPayload == nil || openPayload.Media != proto.MediaMIDI ||
		openPayload.Channels != 0 || openPayload.SampleRate != sampleRate ||
		openPayload.FramesPerPacket != frames {
		t.Fatalf("agent MIDI stream.open payload = %+v", openPayload)
	}
	if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrStreamNotActive) || n != 0 {
		t.Fatalf("WriteAudio on MIDI-only stream = (%d, %v), want ErrStreamNotActive", n, err)
	}

	codec := pwn309MIDICodec(t, frames)
	dst := pwn304ClientAddr(t, c)
	// Receive two events from the plugin-side peer in one MIDI packet.
	recvRaw := pwn309EncodeMIDI(t, codec, connInfo.StreamID, 0, 0, frames, []audio.MIDIEvent{
		{FrameOffset: 5, Data: []byte{0x90, 60, 100}},
		{FrameOffset: 100, Data: []byte{0xB0, 7, 127}},
	})
	if _, err := peer.WriteToUDP(recvRaw, dst); err != nil {
		t.Fatalf("write MIDI output packet: %v", err)
	}
	pwn309WaitMIDIStats(t, c, "received MIDI packet", func(s ctl.MIDIStreamStats) bool {
		return s.AcceptedPackets >= 1 && s.BufferedOutputEvents == 2
	})
	out := make([]ctl.MIDIEvent, 4)
	for i := range out {
		out[i].Data = make([]byte, 0, 8)
	}
	n, err := c.ReadMIDI(out)
	if err != nil || n != 2 {
		t.Fatalf("ReadMIDI = (%d, %v), want (2, nil)", n, err)
	}
	if out[0].SamplePos != 5 || out[0].FrameOffset != 5 || string(out[0].Data) != string([]byte{0x90, 60, 100}) ||
		out[1].SamplePos != 100 || out[1].FrameOffset != 100 || string(out[1].Data) != string([]byte{0xB0, 7, 127}) {
		t.Fatalf("received events = %+v %+v", out[0], out[1])
	}

	// Send unsorted events in two future packet blocks; the sender must sort
	// and packetize them, keeping sequence per sent packet and skipping empty
	// blocks.
	const blockA = uint64(2) * uint64(frames)
	const blockB = uint64(3) * uint64(frames)
	sysex := []byte{0xF0, 1, 2, 0xF7}
	accepted, err := c.WriteMIDI([]ctl.MIDIEvent{
		{SamplePos: blockA + 30, Data: []byte{0x90, 61, 1}},
		{SamplePos: blockA + 10, Data: []byte{0x90, 60, 1}},
		{SamplePos: blockB + 5, Data: sysex},
	})
	if err != nil || accepted != 3 {
		t.Fatalf("WriteMIDI = (%d, %v), want (3, nil)", accepted, err)
	}
	var gotPackets []audio.MIDIPacket
	deadline := time.Now().Add(3 * time.Second)
	readBuf := make([]byte, audio.MaxPacketSize+16)
	for len(gotPackets) < 2 {
		if err := peer.SetReadDeadline(deadline); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		n, _, err := peer.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read MIDI input packet: %v (got %d)", err, len(gotPackets))
		}
		packet, err := codec.DecodeMIDI(readBuf[:n], connInfo.StreamID)
		if err != nil {
			t.Fatalf("decode MIDI input packet: %v", err)
		}
		gotPackets = append(gotPackets, packet)
	}
	if gotPackets[0].Sequence != 0 || gotPackets[0].SamplePos != blockA || gotPackets[0].Frames != frames {
		t.Fatalf("first MIDI input header = %+v", gotPackets[0])
	}
	if len(gotPackets[0].Events) != 2 ||
		gotPackets[0].Events[0].FrameOffset != 10 || string(gotPackets[0].Events[0].Data) != string([]byte{0x90, 60, 1}) ||
		gotPackets[0].Events[1].FrameOffset != 30 || string(gotPackets[0].Events[1].Data) != string([]byte{0x90, 61, 1}) {
		t.Fatalf("first MIDI input events = %+v", gotPackets[0].Events)
	}
	if gotPackets[1].Sequence != 1 || gotPackets[1].SamplePos != blockB || gotPackets[1].Frames != frames {
		t.Fatalf("second MIDI input header = %+v", gotPackets[1])
	}
	if len(gotPackets[1].Events) != 1 || gotPackets[1].Events[0].FrameOffset != 5 ||
		string(gotPackets[1].Events[0].Data) != string(sysex) {
		t.Fatalf("second MIDI input events = %+v", gotPackets[1].Events)
	}
	stats := pwn309WaitMIDIStats(t, c, "sent MIDI packets", func(s ctl.MIDIStreamStats) bool {
		return s.SentPackets >= 2 && s.SentEvents >= 3 && s.SentSysExEvents >= 1
	})
	if stats.SendErrors != 0 || stats.ReceivedEvents != 2 || stats.ReceivedSysExEvents != 0 {
		t.Fatalf("MIDI stats = %+v", stats)
	}

	if _, err := c.RemoveConnectionForMedia(context.Background(), proto.MediaMIDI); err != nil {
		t.Fatalf("RemoveConnectionForMedia MIDI: %v", err)
	}
	if c.ActiveStreamID() != 0 || c.Connection() != nil || len(c.Connections()) != 0 {
		t.Fatalf("state after MIDI remove: stream=%d conn=%+v all=%d",
			c.ActiveStreamID(), c.Connection(), len(c.Connections()))
	}
	if n, err := c.WriteMIDI([]ctl.MIDIEvent{{SamplePos: 0, Data: []byte{0x90, 60, 1}}}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteMIDI after stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	if n, err := c.ReadMIDI(make([]ctl.MIDIEvent, 1)); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("ReadMIDI after stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	finalStats := c.MIDIStreamStats()
	if finalStats.SentPackets < 2 || finalStats.AcceptedPackets < 1 {
		t.Fatalf("final MIDI stats = %+v", finalStats)
	}
	udpCfg := c.Config().UDP
	probe, err := net.ListenUDP("udp", &net.UDPAddr{
		IP:   net.ParseIP(udpCfg.BindHost),
		Port: int(udpCfg.PortMin),
	})
	if err != nil {
		t.Fatalf("client UDP socket remained bound after MIDI stop: %v", err)
	}
	_ = probe.Close()
}

func TestPWN309CtlAudioAndMIDIStreamsSimultaneous(t *testing.T) {
	const (
		audioFrames = uint16(240)
		midiFrames  = uint16(960)
		sampleRate  = uint32(48000)
	)
	c, _, peer, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 1, AudioOut: 1, MidiIn: 1, MidiOut: 1})
	audioConn, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaAudio,
		AudioIn:          1,
		AudioOut:         1,
		FramesPerPacket:  audioFrames,
		SampleRate:       sampleRate,
		InputRingFrames:  16 * int(audioFrames),
		OutputRingFrames: 16 * int(audioFrames),
	})
	if err != nil {
		t.Fatalf("CreateConnection audio: %v", err)
	}
	midiConn, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaMIDI,
		FramesPerPacket:  midiFrames,
		SampleRate:       sampleRate,
		MIDIInputEvents:  8,
		MIDIOutputEvents: 8,
	})
	if err != nil {
		t.Fatalf("CreateConnection MIDI: %v", err)
	}
	if audioConn.StreamID == midiConn.StreamID {
		t.Fatalf("audio and MIDI stream IDs collide: %d", audioConn.StreamID)
	}
	if len(c.Connections()) != 2 || c.ConnectionForMedia(proto.MediaAudio) == nil || c.ConnectionForMedia(proto.MediaMIDI) == nil {
		t.Fatalf("connections = %+v", c.Connections())
	}
	if c.ActiveStreamID() != audioConn.StreamID ||
		c.ActiveStreamIDForMedia(proto.MediaAudio) != audioConn.StreamID ||
		c.ActiveStreamIDForMedia(proto.MediaMIDI) != midiConn.StreamID {
		t.Fatalf("active streams audio=%d midi=%d primary=%d",
			c.ActiveStreamIDForMedia(proto.MediaAudio), c.ActiveStreamIDForMedia(proto.MediaMIDI), c.ActiveStreamID())
	}
	if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:           proto.MediaMIDI,
		FramesPerPacket: midiFrames,
		SampleRate:      sampleRate,
	}); !isProtoCode(err, proto.ErrorCodeConnectionConflict) {
		t.Fatalf("duplicate MIDI connection error = %v, want connection_conflict", err)
	}

	audioCodec := pwn304PeerCodec(t, sampleRate, audioFrames, 1, 1)
	midiCodec := pwn309MIDICodec(t, midiFrames)
	// Queue one audio packet and two future MIDI packets for peer capture.
	audioInput := make([]float32, audioFrames)
	for i := range audioInput {
		audioInput[i] = float32(i + 1)
	}
	if n, err := c.WriteAudio(audioInput); err != nil || n != int(audioFrames) {
		t.Fatalf("WriteAudio = (%d, %v), want (%d, nil)", n, err, audioFrames)
	}
	const blockA = uint64(4) * uint64(midiFrames)
	const blockB = uint64(5) * uint64(midiFrames)
	if accepted, err := c.WriteMIDI([]ctl.MIDIEvent{
		{SamplePos: blockA + 12, Data: []byte{0x90, 60, 1}},
		{SamplePos: blockB + 20, Data: []byte{0x80, 60, 0}},
	}); err != nil || accepted != 2 {
		t.Fatalf("WriteMIDI = (%d, %v), want (2, nil)", accepted, err)
	}
	var gotAudio bool
	var midiPackets []audio.MIDIPacket
	readBuf := make([]byte, audio.MaxPacketSize+16)
	decodeAudio := make([]float32, audioFrames)
	deadline := time.Now().Add(3 * time.Second)
	for !gotAudio || len(midiPackets) < 2 {
		if err := peer.SetReadDeadline(deadline); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		n, _, err := peer.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read peer packet: %v (audio=%v midi=%d)", err, gotAudio, len(midiPackets))
		}
		switch audio.Media(readBuf[5]) {
		case audio.MediaAudio:
			packet, err := audioCodec.DecodeAudioInto(decodeAudio, readBuf[:n], audioConn.StreamID)
			if err != nil {
				t.Fatalf("decode peer audio packet: %v", err)
			}
			if packet.Flags&audio.FlagSilence != 0 {
				continue
			}
			if packet.Frames != audioFrames || packet.SamplePos != uint64(packet.Sequence)*uint64(audioFrames) {
				t.Fatalf("peer audio header = %+v", packet)
			}
			for i, sample := range packet.Samples {
				if sample != float32(i+1) {
					t.Fatalf("peer audio sample[%d] = %v, want %v", i, sample, float32(i+1))
				}
			}
			gotAudio = true
		case audio.MediaMIDI:
			packet, err := midiCodec.DecodeMIDI(readBuf[:n], midiConn.StreamID)
			if err != nil {
				t.Fatalf("decode peer MIDI packet: %v", err)
			}
			midiPackets = append(midiPackets, packet)
		default:
			t.Fatalf("unexpected peer packet media %d", readBuf[5])
		}
	}
	if midiPackets[0].Sequence != 0 || midiPackets[0].SamplePos != blockA ||
		len(midiPackets[0].Events) != 1 || midiPackets[0].Events[0].FrameOffset != 12 {
		t.Fatalf("first peer MIDI packet = %+v", midiPackets[0])
	}
	if midiPackets[1].Sequence != 1 || midiPackets[1].SamplePos != blockB ||
		len(midiPackets[1].Events) != 1 || midiPackets[1].Events[0].FrameOffset != 20 {
		t.Fatalf("second peer MIDI packet = %+v", midiPackets[1])
	}

	// Send audio and MIDI output packets to the client over its single shared
	// UDP socket; both streams must receive and decode their own media.
	dst := pwn304ClientAddr(t, c)
	audioOutput := make([]float32, audioFrames)
	for i := range audioOutput {
		audioOutput[i] = float32(200 + i)
	}
	audioRaw, err := audioCodec.EncodeAudio(audio.AudioPacket{
		StreamID:  audioConn.StreamID,
		Sequence:  0,
		SamplePos: 0,
		Frames:    audioFrames,
		Samples:   audioOutput,
	})
	if err != nil {
		t.Fatalf("encode audio output: %v", err)
	}
	midiRaw := pwn309EncodeMIDI(t, midiCodec, midiConn.StreamID, 0, 0, midiFrames, []audio.MIDIEvent{
		{FrameOffset: 7, Data: []byte{0x90, 64, 100}},
	})
	if _, err := peer.WriteToUDP(audioRaw, dst); err != nil {
		t.Fatalf("write audio output: %v", err)
	}
	if _, err := peer.WriteToUDP(midiRaw, dst); err != nil {
		t.Fatalf("write MIDI output: %v", err)
	}
	pwn304WaitStats(t, c, "simultaneous audio receive", func(s ctl.AudioStreamStats) bool {
		return s.AcceptedPackets >= 1 && s.BufferedOutputFrames == int(audioFrames)
	})
	pwn309WaitMIDIStats(t, c, "simultaneous MIDI receive", func(s ctl.MIDIStreamStats) bool {
		return s.AcceptedPackets >= 1 && s.BufferedOutputEvents == 1
	})
	audioRead := make([]float32, audioFrames)
	if n, err := c.ReadAudio(audioRead); err != nil || n != int(audioFrames) {
		t.Fatalf("ReadAudio = (%d, %v), want (%d, nil)", n, err, audioFrames)
	}
	for i, sample := range audioRead {
		if sample != float32(200+i) {
			t.Fatalf("ReadAudio sample[%d] = %v, want %v", i, sample, float32(200+i))
		}
	}
	midiRead := make([]ctl.MIDIEvent, 2)
	if n, err := c.ReadMIDI(midiRead); err != nil || n != 1 {
		t.Fatalf("ReadMIDI = (%d, %v), want (1, nil)", n, err)
	}
	if midiRead[0].SamplePos != 7 || midiRead[0].FrameOffset != 7 ||
		string(midiRead[0].Data) != string([]byte{0x90, 64, 100}) {
		t.Fatalf("ReadMIDI event = %+v", midiRead[0])
	}

	// Removing audio stops only the audio stream; MIDI and the shared UDP
	// socket must remain usable until the last stream is removed.
	if _, err := c.RemoveConnectionForMedia(context.Background(), proto.MediaAudio); err != nil {
		t.Fatalf("RemoveConnectionForMedia audio: %v", err)
	}
	if c.ConnectionForMedia(proto.MediaAudio) != nil || c.ConnectionForMedia(proto.MediaMIDI) == nil {
		t.Fatalf("connections after audio remove: audio=%+v midi=%+v",
			c.ConnectionForMedia(proto.MediaAudio), c.ConnectionForMedia(proto.MediaMIDI))
	}
	if c.ActiveStreamIDForMedia(proto.MediaAudio) != 0 || c.ActiveStreamIDForMedia(proto.MediaMIDI) != midiConn.StreamID {
		t.Fatalf("active streams after audio remove audio=%d midi=%d",
			c.ActiveStreamIDForMedia(proto.MediaAudio), c.ActiveStreamIDForMedia(proto.MediaMIDI))
	}
	if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteAudio after audio remove = (%d, %v), want ErrStreamClosed", n, err)
	}
	midiRaw2 := pwn309EncodeMIDI(t, midiCodec, midiConn.StreamID, 1, uint64(midiFrames), midiFrames, []audio.MIDIEvent{
		{FrameOffset: 3, Data: []byte{0x80, 64, 0}},
	})
	if _, err := peer.WriteToUDP(midiRaw2, dst); err != nil {
		t.Fatalf("write MIDI output after audio remove: %v", err)
	}
	pwn309WaitMIDIStats(t, c, "MIDI receive after audio remove", func(s ctl.MIDIStreamStats) bool {
		return s.AcceptedPackets >= 2 && s.BufferedOutputEvents == 1
	})
	midiRead2 := make([]ctl.MIDIEvent, 1)
	if n, err := c.ReadMIDI(midiRead2); err != nil || n != 1 || midiRead2[0].SamplePos != uint64(midiFrames)+3 {
		t.Fatalf("ReadMIDI after audio remove = (%d, %+v, %v)", n, midiRead2, err)
	}
	udpCfg := c.Config().UDP
	if probe, err := net.ListenUDP("udp", &net.UDPAddr{
		IP: net.ParseIP(udpCfg.BindHost), Port: int(udpCfg.PortMin),
	}); err == nil {
		_ = probe.Close()
		t.Fatal("client UDP socket closed while MIDI stream was still active")
	}

	if _, err := c.RemoveConnectionForMedia(context.Background(), proto.MediaMIDI); err != nil {
		t.Fatalf("RemoveConnectionForMedia MIDI: %v", err)
	}
	if c.Connection() != nil || c.ActiveStreamID() != 0 || len(c.Connections()) != 0 {
		t.Fatalf("state after both removed: stream=%d conn=%+v all=%d",
			c.ActiveStreamID(), c.Connection(), len(c.Connections()))
	}
	if n, err := c.WriteMIDI([]ctl.MIDIEvent{{SamplePos: 0, Data: []byte{0x90, 60, 1}}}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteMIDI after stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	if n, err := c.ReadMIDI(make([]ctl.MIDIEvent, 1)); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("ReadMIDI after stop = (%d, %v), want ErrStreamClosed", n, err)
	}
	if probe, err := net.ListenUDP("udp", &net.UDPAddr{
		IP: net.ParseIP(udpCfg.BindHost), Port: int(udpCfg.PortMin),
	}); err != nil {
		t.Fatalf("client UDP socket remained bound after both streams stopped: %v", err)
	} else {
		_ = probe.Close()
	}
}

func TestPWN309CtlMIDIConfigValidationAndCloseSessionCleanup(t *testing.T) {
	t.Run("validation", func(t *testing.T) {
		c, _, _, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1})
		cases := []struct {
			name string
			cfg  ctl.StreamConfig
			code proto.ErrorCode
		}{
			{
				name: "midi audio channels",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, AudioIn: 1, FramesPerPacket: 128, SampleRate: 48000},
				code: proto.ErrorCodeInvalidMessage,
			},
			{
				name: "midi zero frames",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, SampleRate: 48000},
				code: proto.ErrorCodeInvalidMessage,
			},
			{
				name: "midi sample rate mismatch",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 44100},
				code: proto.ErrorCodeSampleRateMismatch,
			},
			{
				name: "midi audio ring fields",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 48000, InputRingFrames: 128},
				code: proto.ErrorCodeInvalidMessage,
			},
			{
				name: "midi negative ring capacity",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 48000, MIDIInputEvents: -1},
				code: proto.ErrorCodeInvalidMessage,
			},
			{
				name: "midi reorder timeout negative",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 48000, ReorderTimeout: -time.Millisecond},
				code: proto.ErrorCodeInvalidMessage,
			},
			{
				name: "midi bad send endpoint",
				cfg:  ctl.StreamConfig{Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 48000, SendEndpoint: &proto.UDPEndpoint{Host: "127.0.0.1"}},
				code: proto.ErrorCodeInvalidMessage,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := c.CreateConnection(context.Background(), tc.cfg)
				if !isProtoCode(err, tc.code) {
					t.Fatalf("CreateConnection error = %v, want %s", err, tc.code)
				}
				if c.Connection() != nil || c.ActiveStreamID() != 0 {
					t.Fatalf("state left after invalid config: conn=%+v stream=%d", c.Connection(), c.ActiveStreamID())
				}
			})
		}
	})

	t.Run("no midi ports", func(t *testing.T) {
		c, _, _, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 2, AudioOut: 2})
		_, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
			Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 48000,
		})
		if !isProtoCode(err, proto.ErrorCodePortNotFound) {
			t.Fatalf("MIDI connection to audio-only plugin error = %v, want port_not_found", err)
		}
		if c.Connection() != nil || c.ActiveStreamID() != 0 {
			t.Fatalf("state left after port_not_found: conn=%+v stream=%d", c.Connection(), c.ActiveStreamID())
		}
	})

	t.Run("close session with both streams", func(t *testing.T) {
		c, _, _, _ := pwn304Setup(t, proto.AudioPorts{AudioIn: 1, AudioOut: 1, MidiIn: 1, MidiOut: 1})
		if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
			Media: proto.MediaAudio, AudioIn: 1, AudioOut: 1, FramesPerPacket: 16, SampleRate: 48000,
		}); err != nil {
			t.Fatalf("CreateConnection audio: %v", err)
		}
		if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
			Media: proto.MediaMIDI, FramesPerPacket: 128, SampleRate: 48000,
		}); err != nil {
			t.Fatalf("CreateConnection MIDI: %v", err)
		}
		if _, err := c.CloseSession(context.Background(), "done"); err != nil {
			t.Fatalf("CloseSession: %v", err)
		}
		if c.SessionID() != "" || c.Instance() != nil || c.Connection() != nil || c.ActiveStreamID() != 0 {
			t.Fatalf("state after CloseSession: session=%q instance=%+v conn=%+v stream=%d",
				c.SessionID(), c.Instance(), c.Connection(), c.ActiveStreamID())
		}
		if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
			t.Fatalf("WriteAudio after CloseSession = (%d, %v), want ErrStreamClosed", n, err)
		}
		if n, err := c.WriteMIDI([]ctl.MIDIEvent{{SamplePos: 0, Data: []byte{0x90, 60, 1}}}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
			t.Fatalf("WriteMIDI after CloseSession = (%d, %v), want ErrStreamClosed", n, err)
		}
		udpCfg := c.Config().UDP
		if probe, err := net.ListenUDP("udp", &net.UDPAddr{
			IP: net.ParseIP(udpCfg.BindHost), Port: int(udpCfg.PortMin),
		}); err != nil {
			t.Fatalf("client UDP socket remained bound after CloseSession: %v", err)
		} else {
			_ = probe.Close()
		}
	})
}

func isProtoCode(err error, code proto.ErrorCode) bool {
	perr, ok := proto.AsError(err)
	return ok && perr != nil && perr.Code == code
}
