package pwnetpluginhost

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
)

func pwn308NewStateWithConfig(t *testing.T, cfg config.PluginHostConfig, clock *fakeStreamClock, hook func([]byte, *net.UDPAddr) error) (*runtimeState, *PluginInstance, *audio.Codec) {
	t.Helper()
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("pluginHostAudioConfig: %v", err)
	}
	codec, err := audio.NewCodec(audioCfg)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("audio.NewCodec: %v", err)
	}
	state := &runtimeState{
		cfg:            cfg,
		audioCfg:       audioCfg,
		instance:       instance,
		streamClock:    clock,
		streamSendHook: hook,
	}
	t.Cleanup(func() {
		if err := state.closeStream(); err != nil {
			t.Errorf("closeStream: %v", err)
		}
		if err := state.closeSocket(); err != nil {
			t.Errorf("closeSocket: %v", err)
		}
		if err := instance.Close(); err != nil {
			t.Errorf("instance.Close: %v", err)
		}
	})
	return state, instance, codec
}

func pwn308MIDICodec(t *testing.T, frames uint16) *audio.Codec {
	t.Helper()
	cfg := audio.DefaultMIDIConfig()
	cfg.SampleRate = fixture.SampleRate
	cfg.FramesPerPacket = frames
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("audio.NewCodec(MIDI): %v", err)
	}
	return codec
}

func pwn308EncodeMIDI(t *testing.T, codec *audio.Codec, streamID uint64, sequence uint32, samplePos uint64, frames uint16, events []audio.MIDIEvent) []byte {
	t.Helper()
	data, err := codec.EncodeMIDI(audio.MIDIPacket{
		StreamID:  streamID,
		Sequence:  sequence,
		SamplePos: samplePos,
		Frames:    frames,
		Events:    events,
	})
	if err != nil {
		t.Fatalf("EncodeMIDI: %v", err)
	}
	return data
}

func pwn308WaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func pwn308ReadMIDIOutput(t *testing.T, packets <-chan pwn303CapturedPacket, codec *audio.Codec, streamID uint64) audio.MIDIPacket {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case captured := <-packets:
			packet, err := codec.DecodeMIDI(captured.data, streamID)
			if err == nil {
				return packet
			}
		case <-deadline:
			t.Fatal("timed out waiting for MIDI output packet")
			return audio.MIDIPacket{}
		}
	}
}

func pwn308AssertEvents(t *testing.T, got, want []audio.MIDIEvent) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("MIDI events = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].FrameOffset != want[i].FrameOffset || !bytes.Equal(got[i].Data, want[i].Data) {
			t.Fatalf("MIDI event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestPWN308AudioAndMIDIMIDIInputOutputOffsets(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	state, _, _ := pwn303NewState(t, path, 128, clock, pwn303SendHook(packets))
	peer := newTestUDPPeer(t)
	peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	const audioID, midiID uint64 = 501, 502
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        audioID,
		Media:           pluginhost.MediaAudio,
		Channels:        2,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
	}); perr != nil {
		t.Fatalf("open audio stream: %v", perr)
	}
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        midiID,
		Media:           pluginhost.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
	}); perr != nil {
		t.Fatalf("open MIDI stream: %v", perr)
	}
	audioStarted, perr := state.startStream(audioID)
	if perr != nil || audioStarted.StartSamplePos != 0 {
		t.Fatalf("start audio stream = %+v / %v", audioStarted, perr)
	}
	midiStarted, perr := state.startStream(midiID)
	if perr != nil || midiStarted.StartSamplePos != 0 {
		t.Fatalf("start MIDI stream = %+v / %v", midiStarted, perr)
	}
	codec := pwn308MIDICodec(t, 128)
	wantEvents := []audio.MIDIEvent{
		{FrameOffset: 5, Data: []byte{0x90, 60, 100}},
		{FrameOffset: 100, Data: []byte{0xB0, 7, 64}},
	}
	input := pwn308EncodeMIDI(t, codec, midiID, 0, 0, 128, wantEvents)
	target := pluginHostUDPAddr(t, state.endpoint)
	if _, err := peer.WriteToUDP(input, target); err != nil {
		t.Fatalf("write MIDI input: %v", err)
	}
	midiStream := state.midiStream(midiID)
	pwn308WaitFor(t, "MIDI input accepted", func() bool { return midiStream.Stats().Accepted == 1 })
	clock.advanceToNextTimer(t)
	got := pwn308ReadMIDIOutput(t, packets, codec, midiID)
	if got.StreamID != midiID || got.Sequence != 0 || got.SamplePos != 0 || got.Frames != 128 {
		t.Fatalf("MIDI output header = %+v", got)
	}
	pwn308AssertEvents(t, got.Events, wantEvents)
	pwn308WaitFor(t, "MIDI output stats", func() bool { return midiStream.Stats().OutputPackets == 1 })
	stats := midiStream.Stats()
	if stats.Received != 1 || stats.Accepted != 1 || stats.MIDIInputEvents != 2 ||
		stats.MIDIOutputEvents != 2 || stats.Processed != 1 || stats.Dropped != 0 {
		t.Fatalf("MIDI stream stats = %+v", stats)
	}
}

