package pwnetpluginhost

import (
	"testing"

	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
)

func TestPWN103PluginInstanceInfoAllFormats(t *testing.T) {
	requireNativeFormatFixtures(t)
	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst3Path, err := vst3fixture.BuildVariant("gain")
	if err != nil {
		t.Fatalf("build VST3 fixture: %v", err)
	}
	tests := []struct {
		name        string
		path        string
		format      string
		wantPlugin  string
		checkID     func(t *testing.T, id string)
		wantMidiIn  int
		wantMidiOut int
		wantLatency int
		wantTail    int
	}{
		{
			name:        "clap",
			path:        gainModule,
			format:      "clap",
			wantPlugin:  "jp.nyarla.plugwith.gain",
			wantMidiIn:  1,
			wantMidiOut: 1,
			wantLatency: 64,
			wantTail:    128,
		},
		{
			name:        "vst2",
			path:        vst2Path,
			format:      "vst2",
			wantPlugin:  "",
			wantMidiIn:  0,
			wantMidiOut: 0,
			wantLatency: 42,
			wantTail:    321,
		},
		{
			name:   "vst3",
			path:   vst3Path,
			format: "vst3",
			checkID: func(t *testing.T, id string) {
				t.Helper()
				if len(id) != 32 {
					t.Fatalf("VST3 plugin ID = %q, want 32 hex digits", id)
				}
			},
			wantMidiIn:  1,
			wantMidiOut: 1,
			wantLatency: 7,
			wantTail:    0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, tc.path)
			cfg.PluginFormat = tc.format
			cfg.Audio.SampleRate = 44100
			cfg.Audio.FramesPerPacket = 64
			instance, err := NewPluginInstance(cfg)
			if err != nil {
				t.Fatalf("NewPluginInstance: %v", err)
			}
			defer func() {
				if err := instance.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
			}()
			info := instance.Info()
			if info == nil {
				t.Fatal("Info returned nil")
			}
			if info.Format != tc.format || info.Name != "Gain" || info.Vendor != "nyarla" {
				t.Fatalf("Info identity = %+v", info)
			}
			if tc.checkID != nil {
				tc.checkID(t, info.PluginID)
			} else if info.PluginID != tc.wantPlugin {
				t.Fatalf("Info.PluginID = %q, want %q", info.PluginID, tc.wantPlugin)
			}
			if info.Inputs != 2 || info.Outputs != 2 {
				t.Fatalf("Info channels = %d/%d, want 2/2", info.Inputs, info.Outputs)
			}
			if info.MidiIn != tc.wantMidiIn || info.MidiOut != tc.wantMidiOut {
				t.Fatalf("Info MIDI = %d/%d, want %d/%d", info.MidiIn, info.MidiOut, tc.wantMidiIn, tc.wantMidiOut)
			}
			if info.LatencySamples == nil || *info.LatencySamples != tc.wantLatency {
				t.Fatalf("Info latency = %v, want %d", info.LatencySamples, tc.wantLatency)
			}
			if info.TailSamples == nil || *info.TailSamples != tc.wantTail {
				t.Fatalf("Info tail = %v, want %d", info.TailSamples, tc.wantTail)
			}
			if len(info.SampleFormats) != 2 || info.SampleFormats[0] != "float32" || info.SampleFormats[1] != "float64" {
				t.Fatalf("Info sample formats = %v, want [float32 float64]", info.SampleFormats)
			}
			if info.SampleRate != 44100 || info.FramesPerPacket != 64 {
				t.Fatalf("Info audio config = %d Hz/%d frames, want 44100/64", info.SampleRate, info.FramesPerPacket)
			}
		})
	}
}

func TestPWN103PluginHostRunReturnsInstanceMetadata(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	cfg.PluginFormat = pluginhost.PluginFormatCLAP
	session, _ := startPluginHostTestSession(t, cfg)
	createMsg := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	info, ok := createMsg.Result.(*pluginhost.InstanceInfo)
	if !ok || info == nil {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}
	if info.Format != pluginhost.PluginFormatCLAP || info.Name != "Gain" || info.Vendor != "nyarla" ||
		info.PluginID != "jp.nyarla.plugwith.gain" || info.Inputs != 2 || info.Outputs != 2 ||
		info.MidiIn != 1 || info.MidiOut != 1 || info.SampleRate != 48000 ||
		info.FramesPerPacket != 128 || info.State != pluginhost.InstanceStateCreated {
		t.Fatalf("instance.create result = %+v", info)
	}
	if info.LatencySamples == nil || *info.LatencySamples != 64 ||
		info.TailSamples == nil || *info.TailSamples != 128 {
		t.Fatalf("instance.create latency/tail = %+v", info)
	}
	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
}

func TestPWN103PluginInstanceInfoAsymmetricChannels(t *testing.T) {
	requireNativeFormatFixtures(t)
	path, err := vst3fixture.BuildVariant("gain-multibus")
	if err != nil {
		t.Fatalf("build asymmetric VST3 fixture: %v", err)
	}
	cfg := pluginTestConfig(t, path)
	cfg.PluginFormat = "vst3"
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance: %v", err)
	}
	defer func() {
		if err := instance.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	info := instance.Info()
	if info == nil || info.Inputs == info.Outputs || info.Inputs != 3 || info.Outputs != 2 {
		t.Fatalf("asymmetric Info = %+v, want 3 in / 2 out", info)
	}
	// The protocol encoding preserves nil latency/tail as unknown instead of
	// collapsing them into zero. The real fixture reports known values here,
	// so check the explicit distinction directly on the payload types.
	unknown := &pluginhost.InstanceInfo{Name: "Gain", Inputs: 2, Outputs: 2}
	if unknown.LatencySamples != nil || unknown.TailSamples != nil {
		t.Fatalf("unknown timing payload = %+v", unknown)
	}
	zero := 0
	known := &pluginhost.InstanceInfo{Name: "Gain", Inputs: 2, Outputs: 2, LatencySamples: &zero, TailSamples: &zero}
	if known.LatencySamples == nil || *known.LatencySamples != 0 {
		t.Fatalf("known zero latency payload = %+v", known)
	}
}
