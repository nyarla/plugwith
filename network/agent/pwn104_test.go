package agent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN104AgentPassesPerInstanceConfigToPluginHost(t *testing.T) {
	dir := t.TempDir()
	pluginPath := filepath.Join(dir, "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		1, 2, 1, 0, 44100, 64)
	fakeScript, pidFile, requestsFile := writeFakePluginHost(t, createResult)
	argsFile := filepath.Join(dir, "pluginhost.args")
	wrapper := filepath.Join(dir, "pluginhost-wrapper.sh")
	content := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + shellQuote(argsFile) + "\nexec " + shellQuote(fakeScript) + " \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(content), 0o755); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}

	cfg := config.DefaultAgentConfig()
	cfg.PluginHostPath = wrapper
	cfg.PluginPaths = []string{pluginPath}
	cfg.UDP = freeUDPConfig(t)
	cfg.Audio.SampleRate = 44100
	cfg.Audio.Channels = 1
	cfg.Audio.FramesPerPacket = 128
	opts := testOptions()
	opts.PluginHostStartTimeout = 2 * time.Second
	opts.PluginHostRequestTimeout = time.Second
	opts.InstanceCreateTimeout = 2 * time.Second
	opts.PluginHostShutdownTimeout = time.Second
	sup, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn104", &proto.InstanceCreate{
		Plugin:          proto.PluginSelection{Path: pluginPath, ID: "com.example.effect"},
		SampleRate:      44100,
		FramesPerPacket: 64,
		Channels:        proto.AudioPorts{AudioIn: 1, AudioOut: 2, MidiIn: 1},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}
	if info.Ports.AudioIn != 1 || info.Ports.AudioOut != 2 || info.Ports.MidiIn != 1 ||
		info.SampleRate != 44100 || info.FramesPerPacket != 64 {
		t.Fatalf("InstanceInfo = %+v", info)
	}

	argsData, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read pluginHost args: %v", err)
	}
	args := strings.Split(strings.TrimSpace(string(argsData)), "\n")
	wantArgs := map[string]string{
		"-plugin":            pluginPath,
		"-plugin-format":     "clap",
		"-plugin-id":         "com.example.effect",
		"-sample-rate":       "44100",
		"-frames-per-packet": "64",
		"-channels":          "1",
	}
	for i := 0; i+1 < len(args); i += 2 {
		if want, ok := wantArgs[args[i]]; ok {
			if args[i+1] != want {
				t.Errorf("pluginHost arg %s = %q, want %q (args=%v)", args[i], args[i+1], want, args)
			}
			delete(wantArgs, args[i])
		}
	}
	if len(wantArgs) != 0 {
		t.Fatalf("pluginHost args missing %v (args=%v)", wantArgs, args)
	}

	requests := readFakePluginHostRequests(t, requestsFile)
	create := findPluginHostRequest(t, requests, pluginhost.TypeInstanceCreate)
	if create == nil {
		t.Fatal("pluginHost did not receive instance.create")
	}
	localCreate, ok := create.Payload.(*pluginhost.InstanceCreate)
	if !ok || localCreate == nil || localCreate.Plugin == nil {
		t.Fatalf("local instance.create payload = %#v", create.Payload)
	}
	if localCreate.Plugin.Format != pluginhost.PluginFormatCLAP ||
		localCreate.Plugin.Path != pluginPath || localCreate.Plugin.ID != "com.example.effect" ||
		localCreate.SampleRate != 44100 || localCreate.FramesPerPacket != 64 {
		t.Fatalf("local instance.create payload = %+v", localCreate)
	}

	one, two := uint16(1), uint16(2)
	before := len(readFakePluginHostRequests(t, requestsFile))
	perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn104", &proto.StreamOpen{
		StreamID:        10,
		Media:           proto.MediaAudio,
		AudioIn:         &one,
		AudioOut:        &two,
		SampleRate:      48000,
		FramesPerPacket: 64,
	})
	if perr.Code != proto.ErrorCodeSampleRateMismatch {
		t.Fatalf("wrong sample rate stream.open code = %s, want sample_rate_mismatch (%v)", perr.Code, perr)
	}
	if after := len(readFakePluginHostRequests(t, requestsFile)); after != before {
		t.Fatalf("pluginHost received %d extra requests after sample rate rejection", after-before)
	}
	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn104", &proto.StreamOpen{
		StreamID:        9,
		Media:           proto.MediaAudio,
		AudioIn:         &one,
		AudioOut:        &two,
		SampleRate:      44100,
		FramesPerPacket: 64,
		SendEndpoint:    &proto.UDPEndpoint{Host: "127.0.0.1", Port: 26000},
		ReceiveEndpoint: &proto.UDPEndpoint{Host: "127.0.0.1", Port: 20000},
	})
	opened, ok := msg.Result.(*proto.StreamOpenResult)
	if !ok || opened == nil || opened.StreamID != 9 {
		t.Fatalf("stream.open result = %#v", msg.Result)
	}
	requests = readFakePluginHostRequests(t, requestsFile)
	open := findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen)
	if open == nil {
		t.Fatal("pluginHost did not receive stream.open")
	}
	localOpen, ok := open.Payload.(*pluginhost.StreamOpen)
	if !ok || localOpen == nil || localOpen.Media != pluginhost.MediaAudio ||
		localOpen.AudioIn == nil || *localOpen.AudioIn != 1 ||
		localOpen.AudioOut == nil || *localOpen.AudioOut != 2 ||
		localOpen.SampleRate != 44100 || localOpen.FramesPerPacket != 64 ||
		localOpen.SendEndpoint == nil || localOpen.SendEndpoint.Port != 26000 ||
		localOpen.ReceiveEndpoint == nil || localOpen.ReceiveEndpoint.Port != 20000 {
		t.Fatalf("local stream.open payload = %+v", localOpen)
	}

	requestOK(t, conn, proto.TypeStreamClose, "sess-pwn104", &proto.StreamClose{StreamID: 9})
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn104", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
