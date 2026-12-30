package loopback_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/loopback"
	"github.com/nyarla/plugwith/network/proto"
)

func startPWN310Env(t *testing.T, fx loopback.PluginFixture) *pwn305Env {
	t.Helper()
	return startPWN305Env(t, fx)
}

func pwn310CreateInstance(t *testing.T, c *ctl.Client, fx loopback.PluginFixture, wantIn, wantOut int) *proto.InstanceInfo {
	t.Helper()
	info := pwn305CreateInstance(t, c, fx, wantIn, wantOut)
	if info.Format != proto.PluginFormat(fx.Format) {
		t.Fatalf("InstanceInfo.Format = %q, want %q", info.Format, fx.Format)
	}
	return info
}

func pwn310WaitMIDIStats(t *testing.T, c *ctl.Client, what string, cond func(ctl.MIDIStreamStats) bool) ctl.MIDIStreamStats {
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

func pwn310ReadMIDIEvents(t *testing.T, c *ctl.Client, want int, timeout time.Duration) []ctl.MIDIEvent {
	t.Helper()
	var got []ctl.MIDIEvent
	buf := make([]ctl.MIDIEvent, 8)
	deadline := time.Now().Add(timeout)
	for len(got) < want {
		n, err := c.ReadMIDI(buf)
		if err != nil {
			t.Fatalf("ReadMIDI: %v", err)
		}
		for i := 0; i < n; i++ {
			got = append(got, ctl.MIDIEvent{
				SamplePos:   buf[i].SamplePos,
				FrameOffset: buf[i].FrameOffset,
				Data:        append([]byte(nil), buf[i].Data...),
			})
		}
		if len(got) >= want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d MIDI events; got %d (%+v), stats=%+v",
				want, len(got), got, c.MIDIStreamStats())
		}
		time.Sleep(time.Millisecond)
	}
	return got
}

