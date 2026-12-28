package pwnetpluginhost

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/internal/clapfixture"
	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/internal/vst3fixture"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func requireNativeFormatFixtures(t *testing.T) {
	t.Helper()
	requireNativeFixture(t)
	if _, err := vst2fixture.Compiler(); err != nil {
		t.Skipf("C compiler not available: %v", err)
	}
	if _, err := vst3fixture.Compiler(); err != nil {
		t.Skipf("C++ compiler not available: %v", err)
	}
}

func TestPluginInstanceLoadsAllFormatsWithoutDefaultParams(t *testing.T) {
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
		name      string
		path      string
		format    string
		wantName  string
		wantIn    int
		wantOut   int
		checkGain bool
		gainID    string
	}{
		{name: "clap", path: gainModule, format: "clap", wantName: "Gain", wantIn: 2, wantOut: 2, checkGain: true, gainID: "id:1"},
		{name: "vst2", path: vst2Path, format: "vst2", wantName: "Gain", wantIn: 2, wantOut: 2},
		{name: "vst3", path: vst3Path, format: "vst3", wantName: "Gain", wantIn: 2, wantOut: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := pluginTestConfig(t, tc.path)
			cfg.PluginFormat = tc.format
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
			if info.Format != tc.format || info.Name == "" || info.Inputs != tc.wantIn || info.Outputs != tc.wantOut {
				t.Fatalf("Info = %+v, want format=%s name=%q io=%d/%d", info, tc.format, tc.wantName, tc.wantIn, tc.wantOut)
			}
			if tc.wantName != "" && info.Name != tc.wantName {
				t.Fatalf("Info.Name = %q, want %q", info.Name, tc.wantName)
			}
			if tc.checkGain {
				// The CLAP gain fixture's default raw value is 0 dB, which is
				// normalized to 0.5. PWN-102 no longer forces -6 dB (0.35).
				value, perr := instance.GetParam(nil, tc.gainID)
				if perr != nil {
					t.Fatalf("GetParam(%s): %v", tc.gainID, perr)
				}
				if math.Abs(value.Value-0.5) > 1e-6 {
					t.Fatalf("gain default value = %v, want 0.5 (no implicit -6 dB setup)", value.Value)
				}
			}
		})
	}
}

func TestPluginInstanceLoadsAsymmetricAndZeroChannelLayouts(t *testing.T) {
	requireNativeFormatFixtures(t)
	asymmetricPath, err := vst3fixture.BuildVariant("gain-multibus")
	if err != nil {
		t.Fatalf("build VST3 asymmetric fixture: %v", err)
	}
	cfg := pluginTestConfig(t, asymmetricPath)
	cfg.PluginFormat = "vst3"
	instance, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance(asymmetric): %v", err)
	}
	info := instance.Info()
	if info == nil || info.Inputs != 3 || info.Outputs != 2 {
		t.Fatalf("asymmetric Info = %+v, want 3 in / 2 out", info)
	}
	const frames = 64
	inputs := [][]float32{make([]float32, frames), make([]float32, frames), make([]float32, frames)}
	outputs := [][]float32{make([]float32, frames), make([]float32, frames)}
	if err := instance.ProcessFloat(frames, inputs[:2], outputs); err == nil {
		t.Fatal("ProcessFloat accepted too few input channels")
	}
	if err := instance.ProcessFloat(frames, inputs, outputs[:1]); err == nil {
		t.Fatal("ProcessFloat accepted too few output channels")
	}
	if err := instance.ProcessFloat(frames, inputs, outputs); err != nil {
		t.Fatalf("ProcessFloat asymmetric: %v", err)
	}
	if err := instance.Close(); err != nil {
		t.Fatalf("Close(asymmetric): %v", err)
	}

	noAudioPath, err := clapfixture.Build(clapfixture.Spec{
		Name:   "gain-noaudio-pwn102",
		Source: "gain",
		Flags:  []string{"-DPWCLAP_NO_AUDIO=1"},
	})
	if err != nil {
		t.Fatalf("build CLAP no-audio fixture: %v", err)
	}
	noAudio, err := NewPluginInstance(pluginTestConfig(t, noAudioPath))
	if err != nil {
		t.Fatalf("NewPluginInstance(no audio): %v", err)
	}
	noAudioInfo := noAudio.Info()
	if noAudioInfo == nil || noAudioInfo.Inputs != 0 || noAudioInfo.Outputs != 0 {
		t.Fatalf("no-audio Info = %+v, want 0 in / 0 out", noAudioInfo)
	}
	if err := noAudio.ProcessFloat(frames, nil, nil); err != nil {
		t.Fatalf("ProcessFloat(no audio): %v", err)
	}
	if err := noAudio.Close(); err != nil {
		t.Fatalf("Close(no audio): %v", err)
	}
}

