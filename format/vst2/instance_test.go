package vst2

import (
	"strings"
	"testing"

	"github.com/nyarla/plugwith/lib/vst2"
)

func TestInstanceUsesLocalEffectHeader(t *testing.T) {
	t.Parallel()
	path := buildFixture(t)
	inst, err := Open(path, Options{SampleRate: 48000, BufferSize: 64})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	plugin := inst.Plugin()
	if plugin == nil {
		_ = inst.Close()
		t.Fatal("Plugin returned nil")
	}

	if !vst2.EffectAvailable() {
		t.Skip("AEffect layout is not available on this platform")
	}
	header, ok := plugin.EffectHeader()
	if !ok {
		_ = inst.Close()
		t.Fatal("EffectHeader returned false for a loaded plugin")
	}
	if header.Magic != vst2.EffectMagic {
		t.Errorf("EffectHeader.Magic = %#x, want %#x", header.Magic, vst2.EffectMagic)
	}
	if int(header.NumInputs) != inst.Info.Inputs || int(header.NumOutputs) != inst.Info.Outputs {
		t.Errorf("header I/O = %d/%d, info = %d/%d",
			header.NumInputs, header.NumOutputs, inst.Info.Inputs, inst.Info.Outputs)
	}
	if header.UniqueID != inst.Info.UniqueIDValue || header.Version != inst.Info.Version {
		t.Errorf("header id/version = %#x/%d, info = %#x/%d",
			header.UniqueID, header.Version, inst.Info.UniqueIDValue, inst.Info.Version)
	}
	if plugin.NumInputs() != inst.Info.Inputs || plugin.NumOutputs() != inst.Info.Outputs {
		t.Errorf("plugin I/O accessors = %d/%d", plugin.NumInputs(), plugin.NumOutputs())
	}
	if plugin.UniqueID() != inst.Info.UniqueIDValue || plugin.Version() != inst.Info.Version {
		t.Errorf("plugin id/version accessors = %#x/%d", plugin.UniqueID(), plugin.Version())
	}
	if plugin.Effect() == nil {
		t.Error("Effect returned nil for a loaded plugin")
	}

	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if plugin.Effect() != nil {
		t.Error("Effect returned a pointer after Close")
	}
	if _, ok := plugin.EffectHeader(); ok {
		t.Error("EffectHeader returned true after Close")
	}
	if plugin.NumInputs() != 0 || plugin.NumOutputs() != 0 || plugin.UniqueID() != 0 || plugin.Version() != 0 {
		t.Errorf("accessors after Close = %d/%d/%#x/%d",
			plugin.NumInputs(), plugin.NumOutputs(), plugin.UniqueID(), plugin.Version())
	}
	if got := plugin.Dispatch(vst2.PlugGetPluginName, 0, 0, nil, 0); got != 0 {
		t.Errorf("Dispatch after Close = %d, want 0", got)
	}
}

func TestOpenRejectsDirectory(t *testing.T) {
	t.Parallel()
	inst, err := Open(t.TempDir(), Options{})
	if err == nil {
		if inst != nil {
			_ = inst.Close()
		}
		t.Fatal("Open accepted a directory")
	}
	if inst != nil {
		t.Fatalf("Open returned a non-nil instance with error %v", err)
	}
	if !strings.Contains(err.Error(), "directory") {
		t.Fatalf("Open error = %v, want a directory error", err)
	}
}

func TestOpenRejectsLibraryWithoutEntryPoint(t *testing.T) {
	t.Parallel()
	path := buildSharedLibrary(t, "noentry.c")
	inst, err := Open(path, Options{})
	if err == nil {
		if inst != nil {
			_ = inst.Close()
		}
		t.Fatal("Open accepted a library without VSTPluginMain")
	}
	if inst != nil {
		t.Fatalf("Open returned a non-nil instance with error %v", err)
	}
}

func TestOpenRejectsNullPluginMain(t *testing.T) {
	t.Parallel()
	path := buildSharedLibrary(t, "nullmain.c")
	inst, err := Open(path, Options{})
	if err == nil {
		if inst != nil {
			_ = inst.Close()
		}
		t.Fatal("Open accepted a VSTPluginMain that returns NULL")
	}
	if inst != nil {
		t.Fatalf("Open returned a non-nil instance with error %v", err)
	}
	if !strings.Contains(err.Error(), "instantiate") {
		t.Fatalf("Open error = %v, want an instantiation error", err)
	}
}

func TestOpenProcess(t *testing.T) {
	t.Parallel()
	path := buildFixture(t)

	inst, err := Open(path, Options{SampleRate: 48000, BufferSize: 64})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	plugin := inst.Plugin()
	if plugin == nil {
		t.Fatal("Plugin returned nil")
	}
	plugin.Resume()

	in := vst2.NewFloatBuffer(2, 64)
	defer in.Free()
	out := vst2.NewFloatBuffer(2, 64)
	defer out.Free()

	for channel := 0; channel < 2; channel++ {
		samples := in.Channel(channel)
		for frame := range samples {
			samples[frame] = float32(channel*100 + frame)
		}
	}

	plugin.ProcessFloat(in, out)

	for channel := 0; channel < 2; channel++ {
		got := out.Channel(channel)
		for frame := range got {
			want := float32(channel*100 + frame)
			if got[frame] != want {
				t.Fatalf("output[%d][%d] = %v, want %v", channel, frame, got[frame], want)
			}
		}
	}

	if err := inst.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}