func pwn310AssertMIDIEvents(t *testing.T, got, want []ctl.MIDIEvent) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("MIDI events = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].SamplePos != want[i].SamplePos ||
			got[i].FrameOffset != want[i].FrameOffset ||
			!bytes.Equal(got[i].Data, want[i].Data) {
			t.Fatalf("MIDI event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func pwn310EncodeMIDI(t *testing.T, codec *audio.Codec, streamID uint64, sequence uint32, samplePos uint64, frames uint16, events []audio.MIDIEvent) []byte {
	t.Helper()
	raw, err := codec.EncodeMIDI(audio.MIDIPacket{
		StreamID:  streamID,
		Sequence:  sequence,
		SamplePos: samplePos,
		Frames:    frames,
		Events:    events,
	})
	if err != nil {
		t.Fatalf("EncodeMIDI seq=%d pos=%d: %v", sequence, samplePos, err)
	}
	return raw
}

func pwn310RawCreateConnection(t *testing.T, raw *pwn305RawCtl, sessionID string, payload *proto.ConnectionCreate) *proto.ConnectionInfo {
	t.Helper()
	msg := pwn305RawRequest(t, raw.conn, proto.TypeConnectionCreate, sessionID, payload)
	info, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || info == nil {
		t.Fatalf("connection.create result = %#v", msg.Result)
	}
	return info
}

func pwn310RawCloseSession(t *testing.T, env *pwn305Env, raw *pwn305RawCtl, sessionID, instanceID string, connections ...string) {
	t.Helper()
	for _, id := range connections {
		pwn305RawRequest(t, raw.conn, proto.TypeConnectionRemove, sessionID, &proto.ConnectionRemove{ConnectionID: id})
	}
	pwn305RawRequest(t, raw.conn, proto.TypeInstanceDestroy, sessionID, &proto.InstanceDestroy{InstanceID: instanceID})
	pwn305RawRequest(t, raw.conn, proto.TypeSessionClose, sessionID, &proto.SessionClose{Reason: "pwn310 done"})
	raw.close()
}

func TestPWN310LoopbackMIDIPassthroughAllFormats(t *testing.T) {
	requireLoopbackEnvironment(t)
	cases := []struct {
		name    string
		format  loopback.FixtureFormat
		variant string
	}{
		{name: "clap", format: loopback.FixtureFormatCLAP, variant: "gain"},
		{name: "vst3-midi-cc", format: loopback.FixtureFormatVST3, variant: "gain-midi-cc"},
		{name: "vst2", format: loopback.FixtureFormatVST2, variant: "plugin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, err := loopback.BuildPluginFixture(tc.format, tc.variant)
			if err != nil {
				t.Fatalf("BuildPluginFixture: %v", err)
			}
			env := startPWN310Env(t, fx)
			c := env.newCtl(t, ctl.Options{})
			info := pwn310CreateInstance(t, c, fx, 2, 2)
			if info.Ports.MidiIn == 0 || info.Ports.MidiOut == 0 {
				t.Fatalf("instance MIDI ports = %+v, want input and output", info.Ports)
			}
			const frames = uint16(128)
			connInfo, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
				Media:            proto.MediaMIDI,
				FramesPerPacket:  frames,
				SampleRate:       fixture.SampleRate,
				MIDIInputEvents:  16,
				MIDIOutputEvents: 16,
			})
			if err != nil {
				t.Fatalf("CreateConnection MIDI: %v", err)
			}
			if connInfo.StartSamplePos != 0 {
				t.Fatalf("first stream startSamplePos = %d, want 0", connInfo.StartSamplePos)
			}
			const blockOffset = uint64(16)
			base := connInfo.StartSamplePos + blockOffset*uint64(frames)
			data := []struct {
				offset uint16
				data   []byte
			}{
				{offset: 3, data: []byte{0x90, 60, 100}},
				{offset: 20, data: []byte{0x80, 60, 0}},
				{offset: 64, data: []byte{0xB0, 7, 64}},
				{offset: 100, data: []byte{0xF0, 0x7D, 0x01, 0x02, 0xF7}},
			}
			var events []ctl.MIDIEvent
			var want []ctl.MIDIEvent
			for _, ev := range data {
				events = append(events, ctl.MIDIEvent{
					SamplePos: base + uint64(ev.offset),
					Data:      ev.data,
				})
				want = append(want, ctl.MIDIEvent{
					SamplePos:   base + uint64(ev.offset),
					FrameOffset: ev.offset,
					Data:        ev.data,
				})
			}
			if n, err := c.WriteMIDI(events); err != nil || n != len(events) {
				t.Fatalf("WriteMIDI = (%d, %v), want (%d, nil)", n, err, len(events))
			}
			got := pwn310ReadMIDIEvents(t, c, len(want), 3*time.Second)
			pwn310AssertMIDIEvents(t, got, want)
			stats := pwn310WaitMIDIStats(t, c, "MIDI passthrough stats", func(s ctl.MIDIStreamStats) bool {
				return s.SentPackets >= 1 && s.SentEvents >= uint64(len(want)) &&
					s.AcceptedPackets >= 1 && s.ReceivedEvents >= uint64(len(want))
			})
			if stats.SendErrors != 0 || stats.SentSysExEvents == 0 || stats.ReceivedSysExEvents == 0 {
				t.Fatalf("MIDI passthrough stats = %+v", stats)
			}

			pluginHostPID := pwn305WaitPluginHostPID(t, env)
			if err := loopback.WaitUDPPortBound(env.pluginHostPort, 3*time.Second); err != nil {
				t.Fatalf("plugin host UDP port not bound while MIDI active: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			if _, err := c.RemoveConnectionForMedia(ctx, proto.MediaMIDI); err != nil {
				cancel()
				t.Fatalf("RemoveConnectionForMedia MIDI: %v", err)
			}
			cancel()
			if c.ActiveStreamID() != 0 || c.ConnectionForMedia(proto.MediaMIDI) != nil || len(c.Connections()) != 0 {
				t.Fatalf("state after MIDI remove: stream=%d conns=%+v", c.ActiveStreamID(), c.Connections())
			}
			if n, err := c.WriteMIDI([]ctl.MIDIEvent{{SamplePos: 0, Data: []byte{0x90, 60, 1}}}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
				t.Fatalf("WriteMIDI after remove = (%d, %v), want ErrStreamClosed", n, err)
			}
			if n, err := c.ReadMIDI(make([]ctl.MIDIEvent, 1)); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
				t.Fatalf("ReadMIDI after remove = (%d, %v), want ErrStreamClosed", n, err)
			}
			if err := loopback.WaitUDPPortFree(env.pluginHostPort, 3*time.Second); err != nil {
				t.Fatalf("plugin host UDP port remained after MIDI remove: %v", err)
			}
			if err := loopback.WaitUDPPortFree(env.ctlPort, 3*time.Second); err != nil {
				t.Fatalf("control client UDP port remained after MIDI remove: %v", err)
			}
			if !loopback.ProcessAlive(pluginHostPID) {
				t.Fatalf("plugin host %d exited after MIDI remove", pluginHostPID)
			}
			pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
		})
	}
}