func TestPWN308MIDIOnlyPumpAllFormats(t *testing.T) {
	requireNativeFormatFixtures(t)
	cases := []struct {
		format  string
		variant string
		path    func() (string, error)
	}{
		{format: "clap", path: func() (string, error) { return clapfixture.BuildVariant("gain-midi-only") }},
		{format: "vst3", path: func() (string, error) { return vst3fixture.BuildVariant("gain-midi-only") }},
		{format: "vst2", path: func() (string, error) { return vst2fixture.BuildVariant("plugin-midi-only") }},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			path, err := tc.path()
			if err != nil {
				t.Fatalf("build %s MIDI-only fixture: %v", tc.format, err)
			}
			clock := newFakeStreamClock()
			packets := make(chan pwn303CapturedPacket, 16)
			cfg := pluginTestConfig(t, path)
			cfg.PluginFormat = tc.format
			cfg.Audio.FramesPerPacket = 128
			state, _, _ := pwn308NewStateWithConfig(t, cfg, clock, pwn303SendHook(packets))
			peer := newTestUDPPeer(t)
			peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
			const midiID uint64 = 511
			if _, perr := state.openStream(&pluginhost.StreamOpen{
				StreamID:        midiID,
				Media:           pluginhost.MediaMIDI,
				SampleRate:      fixture.SampleRate,
				FramesPerPacket: 128,
				SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
			}); perr != nil {
				t.Fatalf("open MIDI stream: %v", perr)
			}
			started, perr := state.startStream(midiID)
			if perr != nil || started.StartSamplePos != 0 {
				t.Fatalf("start MIDI stream = %+v / %v", started, perr)
			}
			codec := pwn308MIDICodec(t, 128)
			midiStream := state.midiStream(midiID)
			target := pluginHostUDPAddr(t, state.endpoint)
			wantFirst := []audio.MIDIEvent{
				{FrameOffset: 3, Data: []byte{0x90, 64, 90}},
				{FrameOffset: 40, Data: []byte{0xF0, 0x7D, 0x01, 0x02, 0xF7}},
			}
			first := pwn308EncodeMIDI(t, codec, midiID, 0, 0, 128, wantFirst)
			if _, err := peer.WriteToUDP(first, target); err != nil {
				t.Fatalf("write first MIDI input: %v", err)
			}
			pwn308WaitFor(t, "first MIDI input accepted", func() bool { return midiStream.Stats().Accepted == 1 })
			clock.advanceToNextTimer(t)
			gotFirst := pwn308ReadMIDIOutput(t, packets, codec, midiID)
			if gotFirst.Sequence != 0 || gotFirst.SamplePos != 0 || gotFirst.Frames != 128 {
				t.Fatalf("first MIDI output header = %+v", gotFirst)
			}
			pwn308AssertEvents(t, gotFirst.Events, wantFirst)

			wantSecond := []audio.MIDIEvent{{FrameOffset: 1, Data: []byte{0x80, 64, 0}}}
			second := pwn308EncodeMIDI(t, codec, midiID, 1, 128, 128, wantSecond)
			if _, err := peer.WriteToUDP(second, target); err != nil {
				t.Fatalf("write second MIDI input: %v", err)
			}
			pwn308WaitFor(t, "second MIDI input accepted", func() bool { return midiStream.Stats().Accepted == 2 })
			clock.advanceToNextTimer(t)
			gotSecond := pwn308ReadMIDIOutput(t, packets, codec, midiID)
			if gotSecond.Sequence != 1 || gotSecond.SamplePos != 128 || gotSecond.Frames != 128 {
				t.Fatalf("second MIDI output header = %+v", gotSecond)
			}
			pwn308AssertEvents(t, gotSecond.Events, wantSecond)
			pwn308WaitFor(t, "second MIDI output stats", func() bool { return midiStream.Stats().OutputPackets == 2 })
			stats := midiStream.Stats()
			if stats.Processed != 2 || stats.MIDIInputEvents != 3 || stats.MIDIOutputEvents != 3 ||
				stats.Lost != 0 || stats.Stale != 0 {
				t.Fatalf("MIDI-only stats = %+v", stats)
			}
		})
	}
}

