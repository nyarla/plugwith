package pwnetpluginhost

import (
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN307PluginHostAudioAndMIDIStreamsShareEndpoint(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startPluginHostTestSessionWithOptions(t, cfg, Options{
		PID:                4242,
		streamReorderDelay: 100 * time.Millisecond,
	})
	createMsg := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	info, ok := createMsg.Result.(*pluginhost.InstanceInfo)
	if !ok || info == nil || info.MidiIn != 1 || info.MidiOut != 1 {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}
	session.expectSuccess(pluginhost.TypeParamSet, &pluginhost.ParamSet{ParameterID: "id:1", Value: 0.35})

	const audioID, midiID uint64 = 701, 702
	openAudio := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        audioID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	audioOpened, ok := openAudio.Result.(*pluginhost.StreamOpenResult)
	if !ok || audioOpened == nil || audioOpened.UDPEndpoint == nil {
		t.Fatalf("audio stream.open result = %#v", openAudio.Result)
	}
	openMIDI := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        midiID,
		Media:           pluginhost.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	})
	midiOpened, ok := openMIDI.Result.(*pluginhost.StreamOpenResult)
	if !ok || midiOpened == nil || midiOpened.UDPEndpoint == nil {
		t.Fatalf("MIDI stream.open result = %#v", openMIDI.Result)
	}
	if *midiOpened.UDPEndpoint != *audioOpened.UDPEndpoint {
		t.Fatalf("MIDI endpoint = %+v, want shared audio endpoint %+v", midiOpened.UDPEndpoint, audioOpened.UDPEndpoint)
	}

	// Same media and duplicate stream IDs are rejected with connection_conflict.
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 703, Media: pluginhost.MediaAudio,
		Channels: uint16(fixture.Channels), SampleRate: fixture.SampleRate, FramesPerPacket: 128,
	}, proto.ErrorCodeConnectionConflict)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 704, Media: pluginhost.MediaMIDI,
		SampleRate: fixture.SampleRate, FramesPerPacket: 128,
	}, proto.ErrorCodeConnectionConflict)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: midiID, Media: pluginhost.MediaAudio,
		Channels: uint16(fixture.Channels), SampleRate: fixture.SampleRate, FramesPerPacket: 128,
	}, proto.ErrorCodeConnectionConflict)

	audioStart := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: audioID})
	if started, ok := audioStart.Result.(*pluginhost.StreamStartResult); !ok || started == nil || started.StartSamplePos != 0 {
		t.Fatalf("audio stream.start result = %#v", audioStart.Result)
	}
	midiStart := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: midiID})
	if started, ok := midiStart.Result.(*pluginhost.StreamStartResult); !ok || started == nil ||
		started.StartSamplePos%uint64(fixture.FramesPerPacket) != 0 {
		t.Fatalf("MIDI stream.start result = %#v", midiStart.Result)
	}

	audioPeer := newTestUDPPeer(t)
	midiPeer := newTestUDPPeer(t)
	addr := pluginHostUDPAddr(t, audioOpened.UDPEndpoint)
	midiCodec := audio.DefaultMIDICodec()
	midiPacket, err := midiCodec.EncodeMIDI(audio.MIDIPacket{
		StreamID:  midiID,
		Sequence:  0,
		SamplePos: 0,
		Frames:    uint16(fixture.FramesPerPacket),
		Events:    []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 60, 100}}},
	})
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	if _, err := midiPeer.WriteToUDP(midiPacket, addr); err != nil {
		t.Fatalf("write MIDI packet: %v", err)
	}

	audioCodec := audio.DefaultCodec()
	input, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock: %v", err)
	}
	audioPacket, err := audioCodec.EncodeAudio(audio.AudioPacket{
		StreamID:  audioID,
		Sequence:  0,
		SamplePos: 0,
		Frames:    uint16(fixture.FramesPerPacket),
		Samples:   input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	if _, err := audioPeer.WriteToUDP(audioPacket, addr); err != nil {
		t.Fatalf("write audio packet: %v", err)
	}
	if err := audioPeer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	readBuf := make([]byte, audio.MaxPacketSize+64)
	n, from, err := audioPeer.ReadFromUDP(readBuf)
	if err != nil {
		t.Fatalf("read audio response: %v", err)
	}
	if from.Port != int(audioOpened.UDPEndpoint.Port) {
		t.Fatalf("audio response source port = %d, want %d", from.Port, audioOpened.UDPEndpoint.Port)
	}
	response, err := audioCodec.DecodeAudio(readBuf[:n], audioID)
	if err != nil {
		t.Fatalf("DecodeAudio response: %v", err)
	}
	if response.Sequence != 0 || response.SamplePos != 0 {
		t.Fatalf("audio response = %+v", response)
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	want, err := golden.Block(0)
	if err != nil {
		t.Fatalf("golden.Block(0): %v", err)
	}
	if err := fixture.CompareSamples(response.Samples, want); err != nil {
		t.Fatalf("audio response after interleaved MIDI packet: %v", err)
	}

	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: midiID})
	// Closing MIDI must keep the shared socket bound for the active audio stream.
	if probe, err := net.ListenUDP("udp", addr); err == nil {
		_ = probe.Close()
		t.Fatal("shared UDP socket was closed while audio stream was still open")
	}
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: audioID})
	probe, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("UDP socket not released after closing both streams: %v", err)
	}
	_ = probe.Close()
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPWN307PluginHostMIDICloseKeepsAudioProcessing(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build gain fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	state, instance, codec := pwn303NewState(t, path, uint16(fixture.FramesPerPacket), clock, pwn303SendHook(packets))
	if _, perr := instance.SetParam(nil, "id:1", 0.35); perr != nil {
		t.Fatalf("SetParam: %v", perr)
	}
	audioPeer := newTestUDPPeer(t)
	audioPort := audioPeer.LocalAddr().(*net.UDPAddr).Port
	const audioID, midiID uint64 = 711, 712
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        audioID,
		Media:           pluginhost.MediaAudio,
		Channels:        uint16(fixture.Channels),
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: uint16(audioPort)},
	}); perr != nil {
		t.Fatalf("open audio stream: %v", perr)
	}
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        midiID,
		Media:           pluginhost.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: uint16(fixture.FramesPerPacket),
	}); perr != nil {
		t.Fatalf("open MIDI stream: %v", perr)
	}
	if _, perr := state.startStream(audioID); perr != nil {
		t.Fatalf("start audio stream: %v", perr)
	}
	if _, perr := state.startStream(midiID); perr != nil {
		t.Fatalf("start MIDI stream: %v", perr)
	}

	input, err := fixture.InputBlock(0)
	if err != nil {
		t.Fatalf("InputBlock: %v", err)
	}
	packet, err := codec.EncodeAudio(audio.AudioPacket{
		StreamID: audioID, Sequence: 0, SamplePos: 0,
		Frames: uint16(fixture.FramesPerPacket), Samples: input,
	})
	if err != nil {
		t.Fatalf("EncodeAudio: %v", err)
	}
	addr := pluginHostUDPAddr(t, state.endpoint)
	if _, err := audioPeer.WriteToUDP(packet, addr); err != nil {
		t.Fatalf("write audio input: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for state.audioStream(audioID).Stats().Accepted < 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if state.audioStream(audioID).Stats().Accepted != 1 {
		t.Fatalf("audio stream did not accept input: %+v", state.audioStream(audioID).Stats())
	}
	clock.advanceToNextTimer(t)
	_ = pwn303WaitPacket(t, packets)

	if _, perr := state.closeStreamByID(midiID, "midi done"); perr != nil {
		t.Fatalf("close MIDI stream: %v", perr)
	}
	clock.advanceToNextTimer(t)
	captured := pwn303WaitPacket(t, packets)
	decoded, err := codec.DecodeAudio(captured.data, audioID)
	if err != nil {
		t.Fatalf("audio packet after MIDI close: %v", err)
	}
	if decoded.Sequence != 1 || decoded.SamplePos != uint64(fixture.FramesPerPacket) {
		t.Fatalf("audio packet after MIDI close = %+v", decoded)
	}
	if probe, err := net.ListenUDP("udp", addr); err == nil {
		_ = probe.Close()
		t.Fatal("UDP socket closed after closing MIDI while audio still active")
	}
	if _, perr := state.closeStreamByID(audioID, "audio done"); perr != nil {
		t.Fatalf("close audio stream: %v", perr)
	}
	probe, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("UDP socket not released after closing audio: %v", err)
	}
	_ = probe.Close()
}

