package pwnetpluginhost

import (
	"net"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func pwn301StreamCodec(t *testing.T, frames uint16, in, out int) *audio.Codec {
	t.Helper()
	cfg := audio.DefaultConfig()
	cfg.SampleRate = 48000
	cfg.FramesPerPacket = frames
	if in == out {
		cfg.Channels = uint16(in)
	} else {
		cfg.Channels = 0
		cfg.SendChannels = uint16(in)
		cfg.ReceiveChannels = uint16(out)
	}
	codec, err := audio.NewCodec(cfg)
	if err != nil {
		t.Fatalf("NewCodec(in=%d out=%d frames=%d): %v", in, out, frames, err)
	}
	return codec
}

func TestPWN301PluginHostDirectionalStreamLifecycleAndProcessing(t *testing.T) {
	requireNativeFixture(t)
	cases := []struct {
		variant        string
		in, out        int
		instanceFrames uint16
		frames         uint16
		process        bool
	}{
		{variant: "gain", in: 2, out: 2, instanceFrames: 128, frames: 128, process: true},
		{variant: "gain-asym-1in-2out", in: 1, out: 2, instanceFrames: 128, frames: 128, process: true},
		{variant: "gain-asym-2in-1out", in: 2, out: 1, instanceFrames: 64, frames: 128, process: true},
		{variant: "gain-asym-0in-2out", in: 0, out: 2, instanceFrames: 128, frames: 128, process: false},
		{variant: "gain-asym-2in-0out", in: 2, out: 0, instanceFrames: 128, frames: 128, process: false},
	}
	for _, tc := range cases {
		t.Run(tc.variant, func(t *testing.T) {
			path, err := clapfixture.BuildVariant(tc.variant)
			if err != nil {
				t.Fatalf("build CLAP fixture %q: %v", tc.variant, err)
			}
			cfg := pluginTestConfig(t, path)
			cfg.Audio.FramesPerPacket = tc.instanceFrames
			session, _ := startPluginHostTestSession(t, cfg)
			session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
			const streamID uint64 = 301
			var audioIn, audioOut *uint16
			in, out := uint16(tc.in), uint16(tc.out)
			audioIn, audioOut = &in, &out
			openMsg := session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
				StreamID:        streamID,
				Media:           pluginhost.MediaAudio,
				AudioIn:         audioIn,
				AudioOut:        audioOut,
				SampleRate:      48000,
				FramesPerPacket: tc.frames,
			})
			opened, ok := openMsg.Result.(*pluginhost.StreamOpenResult)
			if !ok || opened == nil || opened.UDPEndpoint == nil {
				t.Fatalf("stream.open result = %#v", openMsg.Result)
			}
			session.expectSuccess(pluginhost.TypeStreamStart, &pluginhost.StreamStart{StreamID: streamID})

			if tc.process && tc.in > 0 {
				peer := newTestUDPPeer(t)
				targetAddr := pluginHostUDPAddr(t, opened.UDPEndpoint)
				codec := pwn301StreamCodec(t, tc.frames, tc.in, tc.out)
				samples := make([]float32, tc.in*int(tc.frames))
				for i := range samples {
					samples[i] = float32(i%7) * 0.125
				}
				packet, err := codec.EncodeAudio(audio.AudioPacket{
					StreamID:  streamID,
					Sequence:  0,
					SamplePos: 0,
					Frames:    tc.frames,
					Samples:   samples,
				})
				if err != nil {
					t.Fatalf("EncodeAudio input: %v", err)
				}
				if _, err := peer.WriteToUDP(packet, targetAddr); err != nil {
					t.Fatalf("write input: %v", err)
				}
				if err := peer.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
					t.Fatalf("SetDeadline: %v", err)
				}
				readBuf := make([]byte, audio.MaxPacketSize+32)
				n, from, err := peer.ReadFromUDP(readBuf)
				if err != nil {
					t.Fatalf("read output: %v", err)
				}
				if from.Port != int(opened.UDPEndpoint.Port) {
					t.Fatalf("response source port = %d, want %d", from.Port, opened.UDPEndpoint.Port)
				}
				response, err := codec.DecodeAudio(readBuf[:n], streamID)
				if err != nil {
					t.Fatalf("DecodeAudio output: %v", err)
				}
				if response.Sequence != 0 || response.SamplePos != 0 || response.Frames != tc.frames ||
					len(response.Samples) != tc.out*int(tc.frames) {
					t.Fatalf("response = %+v, want out=%d frames=%d samples=%d",
						response, tc.out, tc.frames, tc.out*int(tc.frames))
				}
				frames := int(tc.frames)
				for ch := 0; ch < tc.out; ch++ {
					for frame := 0; frame < frames; frame++ {
						var want float32
						if ch < tc.in {
							want = samples[ch*frames+frame]
						}
						if got := response.Samples[ch*frames+frame]; got != want {
							t.Fatalf("output[%d][%d] = %v, want %v (channels may be swapped or misrouted)",
								ch, frame, got, want)
						}
					}
				}
			}
			session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: streamID})
			// The UDP socket is released with the stream.
			probe, err := net.ListenUDP("udp", pluginHostUDPAddr(t, opened.UDPEndpoint))
			if err != nil {
				t.Fatalf("UDP socket not released after stream.close: %v", err)
			}
			_ = probe.Close()
			session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
			session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
			if err := session.waitExit(); err != nil {
				t.Fatalf("Run after shutdown: %v", err)
			}
		})
	}
}

func TestPWN301PluginHostRejectsInvalidDirectionalStreamOpen(t *testing.T) {
	requireNativeFixture(t)
	path, err := clapfixture.BuildVariant("gain-asym-1in-2out")
	if err != nil {
		t.Fatalf("build asymmetric fixture: %v", err)
	}
	cfg := pluginTestConfig(t, path)
	session, _ := startPluginHostTestSession(t, cfg)
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})

	two := uint16(2)
	one := uint16(1)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 1, AudioIn: &two, AudioOut: &two, SampleRate: 48000, FramesPerPacket: 128,
	}, proto.ErrorCodeInvalidMessage)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 2, AudioIn: &one, AudioOut: &two, SampleRate: 44100, FramesPerPacket: 128,
	}, proto.ErrorCodeSampleRateMismatch)
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 3, SampleRate: 48000, FramesPerPacket: 147,
	}, proto.ErrorCodeInvalidMessage)
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}

	noAudioPath, err := clapfixture.BuildVariant("gain-noaudio")
	if err != nil {
		t.Fatalf("build no-audio fixture: %v", err)
	}
	noAudioCfg := pluginTestConfig(t, noAudioPath)
	noAudioSession, _ := startPluginHostTestSession(t, noAudioCfg)
	noAudioSession.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	noAudioSession.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID: 5, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
	}, proto.ErrorCodePortNotFound)
	noAudioSession.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := noAudioSession.waitExit(); err != nil {
		t.Fatalf("Run after shutdown (no audio): %v", err)
	}
}