func TestPWN308AudioAndMIDIDifferentFramesAndPumpSplit(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	// Instance block size 64 splits both 128-frame audio blocks into two chunks.
	state, _, _ := pwn303NewState(t, path, 64, clock, pwn303SendHook(packets))
	peer := newTestUDPPeer(t)
	peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	const audioID, midiID uint64 = 521, 522
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        audioID,
		Media:           pluginhost.MediaAudio,
		Channels:        2,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
	}); perr != nil {
		t.Fatalf("open audio stream: %v", perr)
	}
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        midiID,
		Media:           pluginhost.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 256,
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
	}); perr != nil {
		t.Fatalf("open MIDI stream: %v", perr)
	}
	if _, perr := state.startStream(audioID); perr != nil {
		t.Fatalf("start audio stream: %v", perr)
	}
	if _, perr := state.startStream(midiID); perr != nil {
		t.Fatalf("start MIDI stream: %v", perr)
	}
	codec := pwn308MIDICodec(t, 256)
	midiStream := state.midiStream(midiID)
	target := pluginHostUDPAddr(t, state.endpoint)
	want := []audio.MIDIEvent{
		{FrameOffset: 10, Data: []byte{0x90, 60, 100}},
		{FrameOffset: 70, Data: []byte{0x90, 62, 100}},
		{FrameOffset: 150, Data: []byte{0x90, 64, 100}},
	}
	input := pwn308EncodeMIDI(t, codec, midiID, 0, 0, 256, want)
	if _, err := peer.WriteToUDP(input, target); err != nil {
		t.Fatalf("write MIDI input: %v", err)
	}
	pwn308WaitFor(t, "MIDI input accepted", func() bool { return midiStream.Stats().Accepted == 1 })
	// First audio pump block [0,128): MIDI block [0,256) is not complete yet,
	// so no MIDI packet may be sent after the first tick.
	clock.advanceToNextTimer(t)
	pwn308WaitFor(t, "first audio pump tick", func() bool { return midiStream.Stats().Processed == 1 })
	select {
	case pkt := <-packets:
		t.Fatalf("unexpected MIDI packet before MIDI block completed: %d bytes", len(pkt.data))
	case <-time.After(50 * time.Millisecond):
	}
	// Second audio pump block [128,256) completes the MIDI block and flushes
	// all events with offsets relative to samplePos 0.
	clock.advanceToNextTimer(t)
	got := pwn308ReadMIDIOutput(t, packets, codec, midiID)
	if got.Sequence != 0 || got.SamplePos != 0 || got.Frames != 256 {
		t.Fatalf("MIDI output header = %+v", got)
	}
	pwn308AssertEvents(t, got.Events, want)
	pwn308WaitFor(t, "MIDI output sent", func() bool { return midiStream.Stats().OutputPackets == 1 })
	if audioStream := state.audioStream(audioID); audioStream.Stats().Processed != 2 {
		t.Fatalf("audio stream stats = %+v, want processed=2", audioStream.Stats())
	}
}

