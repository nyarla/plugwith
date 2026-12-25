package jack

import (
	"reflect"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

func TestMakeVST3PortPlan(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		info *vst3host.Info
		want portPlan
	}{
		{
			name: "effect",
			info: &vst3host.Info{Inputs: 2, Outputs: 2},
			want: portPlan{audioIn: 2, audioOut: 2},
		},
		{
			name: "instrument",
			info: &vst3host.Info{Outputs: 2, MIDIInputChannels: 1},
			want: portPlan{audioOut: 2, midiIn: true},
		},
		{
			name: "midi effect",
			info: &vst3host.Info{MIDIInputChannels: 1, MIDIOutputChannels: 1},
			want: portPlan{midiIn: true, midiOut: true},
		},
		{
			name: "effect with sidechain",
			info: &vst3host.Info{Inputs: 4, Outputs: 2},
			want: portPlan{audioIn: 4, audioOut: 2},
		},
		{
			name: "buses with sidechain and event ports",
			info: &vst3host.Info{Buses: []vst3host.Bus{
				{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
				{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeAux, Index: 1, Channels: 1, Name: "Mono Side"},
				{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionOutput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 2},
				{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 1},
				{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionOutput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 1},
			}},
			want: portPlan{
				audioIn: 3, audioOut: 2, midiIn: true, midiOut: true,
				audioInSidechain: []bool{false, false, true},
			},
		},
		{
			name: "buses ignore zero-channel event buses",
			info: &vst3host.Info{Buses: []vst3host.Bus{
				{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionOutput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 2},
				{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 0},
			}},
			want: portPlan{audioOut: 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := makeVST3PortPlan(tc.info)
			if err != nil {
				t.Fatalf("makeVST3PortPlan: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("makeVST3PortPlan = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestMakeVST3PortPlanErrors(t *testing.T) {
	t.Parallel()
	for _, info := range []*vst3host.Info{
		nil,
		{Inputs: -1, Outputs: 2},
		{},
		{Buses: []vst3host.Bus{
			{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, Channels: -1},
		}},
		{Buses: []vst3host.Bus{
			{MediaType: "video", Direction: vst3host.BusDirectionInput, Channels: 1},
		}},
		{Buses: []vst3host.Bus{
			{MediaType: vst3host.BusMediaAudio, Direction: "sideways", Channels: 1},
		}},
	} {
		if _, err := makeVST3PortPlan(info); err == nil {
			t.Errorf("makeVST3PortPlan(%+v) returned no error", info)
		}
	}
}

func TestVST3AudioInputPortNames(t *testing.T) {
	t.Parallel()
	plan := portPlan{
		audioIn:          3,
		audioInSidechain: []bool{false, false, true},
	}
	for channel, want := range map[int]string{
		1: "audio_in_1",
		2: "audio_in_2",
		3: "sidechain_in_1",
	} {
		if got := plan.audioInPortName(channel); got != want {
			t.Errorf("audioInPortName(%d) = %q, want %q", channel, got, want)
		}
	}
	// Without bus information every channel keeps the original flat name.
	flat := portPlan{audioIn: 2}
	if got := flat.audioInPortName(2); got != "audio_in_2" {
		t.Errorf("flat audioInPortName(2) = %q", got)
	}
}

func TestVST3EventSlice(t *testing.T) {
	t.Parallel()
	runtime := &vst3Runtime{}
	events := []vst3host.MIDIEvent{
		{Frame: 0, Data: []byte{0x90, 60, 100}},
		{Frame: 4, Data: []byte{0x80, 60, 0}},
		{Frame: 8, Data: []byte{0x90, 62, 90}},
	}
	got := runtime.vst3EventSlice(events, 4, 4)
	if len(got) != 1 {
		t.Fatalf("vst3EventSlice returned %d events, want 1", len(got))
	}
	if got[0].Frame != 0 || got[0].Data[1] != 60 {
		t.Errorf("vst3EventSlice = %+v", got[0])
	}
	if got := runtime.vst3EventSlice(events, 8, 4); len(got) != 1 || got[0].Frame != 0 {
		t.Errorf("second slice = %+v", got)
	}
}

func TestVST3ClientName(t *testing.T) {
	t.Parallel()
	info := &vst3host.Info{PluginName: "My Synth: 1", FileName: "synth.vst3"}
	if got, want := vst3ClientName("", info), "My_Synth__1"; got != want {
		t.Errorf("vst3ClientName = %q, want %q", got, want)
	}
	if got, want := vst3ClientName("custom-name", info), "custom-name"; got != want {
		t.Errorf("vst3ClientName = %q, want %q", got, want)
	}
	if got := vst3ClientName("", &vst3host.Info{}); got != "plugwith" {
		t.Errorf("vst3ClientName = %q, want plugwith", got)
	}
}