func TestPluginInstancePluginIDSelectionErrorsAndCleanup(t *testing.T) {
	requireNativeFormatFixtures(t)
	bundledPath, err := clapfixture.Build(clapfixture.Spec{
		Name:   "gain-bundled",
		Source: "gain",
		Flags:  []string{"-DPWCLAP_BUNDLED=1"},
	})
	if err != nil {
		t.Fatalf("build bundled CLAP fixture: %v", err)
	}
	cfg := pluginTestConfig(t, bundledPath)
	cfg.PluginFormat = "clap"
	if _, err := NewPluginInstance(cfg); err == nil {
		t.Fatal("bundled CLAP without plugin ID was accepted")
	} else if !strings.Contains(strings.ToLower(err.Error()), "plugin") {
		t.Fatalf("bundled CLAP without ID error = %v, want a plugin ID error", err)
	}
	cfg.PluginID = "does.not.exist"
	if _, err := NewPluginInstance(cfg); err == nil {
		t.Fatal("nonexistent CLAP plugin ID was accepted")
	}
	cfg.PluginID = "jp.nyarla.plugwith.synth"
	synth, err := NewPluginInstance(cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance(synth): %v", err)
	}
	if info := synth.Info(); info == nil || info.PluginID != cfg.PluginID || info.Name != "Synth" {
		t.Fatalf("synth Info = %+v", info)
	}
	if err := synth.Close(); err != nil {
		t.Fatalf("Close(synth): %v", err)
	}

	// A failed ID selection must still unload the CLAP module.
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)
	tracedCfg := pluginTestConfig(t, tracedModule)
	tracedCfg.PluginID = "does.not.exist"
	if _, err := NewPluginInstance(tracedCfg); err == nil {
		t.Fatal("nonexistent ID on traced CLAP fixture was accepted")
	}
	if got := readEntryTrace(t, trace); got != "ID" {
		t.Fatalf("entry trace after failed ID selection = %q, want %q", got, "ID")
	}

	vst3Multi, err := vst3fixture.BuildVariant("gain-multi")
	if err != nil {
		t.Fatalf("build VST3 multi-class fixture: %v", err)
	}
	vst3Cfg := pluginTestConfig(t, vst3Multi)
	vst3Cfg.PluginFormat = "vst3"
	if _, err := NewPluginInstance(vst3Cfg); err == nil {
		t.Fatal("multi-class VST3 without plugin ID was accepted")
	}
	vst3Cfg.PluginID = "00000000000000000000000000000000"
	if _, err := NewPluginInstance(vst3Cfg); err == nil {
		t.Fatal("nonexistent VST3 plugin ID was accepted")
	}
	vst3Cfg.PluginID = "123456789abcdef00fedcba987654321"
	clone, err := NewPluginInstance(vst3Cfg)
	if err != nil {
		t.Fatalf("NewPluginInstance(VST3 second class): %v", err)
	}
	if info := clone.Info(); info == nil || info.PluginID != vst3Cfg.PluginID || info.Format != "vst3" {
		t.Fatalf("VST3 clone Info = %+v", info)
	}
	if err := clone.Close(); err != nil {
		t.Fatalf("Close(VST3 clone): %v", err)
	}

	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	vst2Cfg := pluginTestConfig(t, vst2Path)
	vst2Cfg.PluginID = "not.allowed"
	if _, err := NewPluginInstance(vst2Cfg); err == nil {
		t.Fatal("VST2 with plugin ID was accepted")
	} else if !strings.Contains(err.Error(), "vst2") {
		t.Fatalf("VST2 ID error = %v, want vst2 rejection", err)
	}
}