func TestPWN308MIDIOutputSmallerFramesMultiplePackets(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	state, _, _ := pwn303NewState(t, path, 128, clock, pwn303SendHook(packets))
	peer := newTestUDPPeer(t)
	peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	const audioID, midiID uint64 = 561, 562
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID: audioID, Media: pluginhost.MediaAudio,
		Channels: 2, SampleRate: fixture.SampleRate, FramesPerPacket: 128,
	}); perr != nil {
		t.Fatalf("open audio stream: %v", perr)
	}
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID: midiID, Media: pluginhost.MediaMIDI,
		SampleRate: fixture.SampleRate, FramesPerPacket: 64,
		SendEndpoint: &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
	}); perr != nil {
		t.Fatalf("open MIDI stream: %v", perr)
	}
	if _, perr := state.startStream(audioID); perr != nil {
		t.Fatalf("start audio stream: %v", perr)
	}
	if _, perr := state.startStream(midiID); perr != nil {
		t.Fatalf("start MIDI stream: %v", perr)
	}
	codec := pwn308MIDICodec(t, 64)
	stream := state.midiStream(midiID)
	target := pluginHostUDPAddr(t, state.endpoint)
	first := pwn308EncodeMIDI(t, codec, midiID, 0, 0, 64, []audio.MIDIEvent{{FrameOffset: 10, Data: []byte{0x90, 60, 1}}})
	second := pwn308EncodeMIDI(t, codec, midiID, 1, 64, 64, []audio.MIDIEvent{{FrameOffset: 5, Data: []byte{0x90, 61, 1}}})
	if _, err := peer.WriteToUDP(first, target); err != nil {
		t.Fatalf("write first MIDI input: %v", err)
	}
	if _, err := peer.WriteToUDP(second, target); err != nil {
		t.Fatalf("write second MIDI input: %v", err)
	}
	pwn308WaitFor(t, "both MIDI inputs accepted", func() bool { return stream.Stats().Accepted == 2 })
	clock.advanceToNextTimer(t)
	gotFirst := pwn308ReadMIDIOutput(t, packets, codec, midiID)
	gotSecond := pwn308ReadMIDIOutput(t, packets, codec, midiID)
	if gotFirst.Sequence != 0 || gotFirst.SamplePos != 0 || gotFirst.Frames != 64 {
		t.Fatalf("first MIDI output header = %+v", gotFirst)
	}
	if gotSecond.Sequence != 1 || gotSecond.SamplePos != 64 || gotSecond.Frames != 64 {
		t.Fatalf("second MIDI output header = %+v", gotSecond)
	}
	pwn308AssertEvents(t, gotFirst.Events, []audio.MIDIEvent{{FrameOffset: 10, Data: []byte{0x90, 60, 1}}})
	pwn308AssertEvents(t, gotSecond.Events, []audio.MIDIEvent{{FrameOffset: 5, Data: []byte{0x90, 61, 1}}})
}

func TestPWN308MIDIOnlyStreamOnAudioCapablePlugin(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build CLAP gain fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 16)
	state, _, _ := pwn303NewState(t, path, 128, clock, pwn303SendHook(packets))
	peer := newTestUDPPeer(t)
	peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	const midiID uint64 = 531
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID:        midiID,
		Media:           pluginhost.MediaMIDI,
		SampleRate:      fixture.SampleRate,
		FramesPerPacket: 128,
		SendEndpoint:    &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
	}); perr != nil {
		t.Fatalf("open MIDI stream: %v", perr)
	}
	if _, perr := state.startStream(midiID); perr != nil {
		t.Fatalf("start MIDI stream: %v", perr)
	}
	codec := pwn308MIDICodec(t, 128)
	midiStream := state.midiStream(midiID)
	target := pluginHostUDPAddr(t, state.endpoint)
	want := []audio.MIDIEvent{{FrameOffset: 7, Data: []byte{0x90, 67, 80}}}
	input := pwn308EncodeMIDI(t, codec, midiID, 0, 0, 128, want)
	if _, err := peer.WriteToUDP(input, target); err != nil {
		t.Fatalf("write MIDI input: %v", err)
	}
	pwn308WaitFor(t, "MIDI input accepted", func() bool { return midiStream.Stats().Accepted == 1 })
	clock.advanceToNextTimer(t)
	got := pwn308ReadMIDIOutput(t, packets, codec, midiID)
	pwn308AssertEvents(t, got.Events, want)
	if got.Sequence != 0 || got.SamplePos != 0 {
		t.Fatalf("MIDI output header = %+v", got)
	}
}

