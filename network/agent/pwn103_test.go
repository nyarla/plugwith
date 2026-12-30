package agent_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func requirePWN103Fixtures(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping native fixtures in short mode")
	}
	if runtime.GOOS != "linux" {
		t.Skipf("native fixtures are not available on %s", runtime.GOOS)
	}
	for name, compiler := range map[string]func() (string, error){
		"clap": clapfixture.Compiler,
		"vst2": vst2fixture.Compiler,
		"vst3": vst3fixture.Compiler,
	} {
		if _, err := compiler(); err != nil {
			t.Skipf("%s compiler not available: %v", name, err)
		}
	}
}

func pwn103Uint16Ptr(value uint16) *uint16 { return &value }

func TestPWN103AgentInstanceMetadataAllFormats(t *testing.T) {
	requirePWN103Fixtures(t)
	clapPath, err := clapfixture.Build(clapfixture.Spec{Name: "gain", Source: "gain"})
	if err != nil {
		t.Fatalf("build CLAP fixture: %v", err)
	}
	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	asymmetricPath, err := vst3fixture.BuildVariant("gain-multibus")
	if err != nil {
		t.Fatalf("build asymmetric VST3 fixture: %v", err)
	}
	pluginHost := builtTestPluginHost(t)
	tests := []struct {
		name        string
		path        string
		wantFormat  proto.PluginFormat
		wantPlugin  string
		checkID     func(*testing.T, string)
		wantIn      int
		wantOut     int
		wantMidiIn  int
		wantMidiOut int
		wantLatency int
		wantTail    int
	}{
		{
			name:        "clap",
			path:        clapPath,
			wantFormat:  proto.FormatCLAP,
			wantPlugin:  "jp.nyarla.plugwith.gain",
			wantIn:      2,
			wantOut:     2,
			wantMidiIn:  1,
			wantMidiOut: 1,
			wantLatency: 64,
			wantTail:    128,
		},
		{
			name:        "vst2",
			path:        vst2Path,
			wantFormat:  proto.FormatVST2,
			wantPlugin:  "",
			wantIn:      2,
			wantOut:     2,
			wantMidiIn:  0,
			wantMidiOut: 0,
			wantLatency: 42,
			wantTail:    321,
		},
		{
			name:       "vst3",
			path:       vst3Path,
			wantFormat: proto.FormatVST3,
			checkID: func(t *testing.T, id string) {
				t.Helper()
				if len(id) != 32 {
					t.Fatalf("VST3 plugin ID = %q, want 32 hex digits", id)
				}
			},
			wantIn:      2,
			wantOut:     2,
			wantMidiIn:  1,
			wantMidiOut: 1,
			wantLatency: 7,
			wantTail:    0,
		},
		{
			name:       "vst3-asymmetric",
			path:       asymmetricPath,
			wantFormat: proto.FormatVST3,
			checkID: func(t *testing.T, id string) {
				t.Helper()
				if len(id) != 32 {
					t.Fatalf("VST3 plugin ID = %q, want 32 hex digits", id)
				}
			},
			wantIn:      3,
			wantOut:     2,
			wantMidiIn:  1,
			wantMidiOut: 1,
			wantLatency: 7,
			wantTail:    0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultAgentConfig()
			cfg.PluginHostPath = pluginHost
			cfg.PluginPaths = []string{tc.path}
			cfg.UDP = freeUDPConfig(t)
			opts := testOptions()
			opts.PluginHostStartTimeout = 2 * time.Second
			opts.PluginHostRequestTimeout = time.Second
			opts.InstanceCreateTimeout = 5 * time.Second
			opts.PluginHostShutdownTimeout = 2 * time.Second
			_, _, conn := startPluginHostTestSupervisor(t, cfg, opts)

			msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn103", &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: tc.path},
			})
			info, ok := msg.Result.(*proto.InstanceInfo)
			if !ok || info == nil {
				t.Fatalf("instance.create result = %#v", msg.Result)
			}
			if info.Format != tc.wantFormat || info.Name != "Gain" || info.Vendor != "nyarla" {
				t.Fatalf("InstanceInfo identity = %+v", info)
			}
			if tc.checkID != nil {
				tc.checkID(t, info.PluginID)
			} else if info.PluginID != tc.wantPlugin {
				t.Fatalf("InstanceInfo pluginId = %q, want %q", info.PluginID, tc.wantPlugin)
			}
			if info.Ports.AudioIn != tc.wantIn || info.Ports.AudioOut != tc.wantOut ||
				info.Ports.MidiIn != tc.wantMidiIn || info.Ports.MidiOut != tc.wantMidiOut {
				t.Fatalf("InstanceInfo ports = %+v, want in=%d out=%d midi=%d/%d",
					info.Ports, tc.wantIn, tc.wantOut, tc.wantMidiIn, tc.wantMidiOut)
			}
			if info.LatencySamples == nil || *info.LatencySamples != tc.wantLatency ||
				info.TailSamples == nil || *info.TailSamples != tc.wantTail {
				t.Fatalf("InstanceInfo latency/tail = %v/%v, want %d/%d",
					info.LatencySamples, info.TailSamples, tc.wantLatency, tc.wantTail)
			}
			if len(info.SampleFormats) != 2 || info.SampleFormats[0] != "float32" || info.SampleFormats[1] != "float64" {
				t.Fatalf("InstanceInfo sampleFormats = %v", info.SampleFormats)
			}
			if info.SampleRate != 48000 || info.FramesPerPacket != 128 {
				t.Fatalf("InstanceInfo audio config = %d Hz/%d frames", info.SampleRate, info.FramesPerPacket)
			}
			requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn103", &proto.InstanceDestroy{InstanceID: info.InstanceID})
		})
	}
}