func TestPWN310LoopbackAudioAndMIDISimultaneousTimeline(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	c := env.newCtl(t, ctl.Options{})
	pwn310CreateInstance(t, c, fx, 2, 2)

	const audioFrames = uint16(144)
	audioConn, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaAudio,
		AudioIn:          2,
		AudioOut:         2,
		FramesPerPacket:  audioFrames,
		SampleRate:       fixture.SampleRate,
		InputRingFrames:  int(audioFrames) * 32,
		OutputRingFrames: int(audioFrames) * 32,
	})
	if err != nil {
		t.Fatalf("CreateConnection audio: %v", err)
	}
	if audioConn.StartSamplePos != 0 {
		t.Fatalf("audio startSamplePos = %d, want 0", audioConn.StartSamplePos)
	}
	// Wait until the audio pump has produced output and advanced the shared
	// instance clock before starting MIDI.
	pwn305WaitStatsForTest := func() ctl.AudioStreamStats {
		deadline := time.Now().Add(3 * time.Second)
		for {
			stats := c.AudioStreamStats()
			if stats.AcceptedPackets >= 2 {
				return stats
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for audio pump output; stats=%+v", stats)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	audioStatsBefore := pwn305WaitStatsForTest()

	const midiFrames = uint16(137)
	midiConn, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaMIDI,
		FramesPerPacket:  midiFrames,
		SampleRate:       fixture.SampleRate,
		MIDIInputEvents:  16,
		MIDIOutputEvents: 16,
	})
	if err != nil {
		t.Fatalf("CreateConnection MIDI: %v", err)
	}
	if midiConn.StartSamplePos == 0 {
		t.Fatalf("MIDI startSamplePos = 0, want advanced shared clock position")
	}
	if midiConn.StartSamplePos%uint64(audioFrames) != 0 {
		t.Fatalf("MIDI startSamplePos = %d, want multiple of audio frames %d",
			midiConn.StartSamplePos, audioFrames)
	}
	start := midiConn.StartSamplePos

	const blockOffset = uint64(24)
	base := start + blockOffset*uint64(midiFrames)

	// Oversized SysEx is rejected by the sender without disturbing the stream.
	big := make([]byte, audio.MaxPayloadSize-audio.MIDIEventHeaderSize+1)
	big[0] = 0xF0
	big[len(big)-1] = 0xF7
	if n, err := c.WriteMIDI([]ctl.MIDIEvent{{SamplePos: base, Data: big}}); !errors.Is(err, ctl.ErrMIDIPacketTooLarge) || n != 0 {
		t.Fatalf("oversized SysEx WriteMIDI = (%d, %v), want ErrMIDIPacketTooLarge", n, err)
	}
	want := []ctl.MIDIEvent{
		{SamplePos: base + 100, FrameOffset: 100, Data: []byte{0x90, 64, 90}},
		{SamplePos: base + 120, FrameOffset: 120, Data: []byte{0x80, 64, 0}},
	}
	events := []ctl.MIDIEvent{
		{SamplePos: want[0].SamplePos, Data: want[0].Data},
		{SamplePos: want[1].SamplePos, Data: want[1].Data},
	}
	if n, err := c.WriteMIDI(events); err != nil || n != len(events) {
		t.Fatalf("WriteMIDI simultaneous = (%d, %v), want (%d, nil)", n, err, len(events))
	}
	got := pwn310ReadMIDIEvents(t, c, len(want), 3*time.Second)
	pwn310AssertMIDIEvents(t, got, want)

	// Audio keeps flowing on the shared timeline while MIDI is active.
	deadline := time.Now().Add(3 * time.Second)
	for {
		stats := c.AudioStreamStats()
		if stats.AcceptedPackets > audioStatsBefore.AcceptedPackets+1 && stats.SendErrors == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("audio did not continue while MIDI active; before=%+v after=%+v",
				audioStatsBefore, stats)
		}
		time.Sleep(2 * time.Millisecond)
	}
	midiStats := pwn310WaitMIDIStats(t, c, "simultaneous MIDI stats", func(s ctl.MIDIStreamStats) bool {
		return s.SentPackets >= 1 && s.AcceptedPackets >= 1 && s.ReceivedEvents >= 2
	})
	if midiStats.SendErrors != 0 || midiStats.DroppedEvents != 0 {
		t.Fatalf("simultaneous MIDI stats = %+v", midiStats)
	}

	// Closing MIDI leaves the active audio stream and shared UDP socket alive.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	if _, err := c.RemoveConnectionForMedia(ctx, proto.MediaMIDI); err != nil {
		cancel()
		t.Fatalf("RemoveConnectionForMedia MIDI: %v", err)
	}
	cancel()
	if c.ConnectionForMedia(proto.MediaMIDI) != nil || c.ConnectionForMedia(proto.MediaAudio) == nil {
		t.Fatalf("connections after MIDI remove: audio=%+v midi=%+v",
			c.ConnectionForMedia(proto.MediaAudio), c.ConnectionForMedia(proto.MediaMIDI))
	}
	if n, err := c.WriteMIDI([]ctl.MIDIEvent{{SamplePos: 0, Data: []byte{0x90, 60, 1}}}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteMIDI after MIDI remove = (%d, %v), want ErrStreamClosed", n, err)
	}
	if probe, err := net.ListenUDP("udp", &net.UDPAddr{
		IP: net.ParseIP("127.0.0.1"), Port: int(env.ctlPort),
	}); err == nil {
		_ = probe.Close()
		t.Fatal("control client UDP socket closed while audio stream was still active")
	}
	audioAfterMIDI := c.AudioStreamStats()
	if audioAfterMIDI.AcceptedPackets < audioStatsBefore.AcceptedPackets {
		t.Fatalf("audio stats regressed after MIDI remove: %+v", audioAfterMIDI)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	if _, err := c.RemoveConnectionForMedia(ctx, proto.MediaAudio); err != nil {
		cancel()
		t.Fatalf("RemoveConnectionForMedia audio: %v", err)
	}
	cancel()
	if c.ActiveStreamID() != 0 || len(c.Connections()) != 0 {
		t.Fatalf("state after both removed: stream=%d conns=%+v", c.ActiveStreamID(), c.Connections())
	}
	if n, err := c.WriteAudio([]float32{1}); !errors.Is(err, ctl.ErrStreamClosed) || n != 0 {
		t.Fatalf("WriteAudio after audio remove = (%d, %v), want ErrStreamClosed", n, err)
	}
	if err := loopback.WaitUDPPortFree(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port remained after both removes: %v", err)
	}
	if err := loopback.WaitUDPPortFree(env.ctlPort, 3*time.Second); err != nil {
		t.Fatalf("control client UDP port remained after both removes: %v", err)
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
}

func TestPWN310LoopbackAudioAndMIDISharedSamplePosRaw(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	defer raw.close()
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn310-timeline",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	if info.Ports.AudioIn != 2 || info.Ports.AudioOut != 2 || info.Ports.MidiIn == 0 || info.Ports.MidiOut == 0 {
		t.Fatalf("instance ports = %+v", info.Ports)
	}
	paramMsg := pwn305RawRequest(t, raw.conn, proto.TypeParamSet, session.SessionID, &proto.ParamSet{
		InstanceID: info.InstanceID, ParameterID: "id:1", Value: 0.35,
	})
	if _, ok := paramMsg.Result.(*proto.ParamValue); !ok {
		t.Fatalf("param.set result = %#v", paramMsg.Result)
	}
	const frames = uint16(128)
	audioConn := pwn310RawCreateConnection(t, raw, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaAudio,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: frames,
	})
	audioCodec := audio.DefaultCodec()
	readBuf := make([]byte, audio.MaxPacketSize+64)
	decodeSamples := make([]float32, 2*int(frames))
	pluginAddr := &net.UDPAddr{
		IP:   net.ParseIP(info.UDPEndpoint.Host),
		Port: int(info.UDPEndpoint.Port),
	}
	// Wait for at least two audio output blocks so the shared instance clock
	// has advanced before opening the MIDI stream.
	advanced := false
	deadline := time.Now().Add(3 * time.Second)
	for !advanced {
		if err := raw.udp.SetReadDeadline(deadline); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		n, _, err := raw.udp.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read initial audio output: %v", err)
		}
		if n < audio.HeaderSize || audio.Media(readBuf[5]) != audio.MediaAudio {
			continue
		}
		packet, err := audioCodec.DecodeAudioInto(decodeSamples, readBuf[:n], audioConn.StreamID)
		if err != nil {
			t.Fatalf("decode initial audio output: %v", err)
		}
		if packet.SamplePos >= uint64(2*frames) {
			advanced = true
		}
	}
	midiConn := pwn310RawCreateConnection(t, raw, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: frames,
	})
	if midiConn.StartSamplePos == 0 || midiConn.StartSamplePos%uint64(frames) != 0 {
		t.Fatalf("MIDI connection startSamplePos = %d, want advanced multiple of %d",
			midiConn.StartSamplePos, frames)
	}
	if midiConn.StartSamplePos <= audioConn.StartSamplePos {
		t.Fatalf("MIDI startSamplePos = %d, want after audio start %d",
			midiConn.StartSamplePos, audioConn.StartSamplePos)
	}
	futurePos := midiConn.StartSamplePos + 16*uint64(frames)

	// Feed both streams for the same absolute audio block sample position.
	audioInput := make([]float32, 2*int(frames))
	for i := range audioInput {
		audioInput[i] = 1
	}
	audioRaw, err := audioCodec.EncodeAudio(audio.AudioPacket{
		StreamID:  audioConn.StreamID,
		Sequence:  uint32(futurePos / uint64(frames)),
		SamplePos: futurePos,
		Frames:    frames,
		Samples:   audioInput,
	})
	if err != nil {
		t.Fatalf("encode audio input: %v", err)
	}
	if _, err := raw.udp.WriteToUDP(audioRaw, pluginAddr); err != nil {
		t.Fatalf("write audio input: %v", err)
	}
	midiCodec := audio.DefaultMIDICodec()
	midiEvents := []audio.MIDIEvent{
		{FrameOffset: 10, Data: []byte{0x90, 66, 100}},
		{FrameOffset: 70, Data: []byte{0x80, 66, 0}},
	}
	midiRaw := pwn310EncodeMIDI(t, midiCodec, midiConn.StreamID, 0, futurePos, frames, midiEvents)
	if _, err := raw.udp.WriteToUDP(midiRaw, pluginAddr); err != nil {
		t.Fatalf("write MIDI input: %v", err)
	}

	var audioFound, midiFound bool
	var midiPacket audio.MIDIPacket
	wantGain := float32(math.Pow(10, -6.0/20.0))
	deadline = time.Now().Add(3 * time.Second)
	for !audioFound || !midiFound {
		if err := raw.udp.SetReadDeadline(deadline); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		n, _, err := raw.udp.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read timeline output (audio=%v midi=%v): %v", audioFound, midiFound, err)
		}
		if n < audio.HeaderSize {
			continue
		}
		switch audio.Media(readBuf[5]) {
		case audio.MediaAudio:
			if audioFound {
				continue
			}
			packet, err := audioCodec.DecodeAudioInto(decodeSamples, readBuf[:n], audioConn.StreamID)
			if err != nil {
				t.Fatalf("decode audio output: %v", err)
			}
			if packet.SamplePos != futurePos {
				continue
			}
			if packet.Sequence != uint32(futurePos/uint64(frames)) || packet.Frames != frames {
				t.Fatalf("audio timeline packet header = %+v, want samplePos=%d", packet, futurePos)
			}
			for i, sample := range packet.Samples {
				if math.Abs(float64(sample-wantGain)) > 1e-4 {
					t.Fatalf("audio timeline sample[%d] = %v, want %v", i, sample, wantGain)
				}
			}
			audioFound = true
		case audio.MediaMIDI:
			if midiFound {
				continue
			}
			packet, err := midiCodec.DecodeMIDI(readBuf[:n], midiConn.StreamID)
			if err != nil {
				t.Fatalf("decode MIDI output: %v", err)
			}
			if packet.SamplePos != futurePos {
				continue
			}
			midiPacket = packet
			midiFound = true
		default:
			t.Fatalf("unexpected output media %d", readBuf[5])
		}
	}
	if midiPacket.Sequence != 0 || midiPacket.SamplePos != futurePos || midiPacket.Frames != frames {
		t.Fatalf("MIDI timeline packet header = %+v, want samplePos=%d", midiPacket, futurePos)
	}
	if len(midiPacket.Events) != len(midiEvents) {
		t.Fatalf("MIDI timeline events = %+v, want %+v", midiPacket.Events, midiEvents)
	}
	for i, want := range midiEvents {
		got := midiPacket.Events[i]
		if got.FrameOffset != want.FrameOffset || !bytes.Equal(got.Data, want.Data) {
			t.Fatalf("MIDI timeline event %d = %+v, want %+v", i, got, want)
		}
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pwn310RawCloseSession(t, env, raw, session.SessionID, info.InstanceID,
		audioConn.ConnectionID, midiConn.ConnectionID)
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN310LoopbackMIDIOnlyAllFormats(t *testing.T) {
	requireLoopbackEnvironment(t)
	cases := []struct {
		name    string
		format  loopback.FixtureFormat
		variant string
	}{
		{name: "clap", format: loopback.FixtureFormatCLAP, variant: "gain-midi-only"},
		{name: "vst3", format: loopback.FixtureFormatVST3, variant: "gain-midi-only"},
		{name: "vst2", format: loopback.FixtureFormatVST2, variant: "plugin-midi-only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, err := loopback.BuildPluginFixture(tc.format, tc.variant)
			if err != nil {
				t.Fatalf("BuildPluginFixture: %v", err)
			}
			env := startPWN310Env(t, fx)
			c := env.newCtl(t, ctl.Options{})
			info := pwn310CreateInstance(t, c, fx, 0, 0)
			if info.Ports.MidiIn == 0 || info.Ports.MidiOut == 0 {
				t.Fatalf("MIDI-only instance ports = %+v, want MIDI in/out", info.Ports)
			}
			if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
				Media:           proto.MediaAudio,
				AudioIn:         1,
				AudioOut:        1,
				FramesPerPacket: 128,
				SampleRate:      fixture.SampleRate,
			}); err == nil {
				t.Fatal("audio connection to MIDI-only plugin succeeded")
			} else {
				var perr *proto.Error
				if !errors.As(err, &perr) || perr == nil || perr.Code != proto.ErrorCodePortNotFound {
					t.Fatalf("audio connection to MIDI-only plugin error = %v, want port_not_found", err)
				}
			}
			if c.ConnectionForMedia(proto.MediaAudio) != nil || c.ActiveStreamID() != 0 {
				t.Fatalf("state left after rejected audio connection: conn=%+v stream=%d",
					c.ConnectionForMedia(proto.MediaAudio), c.ActiveStreamID())
			}

			const frames = uint16(256)
			conn, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
				Media:            proto.MediaMIDI,
				FramesPerPacket:  frames,
				SampleRate:       fixture.SampleRate,
				MIDIInputEvents:  16,
				MIDIOutputEvents: 16,
			})
			if err != nil {
				t.Fatalf("CreateConnection MIDI: %v", err)
			}
			base := conn.StartSamplePos + 8*uint64(frames)
			want := []ctl.MIDIEvent{
				{SamplePos: base + 4, FrameOffset: 4, Data: []byte{0x90, 64, 90}},
				{SamplePos: base + 40, FrameOffset: 40, Data: []byte{0xF0, 0x7D, 0x04, 0xF7}},
			}
			if n, err := c.WriteMIDI([]ctl.MIDIEvent{
				{SamplePos: want[0].SamplePos, Data: want[0].Data},
				{SamplePos: want[1].SamplePos, Data: want[1].Data},
			}); err != nil || n != len(want) {
				t.Fatalf("WriteMIDI MIDI-only = (%d, %v), want (%d, nil)", n, err, len(want))
			}
			got := pwn310ReadMIDIEvents(t, c, len(want), 3*time.Second)
			pwn310AssertMIDIEvents(t, got, want)
			pwn310WaitMIDIStats(t, c, "MIDI-only stats", func(s ctl.MIDIStreamStats) bool {
				return s.SentPackets >= 1 && s.AcceptedPackets >= 1 && s.ReceivedEvents >= 2
			})
			pluginHostPID := pwn305WaitPluginHostPID(t, env)
			pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
		})
	}
}

