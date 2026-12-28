package agent_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN301AgentForwardsDirectionalStreamsAgainstRealPorts(t *testing.T) {
	cases := []struct {
		name         string
		ports        proto.AudioPorts
		audioIn      *uint16
		audioOut     *uint16
		channels     uint16
		frames       uint16
		wantIn       uint16
		wantOut      uint16
		wantChannels uint16
	}{
		{
			name:     "1 in 2 out explicit",
			ports:    proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			audioIn:  pwn103Uint16Ptr(1),
			audioOut: pwn103Uint16Ptr(2),
			frames:   64,
			wantIn:   1,
			wantOut:  2,
		},
		{
			name:     "2 in 1 out explicit",
			ports:    proto.AudioPorts{AudioIn: 2, AudioOut: 1},
			audioIn:  pwn103Uint16Ptr(2),
			audioOut: pwn103Uint16Ptr(1),
			frames:   128,
			wantIn:   2,
			wantOut:  1,
		},
		{
			name:     "0 in 2 out generator",
			ports:    proto.AudioPorts{AudioIn: 0, AudioOut: 2},
			audioIn:  pwn103Uint16Ptr(0),
			audioOut: pwn103Uint16Ptr(2),
			frames:   128,
			wantIn:   0,
			wantOut:  2,
		},
		{
			name:     "2 in 0 out sink",
			ports:    proto.AudioPorts{AudioIn: 2, AudioOut: 0},
			audioIn:  pwn103Uint16Ptr(2),
			audioOut: pwn103Uint16Ptr(0),
			frames:   128,
			wantIn:   2,
			wantOut:  0,
		},
		{
			name:         "symmetric legacy channels",
			ports:        proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			channels:     2,
			frames:       128,
			wantIn:       2,
			wantOut:      2,
			wantChannels: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			pluginPath := filepath.Join(dir, "effect.clap")
			if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
				t.Fatalf("write plugin: %v", err)
			}
			createResult := fakeInstanceResult(
				"clap", "Effect", "Test Vendor", "com.example.effect",
				tc.ports.AudioIn, tc.ports.AudioOut, 0, 0, 48000, 128)
			script, pidFile, requestsFile := writeFakePluginHost(t, createResult)
			cfg := config.DefaultAgentConfig()
			cfg.PluginHostPath = script
			cfg.PluginPaths = []string{pluginPath}
			cfg.UDP = freeUDPConfig(t)
			opts := testOptions()
			opts.PluginHostStartTimeout = 2 * time.Second
			opts.PluginHostRequestTimeout = time.Second
			opts.InstanceCreateTimeout = 2 * time.Second
			opts.PluginHostShutdownTimeout = time.Second
			sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

			msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn301", &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: pluginPath},
			})
			info, ok := msg.Result.(*proto.InstanceInfo)
			if !ok || info == nil || info.Ports != tc.ports {
				t.Fatalf("instance.create result = %#v, want ports %+v", msg.Result, tc.ports)
			}
			payload := &proto.StreamOpen{
				StreamID:        7,
				Media:           proto.MediaAudio,
				AudioIn:         tc.audioIn,
				AudioOut:        tc.audioOut,
				Channels:        tc.channels,
				SampleRate:      48000,
				FramesPerPacket: tc.frames,
			}
			msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn301", payload)
			opened, ok := msg.Result.(*proto.StreamOpenResult)
			if !ok || opened == nil || opened.StreamID != 7 || opened.State != proto.StreamCreated {
				t.Fatalf("stream.open result = %#v", msg.Result)
			}
			requests := readFakePluginHostRequests(t, requestsFile)
			open := findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen)
			if open == nil {
				t.Fatal("agent did not forward stream.open")
			}
			local, ok := open.Payload.(*pluginhost.StreamOpen)
			if !ok || local == nil || local.Media != pluginhost.MediaAudio ||
				local.AudioIn == nil || *local.AudioIn != tc.wantIn ||
				local.AudioOut == nil || *local.AudioOut != tc.wantOut ||
				local.Channels != tc.wantChannels ||
				local.SampleRate != 48000 || local.FramesPerPacket != tc.frames {
				t.Fatalf("forwarded stream.open = %#v, want in=%d out=%d channels=%d",
					local, tc.wantIn, tc.wantOut, tc.wantChannels)
			}
			requestOK(t, conn, proto.TypeStreamClose, "sess-pwn301", &proto.StreamClose{StreamID: 7})
			requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn301", &proto.InstanceDestroy{InstanceID: info.InstanceID})
			pid := waitPIDFile(t, pidFile)
			waitProcessGone(t, pid)
			if err := sup.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestPWN301AgentRejectsDirectionalStreamOpenErrors(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		1, 2, 0, 0, 48000, 128)
	script, pidFile, requestsFile := writeFakePluginHost(t, createResult)
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = script
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn301-errors", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn301-errors", &proto.StreamOpen{
		StreamID:        1,
		Media:           proto.MediaAudio,
		AudioIn:         pwn103Uint16Ptr(2),
		AudioOut:        pwn103Uint16Ptr(2),
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	if perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("channel mismatch code = %s, want invalid_message", perr.Code)
	}
	perr = requestError(t, conn, proto.TypeStreamOpen, "sess-pwn301-errors", &proto.StreamOpen{
		StreamID:        2,
		Media:           proto.MediaAudio,
		AudioIn:         pwn103Uint16Ptr(1),
		AudioOut:        pwn103Uint16Ptr(2),
		SampleRate:      44100,
		FramesPerPacket: 128,
	})
	if perr.Code != proto.ErrorCodeSampleRateMismatch {
		t.Fatalf("sample rate mismatch code = %s, want sample_rate_mismatch", perr.Code)
	}
	perr = requestError(t, conn, proto.TypeStreamOpen, "sess-pwn301-errors", &proto.StreamOpen{
		StreamID:        3,
		Media:           proto.MediaAudio,
		AudioIn:         pwn103Uint16Ptr(1),
		AudioOut:        pwn103Uint16Ptr(2),
		SampleRate:      48000,
		FramesPerPacket: 147,
	})
	if perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("MTU exceeded code = %s, want invalid_message", perr.Code)
	}
	if requests := readFakePluginHostRequests(t, requestsFile); findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen) != nil {
		t.Fatal("agent forwarded rejected stream.open")
	}
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn301-errors", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPWN301AgentAudioStreamOnNoAudioPluginReturnsPortNotFound(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		0, 0, 1, 1, 48000, 128)
	script, pidFile, requestsFile := writeFakePluginHost(t, createResult)
	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = script
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn301-noaudio", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil || info.Ports.AudioIn != 0 || info.Ports.AudioOut != 0 {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn301-noaudio", &proto.StreamOpen{
		StreamID: 1, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
	})
	if perr.Code != proto.ErrorCodePortNotFound {
		t.Fatalf("no-audio plugin stream.open code = %s, want port_not_found", perr.Code)
	}
	if requests := readFakePluginHostRequests(t, requestsFile); findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen) != nil {
		t.Fatal("agent forwarded audio stream.open to no-audio plugin")
	}
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn301-noaudio", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