func TestPWN308MIDIReceiveReorderDuplicateStaleMissingAndOverflow(t *testing.T) {
	newStream := func(t *testing.T, capacity int) (*pluginHostMIDIStream, *audio.Codec) {
		t.Helper()
		cfg := audio.DefaultMIDIConfig()
		cfg.SampleRate = fixture.SampleRate
		cfg.FramesPerPacket = 128
		codec, err := audio.NewCodec(cfg)
		if err != nil {
			t.Fatalf("audio.NewCodec: %v", err)
		}
		stream := newPluginHostMIDIStream(pluginHostMIDIStreamOptions{
			streamID:        1,
			codec:           codec,
			config:          cfg,
			receiveCapacity: capacity,
		})
		if err := stream.Start(0); err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() {
			if err := stream.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
		return stream, codec
	}
	t.Run("reorder duplicate stale", func(t *testing.T) {
		stream, codec := newStream(t, 8)
		p0 := pwn308EncodeMIDI(t, codec, 1, 0, 0, 128, []audio.MIDIEvent{{FrameOffset: 10, Data: []byte{0x90, 60, 1}}})
		p1 := pwn308EncodeMIDI(t, codec, 1, 1, 128, 128, []audio.MIDIEvent{{FrameOffset: 5, Data: []byte{0x80, 60, 0}}})
		stream.handlePacket(p1, nil)
		stream.handlePacket(p0, nil)
		if stats := stream.Stats(); stats.Accepted != 2 || stats.Reordered == 0 {
			t.Fatalf("stats after reorder = %+v", stats)
		}
		events := stream.collectInputEvents(0, 128)
		if len(events) != 1 || events[0].Frame != 10 || !bytes.Equal(events[0].Data, []byte{0x90, 60, 1}) {
			t.Fatalf("block 0 events = %+v", events)
		}
		// Duplicate while still buffered.
		stream.handlePacket(p1, nil)
		// Duplicate of freed block 0 (recent history).
		stream.handlePacket(p0, nil)
		// Old packet after processing passed its range.
		stale := pwn308EncodeMIDI(t, codec, 1, 2, 0, 128, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 61, 1}}})
		stream.handlePacket(stale, nil)
		stats := stream.Stats()
		if stats.Duplicate != 2 || stats.Stale != 1 {
			t.Fatalf("stats after duplicate/stale = %+v, want duplicate=2 stale=1", stats)
		}
		events = stream.collectInputEvents(128, 128)
		if len(events) != 1 || events[0].Frame != 5 || !bytes.Equal(events[0].Data, []byte{0x80, 60, 0}) {
			t.Fatalf("block 128 events = %+v", events)
		}
	})
	t.Run("missing sequence gap", func(t *testing.T) {
		stream, codec := newStream(t, 8)
		p0 := pwn308EncodeMIDI(t, codec, 1, 0, 0, 128, []audio.MIDIEvent{{FrameOffset: 1, Data: []byte{0x90, 60, 1}}})
		p2 := pwn308EncodeMIDI(t, codec, 1, 2, 256, 128, []audio.MIDIEvent{{FrameOffset: 2, Data: []byte{0x90, 62, 1}}})
		stream.handlePacket(p0, nil)
		stream.handlePacket(p2, nil)
		events := stream.collectInputEvents(0, 128)
		if len(events) != 1 || events[0].Frame != 1 {
			t.Fatalf("block 0 events = %+v", events)
		}
		if events := stream.collectInputEvents(128, 128); len(events) != 0 {
			t.Fatalf("missing block events = %+v, want none", events)
		}
		events = stream.collectInputEvents(256, 128)
		if len(events) != 1 || events[0].Frame != 2 {
			t.Fatalf("block 256 events = %+v", events)
		}
		if stats := stream.Stats(); stats.Lost != 1 {
			t.Fatalf("missing stats = %+v, want lost=1", stats)
		}
	})
	t.Run("receive queue overflow drops oldest", func(t *testing.T) {
		stream, codec := newStream(t, 2)
		p0 := pwn308EncodeMIDI(t, codec, 1, 0, 128, 128, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 60, 1}}})
		p1 := pwn308EncodeMIDI(t, codec, 1, 1, 256, 128, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 61, 1}}})
		p2 := pwn308EncodeMIDI(t, codec, 1, 2, 384, 128, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 62, 1}}})
		stream.handlePacket(p0, nil)
		stream.handlePacket(p1, nil)
		stream.handlePacket(p2, nil)
		stats := stream.Stats()
		if stats.Accepted != 3 || stats.QueueOverflow != 1 || stats.Dropped != 1 {
			t.Fatalf("overflow stats = %+v", stats)
		}
		if events := stream.collectInputEvents(128, 128); len(events) != 0 {
			t.Fatalf("dropped oldest packet still produced events: %+v", events)
		}
		events := stream.collectInputEvents(256, 128)
		if len(events) != 1 || !bytes.Equal(events[0].Data, []byte{0x90, 61, 1}) {
			t.Fatalf("block 256 events = %+v", events)
		}
		events = stream.collectInputEvents(384, 128)
		if len(events) != 1 || !bytes.Equal(events[0].Data, []byte{0x90, 62, 1}) {
			t.Fatalf("block 384 events = %+v", events)
		}
	})
}