func TestPluginHostRunPWN102StructuredErrorsRecover(t *testing.T) {
	requireNativeFormatFixtures(t)
	bundledPath, err := clapfixture.Build(clapfixture.Spec{
		Name:   "gain-bundled",
		Source: "gain",
		Flags:  []string{"-DPWCLAP_BUNDLED=1"},
	})
	if err != nil {
		t.Fatalf("build bundled CLAP fixture: %v", err)
	}
	cfg := pluginTestConfig(t, bundledPath)
	session, _ := startPluginHostTestSession(t, cfg)

	session.expectError(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{
		Plugin: &pluginhost.PluginSelection{Format: pluginhost.PluginFormatCLAP, Path: bundledPath},
	}, proto.ErrorCodePluginLoadFailed)
	session.expectError(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{
		Plugin: &pluginhost.PluginSelection{Format: pluginhost.PluginFormatCLAP, Path: bundledPath, ID: "does.not.exist"},
	}, proto.ErrorCodePluginLoadFailed)
	created := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{
		Plugin: &pluginhost.PluginSelection{Format: pluginhost.PluginFormatCLAP, Path: bundledPath, ID: "jp.nyarla.plugwith.gain"},
	})
	if info, ok := created.Result.(*pluginhost.InstanceInfo); !ok || info == nil ||
		info.PluginID != "jp.nyarla.plugwith.gain" || info.Format != pluginhost.PluginFormatCLAP {
		t.Fatalf("create result = %#v", created.Result)
	}

	vst2Path, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build VST2 fixture: %v", err)
	}
	raw := fmt.Sprintf(`{"v":1,"type":"instance.create","id":"bad-vst2-id","payload":{"plugin":{"format":"vst2","path":%q,"id":"not.allowed"}}}`, vst2Path)
	// Send the invalid VST2 ID selection on a fresh host so the existing
	// instance conflict does not mask the selection validation error.
	var input bytes.Buffer
	input.WriteString(raw + "\n")
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var out bytes.Buffer
	if err := Run(pluginTestConfig(t, gainModule), &input, &out, Options{}); err != nil {
		t.Fatalf("Run(vst2 id): %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 3 || msgs[1].Type != pluginhost.TypeError || msgs[1].ReplyTo != "bad-vst2-id" ||
		msgs[1].Error == nil || msgs[1].Error.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("VST2 ID messages = %#v", msgs)
	}

	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPluginHostRunPWN102ActivationFailureReleasesPlugin(t *testing.T) {
	requireNativeFormatFixtures(t)
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)
	t.Setenv("PWCLAP_REJECT_SAMPLE_RATE", strconv.FormatUint(48000, 10))
	cfg := pluginTestConfig(t, tracedModule)
	var input bytes.Buffer
	input.Write(frameLine(t, mustRequest(t, "create-1", pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})))
	input.Write(frameLine(t, mustRequest(t, "ping-1", pluginhost.TypePing, &pluginhost.Ping{})))
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var out bytes.Buffer
	if err := Run(cfg, &input, &out, Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, out.Bytes())
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4: %#v", len(msgs), msgs)
	}
	if msgs[1].Type != pluginhost.TypeError || msgs[1].Error == nil ||
		msgs[1].Error.Code != proto.ErrorCodePluginLoadFailed {
		t.Fatalf("activate failure response = %#v", msgs[1])
	}
	if msgs[2].Type != pluginhost.TypePing || msgs[2].Error != nil {
		t.Fatalf("ping after activate failure = %#v", msgs[2])
	}
	if msgs[3].Type != pluginhost.TypeShutdown || msgs[3].Error != nil {
		t.Fatalf("shutdown after activate failure = %#v", msgs[3])
	}
	if got := readEntryTrace(t, trace); got != "ID" {
		t.Fatalf("entry trace after failed activation = %q, want %q", got, "ID")
	}
}

func TestPluginInstanceUsesConfiguredOpenOptions(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("native CLAP fixture is not available on %s", runtime.GOOS)
	}
	requireNativeFormatFixtures(t)
	trace := filepath.Join(t.TempDir(), "entry-trace")
	t.Setenv("PWCLAP_ENTRY_TRACE", trace)
	cfg := pluginTestConfig(t, tracedModule)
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
	if info == nil || info.SampleRate != 44100 || info.FramesPerPacket != 64 {
		t.Fatalf("Info = %+v, want 44100 Hz / 64 frames", info)
	}
	_ = os.Remove(trace)
}