func TestPWN310LoopbackAudioOnlyWithoutMIDIPorts(t *testing.T) {
	requireLoopbackEnvironment(t)
	// The format/vst2 gain fixture is audio-only and exposes no MIDI ports.
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatVST2, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	c := env.newCtl(t, ctl.Options{})
	info := pwn310CreateInstance(t, c, fx, 2, 2)
	if info.Ports.MidiIn != 0 || info.Ports.MidiOut != 0 {
		t.Fatalf("audio-only instance ports = %+v, want no MIDI ports", info.Ports)
	}
	if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:           proto.MediaMIDI,
		FramesPerPacket: 128,
		SampleRate:      fixture.SampleRate,
	}); err == nil {
		t.Fatal("MIDI connection to audio-only plugin succeeded")
	} else {
		var perr *proto.Error
		if !errors.As(err, &perr) || perr == nil || perr.Code != proto.ErrorCodePortNotFound {
			t.Fatalf("MIDI connection to audio-only plugin error = %v, want port_not_found", err)
		}
	}
	if c.ConnectionForMedia(proto.MediaMIDI) != nil || c.ActiveStreamID() != 0 {
		t.Fatalf("state left after rejected MIDI connection: conn=%+v stream=%d",
			c.ConnectionForMedia(proto.MediaMIDI), c.ActiveStreamID())
	}
	const frames = uint16(128)
	if _, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaAudio,
		AudioIn:          2,
		AudioOut:         2,
		FramesPerPacket:  frames,
		SampleRate:       fixture.SampleRate,
		InputRingFrames:  int(frames) * 32,
		OutputRingFrames: int(frames) * 32,
	}); err != nil {
		t.Fatalf("CreateConnection audio: %v", err)
	}
	const blocks = 16
	input := make([]float32, 2*int(frames)*blocks)
	stride := int(frames) * blocks
	for ch := 0; ch < 2; ch++ {
		for i := 0; i < stride; i++ {
			if ch == 0 {
				input[ch*stride+i] = 1
			} else {
				input[ch*stride+i] = -0.5
			}
		}
	}
	if n, err := c.WriteAudio(input); err != nil || n != stride {
		t.Fatalf("WriteAudio = (%d, %v), want (%d, nil)", n, err, stride)
	}
	pwn305WaitOutputConstant(t, c, 2, 2, frames, []float32{1, -0.5}, 1, 3*time.Second)
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pwn305CloseSessionAndCleanup(t, env, c, pluginHostPID)
}