func TestPWN308MIDISendErrorsAndOutputQueueOverflow(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain-midi-only")
	if err != nil {
		t.Fatalf("build gain-midi-only fixture: %v", err)
	}
	t.Run("send error does not stop pump", func(t *testing.T) {
		clock := newFakeStreamClock()
		var attempts int
		captured := make(chan pwn303CapturedPacket, 8)
		hook := func(data []byte, dst *net.UDPAddr) error {
			attempts++
			if attempts == 1 {
				return &net.OpError{Op: "write", Net: "udp", Err: net.ErrClosed}
			}
			return pwn303SendHook(captured)(data, dst)
		}
		state, _, _ := pwn303NewState(t, path, 128, clock, hook)
		peer := newTestUDPPeer(t)
		peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
		const midiID uint64 = 541
		if _, perr := state.openStream(&pluginhost.StreamOpen{
			StreamID: midiID, Media: pluginhost.MediaMIDI,
			SampleRate: fixture.SampleRate, FramesPerPacket: 128,
			SendEndpoint: &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
		}); perr != nil {
			t.Fatalf("open MIDI stream: %v", perr)
		}
		if _, perr := state.startStream(midiID); perr != nil {
			t.Fatalf("start MIDI stream: %v", perr)
		}
		codec := pwn308MIDICodec(t, 128)
		stream := state.midiStream(midiID)
		target := pluginHostUDPAddr(t, state.endpoint)
		for i := 0; i < 2; i++ {
			seq := uint32(i)
			pos := uint64(i * 128)
			pkt := pwn308EncodeMIDI(t, codec, midiID, seq, pos, 128,
				[]audio.MIDIEvent{{FrameOffset: 1, Data: []byte{0x90, byte(60 + i), 1}}})
			if _, err := peer.WriteToUDP(pkt, target); err != nil {
				t.Fatalf("write input %d: %v", i, err)
			}
			pwn308WaitFor(t, "input accepted", func() bool { return stream.Stats().Accepted == uint64(i+1) })
			clock.advanceToNextTimer(t)
			pwn308WaitFor(t, "pump processed", func() bool { return stream.Stats().Processed == uint64(i+1) })
		}
		got := pwn308ReadMIDIOutput(t, captured, codec, midiID)
		if got.Sequence != 1 || got.SamplePos != 128 {
			t.Fatalf("second output packet = %+v, want sequence 1 samplePos 128", got)
		}
		pwn308WaitFor(t, "output stats", func() bool {
			stats := stream.Stats()
			return stats.OutputPackets == 1 && stats.SendErrors == 1
		})
	})
	t.Run("output queue overflow while sender blocked", func(t *testing.T) {
		clock := newFakeStreamClock()
		entered := make(chan struct{})
		release := make(chan struct{})
		captured := make(chan pwn303CapturedPacket, 8)
		var calls int
		hook := func(data []byte, dst *net.UDPAddr) error {
			calls++
			if calls == 1 {
				close(entered)
				<-release
			}
			return pwn303SendHook(captured)(data, dst)
		}
		state, _, _ := pwn303NewState(t, path, 128, clock, hook)
		// Rebuild the MIDI stream with outputCapacity=1 through the regular
		// open path would use the default; use a direct stream for this check
		// while keeping the plugin instance and pump from state.
		peer := newTestUDPPeer(t)
		peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
		const midiID uint64 = 542
		if _, perr := state.openStream(&pluginhost.StreamOpen{
			StreamID: midiID, Media: pluginhost.MediaMIDI,
			SampleRate: fixture.SampleRate, FramesPerPacket: 128,
			SendEndpoint: &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
		}); perr != nil {
			t.Fatalf("open MIDI stream: %v", perr)
		}
		// Replace the opened stream with a capacity-1 output queue variant so
		// the overflow is deterministic without sending 17 ticks.
		state.pumpOpMu.Lock()
		old := state.streams[midiID]
		midiCfg := audio.DefaultMIDIConfig()
		midiCfg.SampleRate = fixture.SampleRate
		midiCfg.FramesPerPacket = 128
		midiCodec, err := audio.NewCodec(midiCfg)
		if err != nil {
			t.Fatalf("NewCodec: %v", err)
		}
		replacement := newPluginHostMIDIStream(pluginHostMIDIStreamOptions{
			streamID: midiID, codec: midiCodec, config: midiCfg,
			conn: state.socket, instance: state.instance, logger: state.logger,
			sendAddr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: int(peerPort)},
			clock:    clock, reorderDelay: DefaultStreamReorderDelay,
			sendHook: hook, onFailed: state.handleStreamFailure,
			frameClock: state.frameClockRef(), format: "clap", canReceive: true, canSend: true,
			outputCapacity: 1,
		})
		_ = old.Close()
		state.streams[midiID] = replacement
		state.pumpOpMu.Unlock()
		if _, perr := state.startStream(midiID); perr != nil {
			t.Fatalf("start MIDI stream: %v", perr)
		}
		stream := state.midiStream(midiID)
		target := pluginHostUDPAddr(t, state.endpoint)
		for i := 0; i < 3; i++ {
			seq := uint32(i)
			pos := uint64(i * 128)
			pkt := pwn308EncodeMIDI(t, midiCodec, midiID, seq, pos, 128,
				[]audio.MIDIEvent{{FrameOffset: 1, Data: []byte{0x90, byte(60 + i), 1}}})
			if _, err := peer.WriteToUDP(pkt, target); err != nil {
				t.Fatalf("write input %d: %v", i, err)
			}
			pwn308WaitFor(t, "input accepted", func() bool { return stream.Stats().Accepted == uint64(i+1) })
			clock.advanceToNextTimer(t)
			pwn308WaitFor(t, "pump processed", func() bool { return stream.Stats().Processed == uint64(i+1) })
			if i == 0 {
				select {
				case <-entered:
				case <-time.After(3 * time.Second):
					t.Fatal("sender did not enter first output send")
				}
			}
		}
		pwn308WaitFor(t, "output queue overflow", func() bool { return stream.Stats().QueueOverflow >= 1 })
		close(release)
		got1 := pwn308ReadMIDIOutput(t, captured, midiCodec, midiID)
		got2 := pwn308ReadMIDIOutput(t, captured, midiCodec, midiID)
		if got1.Sequence != 0 || got2.Sequence != 2 {
			t.Fatalf("surviving output sequences = %d, %d; want 0, 2 (oldest queued dropped)", got1.Sequence, got2.Sequence)
		}
	})
}