func TestPWN307PluginHostMIDIOnlyAndRejections(t *testing.T) {
	requireNativeFixture(t)
	t.Run("midi only plugin", func(t *testing.T) {
		path, err := clapfixture.BuildVariant("gain-midi-only")
		if err != nil {
			t.Fatalf("build MIDI-only fixture: %v", err)
		}
		cfg := pluginTestConfig(t, path)
		session, _ := startPluginHostTestSession(t, cfg)
		createMsg := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
		info, ok := createMsg.Result.(*pluginhost.InstanceInfo)
		if !ok || info == nil || info.Inputs != 0 || info.Outputs != 0 ||
			info.MidiIn != 1 || info.MidiOut != 1 {
			t.Fatalf("MIDI-only instance info = %#v", createMsg.Result)
		}
		session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
			StreamID: 720, Media: pluginhost.MediaAudio,
			Channels: 2, SampleRate: fixture.SampleRate, FramesPerPacket: 128,
		}, proto.ErrorCodePortNotFound)
		session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
			StreamID: 721, Media: pluginhost.MediaMIDI,
			SampleRate: 44100, FramesPerPacket: 128,
		}, proto.ErrorCodeSampleRateMismatch)
		openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
			StreamID: 722, Media: pluginhost.MediaMIDI,
			SampleRate: fixture.SampleRate, FramesPerPacket: 128,
		})
		opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
		if !ok || opened == nil || opened.UDPEndpoint == nil {
			t.Fatalf("MIDI stream.open result = %#v", openMsg.Result)
		}
		startMsg := session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: 722})
		if started, ok := startMsg.Result.(*pluginhost.StreamStartResult); !ok || started == nil || started.StartSamplePos != 0 {
			t.Fatalf("MIDI stream.start result = %#v", startMsg.Result)
		}
		session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: 722})
		addr := pluginHostUDPAddr(t, opened.UDPEndpoint)
		probe, err := net.ListenUDP("udp", addr)
		if err != nil {
			t.Fatalf("UDP socket not released after MIDI-only stream close: %v", err)
		}
		_ = probe.Close()
		session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
		if err := session.waitExit(); err != nil {
			t.Fatalf("Run after shutdown: %v", err)
		}
	})

	t.Run("plugin without MIDI ports", func(t *testing.T) {
		path, err := vst2fixture.Gain()
		if err != nil {
			t.Fatalf("build VST2 gain fixture: %v", err)
		}
		cfg := pluginTestConfig(t, path)
		session, _ := startPluginHostTestSession(t, cfg)
		createMsg := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
		info, ok := createMsg.Result.(*pluginhost.InstanceInfo)
		if !ok || info == nil || info.MidiIn != 0 || info.MidiOut != 0 {
			t.Fatalf("no-MIDI instance info = %#v", createMsg.Result)
		}
		session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
			StreamID: 730, Media: pluginhost.MediaMIDI,
			SampleRate: fixture.SampleRate, FramesPerPacket: 128,
		}, proto.ErrorCodePortNotFound)
		session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
		if err := session.waitExit(); err != nil {
			t.Fatalf("Run after shutdown: %v", err)
		}
	})
}

func TestPWN307PluginHostDestroyClosesBothStreams(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startPluginHostTestSession(t, cfg)
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	audioOpen := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 741, Media: pluginhost.MediaAudio,
		Channels: uint16(fixture.Channels), SampleRate: fixture.SampleRate, FramesPerPacket: 128,
	})
	opened, ok := audioOpen.Result.(*pluginhost.StreamOpenResult)
	if !ok || opened == nil || opened.UDPEndpoint == nil {
		t.Fatalf("audio stream.open result = %#v", audioOpen.Result)
	}
	session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 742, Media: pluginhost.MediaMIDI,
		SampleRate: fixture.SampleRate, FramesPerPacket: 128,
	})
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: 741})
	session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: 742})
	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
	addr := pluginHostUDPAddr(t, opened.UDPEndpoint)
	probe, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("UDP socket not released after instance.destroy with both streams: %v", err)
	}
	_ = probe.Close()
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}