func TestPWN310LoopbackInvalidMIDIPayloadsAndRecovery(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	defer raw.close()
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn310-invalid",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	const frames = uint16(1024)
	conn := pwn310RawCreateConnection(t, raw, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: frames,
	})
	pluginAddr := &net.UDPAddr{
		IP:   net.ParseIP(info.UDPEndpoint.Host),
		Port: int(info.UDPEndpoint.Port),
	}
	codecCfg := audio.DefaultMIDIConfig()
	codecCfg.FramesPerPacket = frames
	codec, err := audio.NewCodec(codecCfg)
	if err != nil {
		t.Fatalf("NewCodec MIDI: %v", err)
	}
	const validBlock = uint64(8)
	validPos := validBlock * uint64(frames)
	validEvents := []audio.MIDIEvent{{FrameOffset: 10, Data: []byte{0x90, 60, 100}}}
	valid := pwn310EncodeMIDI(t, codec, conn.StreamID, 0, validPos, frames, validEvents)
	writeRaw := func(data []byte) {
		t.Helper()
		if _, err := raw.udp.WriteToUDP(data, pluginAddr); err != nil {
			t.Fatalf("write invalid MIDI packet: %v", err)
		}
	}
	// Short/truncated payload, trailing data, out-of-range frameOffset,
	// event length mismatch, unknown stream, header payload > MTU and an
	// oversized datagram must all be discarded.
	writeRaw([]byte("not a midi packet"))
	writeRaw(append([]byte(nil), valid[:len(valid)-1]...))
	writeRaw(append(append([]byte(nil), valid...), 0x00))

	badOffset := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint16(badOffset[audio.HeaderSize:audio.HeaderSize+2], frames)
	writeRaw(badOffset)

	badLength := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint16(badLength[audio.HeaderSize+2:audio.HeaderSize+4], 4)
	writeRaw(badLength)

	unknownStream := pwn310EncodeMIDI(t, codec, conn.StreamID+100, 0, 0, frames, validEvents)
	writeRaw(unknownStream)

	tooLargePayload := append([]byte(nil), valid...)
	binary.LittleEndian.PutUint16(tooLargePayload[22:24], uint16(audio.MaxPayloadSize+1))
	writeRaw(tooLargePayload)

	huge := append([]byte(nil), valid...)
	huge = append(huge, make([]byte, audio.MaxPacketSize+64)...)
	writeRaw(huge)

	// A valid packet from an unannounced source must be dropped.
	rogue, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("bind rogue UDP peer: %v", err)
	}
	rogueRaw := pwn310EncodeMIDI(t, codec, conn.StreamID, 0, 0, frames, validEvents)
	if _, err := rogue.WriteToUDP(rogueRaw, pluginAddr); err != nil {
		_ = rogue.Close()
		t.Fatalf("write rogue MIDI packet: %v", err)
	}
	_ = rogue.Close()

	// The stream still accepts and processes a valid packet afterwards.
	writeRaw(valid)
	if err := raw.udp.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	readBuf := make([]byte, audio.MaxPacketSize+64)
	var got audio.MIDIPacket
	for {
		n, _, err := raw.udp.ReadFromUDP(readBuf)
		if err != nil {
			t.Fatalf("read MIDI output after invalid packets: %v", err)
		}
		if n < audio.HeaderSize || audio.Media(readBuf[5]) != audio.MediaMIDI {
			continue
		}
		packet, err := codec.DecodeMIDI(readBuf[:n], conn.StreamID)
		if err != nil {
			t.Fatalf("decode MIDI output: %v", err)
		}
		got = packet
		break
	}
	if got.Sequence != 0 || got.SamplePos != validPos || got.Frames != frames {
		t.Fatalf("recovered MIDI output header = %+v, want samplePos=%d", got, validPos)
	}
	if len(got.Events) != 1 || got.Events[0].FrameOffset != 10 ||
		!bytes.Equal(got.Events[0].Data, validEvents[0].Data) {
		t.Fatalf("recovered MIDI events = %+v, want %+v", got.Events, validEvents)
	}
	// No invalid packet may have produced an output packet.
	if err := raw.udp.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatalf("SetReadDeadline extra: %v", err)
	}
	if n, _, err := raw.udp.ReadFromUDP(readBuf); err == nil {
		var hdr audio.Header
		hdr.Media = audio.Media(readBuf[5])
		if n >= audio.HeaderSize {
			t.Fatalf("unexpected extra MIDI output packet (%d bytes, media=%d)", n, hdr.Media)
		}
		t.Fatalf("unexpected extra MIDI output packet (%d bytes)", n)
	} else {
		var netErr net.Error
		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Fatalf("extra read error = %v, want timeout", err)
		}
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pwn310RawCloseSession(t, env, raw, session.SessionID, info.InstanceID, conn.ConnectionID)
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN310LoopbackMIDIReorderDuplicateMissingAndRecovery(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	defer raw.close()
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn310-reorder",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	const frames = uint16(1024)
	conn := pwn310RawCreateConnection(t, raw, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: frames,
	})
	pluginAddr := &net.UDPAddr{
		IP:   net.ParseIP(info.UDPEndpoint.Host),
		Port: int(info.UDPEndpoint.Port),
	}
	codecCfg := audio.DefaultMIDIConfig()
	codecCfg.FramesPerPacket = frames
	codec, err := audio.NewCodec(codecCfg)
	if err != nil {
		t.Fatalf("NewCodec MIDI: %v", err)
	}
	send := func(seq uint32, block uint64, offset uint16, data []byte) {
		t.Helper()
		rawPacket := pwn310EncodeMIDI(t, codec, conn.StreamID, seq, block*uint64(frames), frames,
			[]audio.MIDIEvent{{FrameOffset: offset, Data: data}})
		if _, err := raw.udp.WriteToUDP(rawPacket, pluginAddr); err != nil {
			t.Fatalf("write MIDI input seq=%d: %v", seq, err)
		}
	}
	// Deliver reordered packets with duplicates and a missing block (seq 3)
	// in future blocks so all writes complete before the pump reaches them.
	const baseBlock = uint64(8)
	send(2, baseBlock+2, 7, []byte{0x90, 62, 100})
	send(0, baseBlock+0, 5, []byte{0x90, 60, 100})
	send(2, baseBlock+2, 7, []byte{0x90, 62, 100})
	send(1, baseBlock+1, 6, []byte{0xB0, 7, 64})
	send(0, baseBlock+0, 5, []byte{0x90, 60, 100})
	send(4, baseBlock+4, 8, []byte{0xF0, 0x7D, 0x01, 0xF7})

	readBuf := make([]byte, audio.MaxPacketSize+64)
	readPacket := func() audio.MIDIPacket {
		t.Helper()
		if err := raw.udp.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		for {
			n, _, err := raw.udp.ReadFromUDP(readBuf)
			if err != nil {
				t.Fatalf("read MIDI output: %v", err)
			}
			if n < audio.HeaderSize || audio.Media(readBuf[5]) != audio.MediaMIDI {
				continue
			}
			packet, err := codec.DecodeMIDI(readBuf[:n], conn.StreamID)
			if err != nil {
				t.Fatalf("decode MIDI output: %v", err)
			}
			return packet
		}
	}
	expected := []struct {
		seq    uint32
		block  uint64
		offset uint16
		data   []byte
	}{
		{seq: 0, block: baseBlock + 0, offset: 5, data: []byte{0x90, 60, 100}},
		{seq: 1, block: baseBlock + 1, offset: 6, data: []byte{0xB0, 7, 64}},
		{seq: 2, block: baseBlock + 2, offset: 7, data: []byte{0x90, 62, 100}},
		{seq: 3, block: baseBlock + 4, offset: 8, data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
	}
	for _, want := range expected {
		got := readPacket()
		if got.Sequence != want.seq || got.SamplePos != want.block*uint64(frames) || got.Frames != frames {
			t.Fatalf("reordered MIDI packet header = %+v, want seq=%d block=%d", got, want.seq, want.block)
		}
		if len(got.Events) != 1 || got.Events[0].FrameOffset != want.offset ||
			!bytes.Equal(got.Events[0].Data, want.data) {
			t.Fatalf("reordered MIDI packet seq=%d events = %+v, want offset=%d data=%x",
				want.seq, got.Events, want.offset, want.data)
		}
	}
	// A stale duplicate after processing must not replay, and the stream
	// continues with a later future packet.
	send(0, baseBlock+0, 5, []byte{0x90, 60, 100})
	const recoveryBlock = baseBlock + 16
	send(16, recoveryBlock, 9, []byte{0x80, 60, 0})
	got := readPacket()
	if got.Sequence != 4 || got.SamplePos != recoveryBlock*uint64(frames) || got.Frames != frames {
		t.Fatalf("post-stale MIDI packet header = %+v, want seq=4 block=%d", got, recoveryBlock)
	}
	if len(got.Events) != 1 || got.Events[0].FrameOffset != 9 || !bytes.Equal(got.Events[0].Data, []byte{0x80, 60, 0}) {
		t.Fatalf("post-stale MIDI packet events = %+v", got.Events)
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pwn310RawCloseSession(t, env, raw, session.SessionID, info.InstanceID, conn.ConnectionID)
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN310LoopbackMIDIClientDisconnectCleansUp(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn310-disconnect",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	pwn310RawCreateConnection(t, raw, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
	})
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	if err := loopback.WaitUDPPortBound(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port not bound before disconnect: %v", err)
	}
	_ = raw.udp.Close()
	_ = raw.conn.Close()
	if err := loopback.WaitProcessGone(pluginHostPID, 5*time.Second); err != nil {
		t.Fatalf("plugin host remained after MIDI client disconnect: %v", err)
	}
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN310LoopbackMIDIPluginHostCrash(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	events := make(chan *proto.Message, 32)
	c := env.newCtl(t, ctl.Options{
		Events: func(msg *proto.Message) {
			select {
			case events <- msg:
			default:
			}
		},
	})
	info := pwn310CreateInstance(t, c, fx, 2, 2)
	connInfo, err := c.CreateConnection(context.Background(), ctl.StreamConfig{
		Media:            proto.MediaMIDI,
		FramesPerPacket:  512,
		SampleRate:       fixture.SampleRate,
		MIDIInputEvents:  16,
		MIDIOutputEvents: 16,
	})
	if err != nil {
		t.Fatalf("CreateConnection MIDI: %v", err)
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	if err := loopback.WaitUDPPortBound(env.pluginHostPort, 3*time.Second); err != nil {
		t.Fatalf("plugin host UDP port not bound before crash: %v", err)
	}
	if err := syscall.Kill(pluginHostPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill plugin host %d: %v", pluginHostPID, err)
	}

	var streamFailed *proto.EventStreamState
	var instanceLost *proto.EventInstanceLost
	var failure error
	eventDeadline := time.After(5 * time.Second)
	for streamFailed == nil || instanceLost == nil || failure == nil {
		select {
		case msg := <-events:
			if msg == nil {
				continue
			}
			switch msg.Type {
			case proto.TypeEventStreamState:
				if payload, ok := msg.Payload.(*proto.EventStreamState); ok && payload != nil &&
					payload.StreamID == connInfo.StreamID && payload.State == proto.StreamFailed {
					streamFailed = payload
				}
			case proto.TypeEventInstanceLost:
				if payload, ok := msg.Payload.(*proto.EventInstanceLost); ok && payload != nil &&
					payload.InstanceID == info.InstanceID {
					instanceLost = payload
				}
			}
		case err := <-c.Failures():
			failure = err
		case <-eventDeadline:
			t.Fatalf("timed out waiting for MIDI crash events: stream=%v instance=%v failure=%v",
				streamFailed, instanceLost, failure)
		}
	}
	if streamFailed.Error == nil || streamFailed.Error.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("event.stream_state error = %#v, want node_unavailable", streamFailed.Error)
	}
	if instanceLost.Code != proto.ErrorCodeNodeUnavailable || strings.TrimSpace(instanceLost.Message) == "" {
		t.Fatalf("event.instance_lost = %#v, want node_unavailable with message", instanceLost)
	}
	var failureErr *proto.Error
	if !errors.As(failure, &failureErr) || failureErr == nil || failureErr.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("control client failure = %v, want node_unavailable", failure)
	}
	if err := loopback.WaitFor("control client MIDI stream cleared after crash", 3*time.Second, func() bool {
		return c.ActiveStreamIDForMedia(proto.MediaMIDI) == 0 && c.ActiveStreamID() == 0
	}); err != nil {
		t.Fatalf("control client MIDI stream after crash: %v", err)
	}
	if err := c.Cleanup(); err != nil {
		t.Fatalf("control client cleanup after crash: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("control client close after crash: %v", err)
	}
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}

func TestPWN310LoopbackMIDIPortNotFoundValidation(t *testing.T) {
	requireLoopbackEnvironment(t)
	fx, err := loopback.BuildPluginFixture(loopback.FixtureFormatCLAP, "gain")
	if err != nil {
		t.Fatalf("BuildPluginFixture: %v", err)
	}
	env := startPWN310Env(t, fx)
	raw := pwn305StartRawCtl(t, env)
	defer raw.close()
	session := pwn305RawRequest(t, raw.conn, proto.TypeSessionCreate, "", &proto.SessionCreate{
		SampleRate: fixture.SampleRate,
		Name:       "pwn310-port-validation",
	}).Result.(*proto.SessionCreated)
	info := pwn305RawCreateInstance(t, raw, session.SessionID, fx)
	// Direction-specific port selection is validated against the instance.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	msg, err := raw.conn.Request(ctx, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID, Port: "midi_in"},
		Media:           proto.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
	})
	if err != nil {
		t.Fatalf("MIDI midi_in connection.create: %v", err)
	}
	conn, ok := msg.Result.(*proto.ConnectionInfo)
	if !ok || conn == nil || conn.StreamID == 0 {
		t.Fatalf("MIDI midi_in connection result = %#v", msg.Result)
	}
	if _, err := raw.conn.Request(ctx, proto.TypeConnectionCreate, session.SessionID, &proto.ConnectionCreate{
		Source:          proto.EndpointRef{NodeID: raw.nodeID},
		Destination:     proto.EndpointRef{InstanceID: info.InstanceID},
		Media:           proto.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
	}); err == nil {
		t.Fatal("duplicate MIDI connection succeeded")
	} else {
		var perr *proto.Error
		if !errors.As(err, &perr) || perr == nil || perr.Code != proto.ErrorCodeConnectionConflict {
			t.Fatalf("duplicate MIDI connection error = %v, want connection_conflict", err)
		}
	}
	pluginHostPID := pwn305WaitPluginHostPID(t, env)
	pwn310RawCloseSession(t, env, raw, session.SessionID, info.InstanceID, conn.ConnectionID)
	pwn305AssertAgentCleanup(t, env, pluginHostPID)
	pwn305TerminateEnv(t, env)
}