func TestPWN103AgentRejectsMissingOrInvalidPluginHostMetadata(t *testing.T) {
	pluginPath := filepath.Join(t.TempDir(), "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	tests := []struct {
		name       string
		result     string
		wantErr    bool
		wantMetaOK bool
	}{
		{
			name:    "missing format",
			result:  `{"name":"Effect","inputs":2,"outputs":2,"midiIn":0,"midiOut":0,"vendor":"Test","sampleRate":48000,"framesPerPacket":128,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}`,
			wantErr: true,
		},
		{
			name:    "empty name",
			result:  `{"name":"","format":"clap","inputs":2,"outputs":2,"midiIn":0,"midiOut":0,"vendor":"Test","sampleRate":48000,"framesPerPacket":128,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}`,
			wantErr: true,
		},
		{
			name:    "sample rate mismatch",
			result:  `{"name":"Effect","format":"clap","inputs":2,"outputs":2,"midiIn":0,"midiOut":0,"vendor":"Test","sampleRate":44100,"framesPerPacket":128,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}`,
			wantErr: true,
		},
		{
			name:    "frames mismatch",
			result:  `{"name":"Effect","format":"clap","inputs":2,"outputs":2,"midiIn":0,"midiOut":0,"vendor":"Test","sampleRate":48000,"framesPerPacket":64,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}`,
			wantErr: true,
		},
		{
			name:       "optional unknown metadata",
			result:     `{"name":"Effect","format":"clap","inputs":2,"outputs":2,"midiIn":0,"midiOut":0,"vendor":"Test","sampleRate":48000,"framesPerPacket":128,"state":"created","udpEndpoint":{"host":"127.0.0.1","port":20000}}`,
			wantErr:    false,
			wantMetaOK: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			script, pidFile, _ := writeFakePluginHost(t, tc.result)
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

			if tc.wantErr {
				perr := requestError(t, conn, proto.TypeInstanceCreate, "sess-pwn103", &proto.InstanceCreate{
					Plugin: proto.PluginSelection{Path: pluginPath},
				})
				if perr.Code != proto.ErrorCodeInvalidMessage {
					t.Fatalf("instance.create code = %s, want invalid_message (%v)", perr.Code, perr)
				}
				pid := waitPIDFile(t, pidFile)
				waitProcessGone(t, pid)
				if perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn103", &proto.StreamOpen{
					StreamID: 1, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
				}); perr.Code != proto.ErrorCodeUnknownInstance {
					t.Fatalf("stream.open after invalid metadata code = %s, want unknown_instance", perr.Code)
				}
				if err := sup.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}
				return
			}
			msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn103", &proto.InstanceCreate{
				Plugin: proto.PluginSelection{Path: pluginPath},
			})
			info, ok := msg.Result.(*proto.InstanceInfo)
			if !ok || info == nil {
				t.Fatalf("instance.create result = %#v", msg.Result)
			}
			if tc.wantMetaOK && (info.LatencySamples != nil || info.TailSamples != nil ||
				len(info.SampleFormats) != 0 || info.Vendor != "Test") {
				t.Fatalf("optional metadata not preserved: %+v", info)
			}
			requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn103", &proto.InstanceDestroy{InstanceID: info.InstanceID})
			pid := waitPIDFile(t, pidFile)
			waitProcessGone(t, pid)
			if err := sup.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestPWN103AgentValidatesStreamOpenAgainstRealPorts(t *testing.T) {
	pluginPath := filepath.Join(t.TempDir(), "effect.clap")
	if err := os.WriteFile(pluginPath, []byte("not loaded"), 0o644); err != nil {
		t.Fatalf("write plugin: %v", err)
	}
	createResult := fakeInstanceResult(
		"clap", "Effect", "Test Vendor", "com.example.effect",
		1, 2, 1, 0, 48000, 128)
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

	msg := requestOK(t, conn, proto.TypeInstanceCreate, "sess-pwn103", &proto.InstanceCreate{
		Plugin: proto.PluginSelection{Path: pluginPath},
	})
	info, ok := msg.Result.(*proto.InstanceInfo)
	if !ok || info == nil || info.Ports.AudioIn != 1 || info.Ports.AudioOut != 2 {
		t.Fatalf("instance.create result = %#v", msg.Result)
	}

	perr := requestError(t, conn, proto.TypeStreamOpen, "sess-pwn103", &proto.StreamOpen{
		StreamID: 1, Media: proto.MediaAudio, Channels: 2, SampleRate: 48000, FramesPerPacket: 128,
	})
	if perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("legacy symmetric stream.open on 1/2 plugin code = %s, want invalid_message", perr.Code)
	}
	if got := readFakePluginHostRequests(t, requestsFile); findPluginHostRequest(t, got, pluginhost.TypeStreamOpen) != nil {
		t.Fatal("agent forwarded stream.open with mismatched channels")
	}

	msg = requestOK(t, conn, proto.TypeStreamOpen, "sess-pwn103", &proto.StreamOpen{
		StreamID:        2,
		Media:           proto.MediaAudio,
		AudioIn:         pwn103Uint16Ptr(1),
		AudioOut:        pwn103Uint16Ptr(2),
		SampleRate:      48000,
		FramesPerPacket: 128,
	})
	opened, ok := msg.Result.(*proto.StreamOpenResult)
	if !ok || opened == nil || opened.StreamID != 2 || opened.State != proto.StreamCreated {
		t.Fatalf("stream.open result = %#v", msg.Result)
	}
	requests := readFakePluginHostRequests(t, requestsFile)
	open := findPluginHostRequest(t, requests, pluginhost.TypeStreamOpen)
	if open == nil {
		t.Fatal("agent did not forward asymmetric stream.open")
	}
	payload, ok := open.Payload.(*pluginhost.StreamOpen)
	if !ok || payload == nil || payload.Media != pluginhost.MediaAudio ||
		payload.AudioIn == nil || *payload.AudioIn != 1 ||
		payload.AudioOut == nil || *payload.AudioOut != 2 {
		t.Fatalf("local stream.open payload = %#v", open.Payload)
	}
	requestOK(t, conn, proto.TypeStreamClose, "sess-pwn103", &proto.StreamClose{StreamID: 2})
	requestOK(t, conn, proto.TypeInstanceDestroy, "sess-pwn103", &proto.InstanceDestroy{InstanceID: info.InstanceID})
	pid := waitPIDFile(t, pidFile)
	waitProcessGone(t, pid)
	if err := sup.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