func TestPWN308MIDIOnlyProcessErrorNotifiesAndCleansUp(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain-process-error")
	if err != nil {
		t.Fatalf("build process-error fixture: %v", err)
	}
	clock := newFakeStreamClock()
	packets := make(chan pwn303CapturedPacket, 4)
	cfg := pluginTestConfig(t, path)
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	audioCfg, err := pluginHostAudioConfig(cfg.Audio)
	if err != nil {
		_ = instance.Close()
		t.Fatalf("pluginHostAudioConfig: %v", err)
	}
	var output bytes.Buffer
	state := &runtimeState{
		cfg:            cfg,
		audioCfg:       audioCfg,
		instance:       instance,
		writer:         pluginhost.NewFrameWriter(&output, pluginhost.DefaultMaxFrameBytes),
		eventIDPrefix:  "evt-",
		streamClock:    clock,
		streamSendHook: pwn303SendHook(packets),
	}
	t.Cleanup(func() {
		if err := state.closeStream(); err != nil {
			t.Errorf("closeStream: %v", err)
		}
		if err := state.closeSocket(); err != nil {
			t.Errorf("closeSocket: %v", err)
		}
		if err := instance.Close(); err != nil {
			t.Errorf("instance.Close: %v", err)
		}
	})
	peer := newTestUDPPeer(t)
	peerPort := uint16(peer.LocalAddr().(*net.UDPAddr).Port)
	const midiID uint64 = 551
	if _, perr := state.openStream(&pluginhost.StreamOpen{
		StreamID: midiID, Media: pluginhost.MediaMIDI,
		SampleRate: fixture.SampleRate, FramesPerPacket: 128,
		SendEndpoint: &pluginhost.UDPEndpoint{Host: "127.0.0.1", Port: peerPort},
	}); perr != nil {
		t.Fatalf("open MIDI stream: %v", perr)
	}
	if _, perr := state.startStream(midiID); perr != nil {
		t.Fatalf("start MIDI stream: %v", perr)
	}
	codec := pwn308MIDICodec(t, 128)
	stream := state.midiStream(midiID)
	input := pwn308EncodeMIDI(t, codec, midiID, 0, 0, 128, []audio.MIDIEvent{{FrameOffset: 0, Data: []byte{0x90, 60, 1}}})
	target := pluginHostUDPAddr(t, state.endpoint)
	if _, err := peer.WriteToUDP(input, target); err != nil {
		t.Fatalf("write input: %v", err)
	}
	pwn308WaitFor(t, "input accepted", func() bool { return stream.Stats().Accepted == 1 })
	clock.advanceToNextTimer(t)
	pwn308WaitFor(t, "process error", func() bool { return stream.Stats().ProcessErrors > 0 })
	reader := pluginhost.NewFrameReader(bytes.NewReader(output.Bytes()), pluginhost.DefaultMaxFrameBytes)
	found := false
	for {
		frame, readErr := reader.ReadFrame()
		if readErr != nil {
			break
		}
		msg, decodeErr := pluginhost.Decode(frame)
		if decodeErr != nil {
			t.Fatalf("decode event: %v", decodeErr)
		}
		if msg.Type == pluginhost.TypeEventStreamState {
			event, ok := msg.Payload.(*pluginhost.EventStreamState)
			if !ok || event == nil || event.StreamID != midiID ||
				event.State != pluginhost.StreamStateFailed || event.Error == nil {
				t.Fatalf("stream failure event = %#v", msg.Payload)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("MIDI-only process error did not emit event.stream_state")
	}
	startClose := time.Now()
	if err := state.closeStream(); err != nil {
		t.Fatalf("closeStream: %v", err)
	}
	if elapsed := time.Since(startClose); elapsed > time.Second {
		t.Fatalf("closeStream after MIDI failure took %s", elapsed)
	}
}
