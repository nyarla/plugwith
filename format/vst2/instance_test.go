package vst2

import (
	"testing"

	"pipelined.dev/audio/vst2"
)

func TestOpenProcess(t *testing.T) {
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
