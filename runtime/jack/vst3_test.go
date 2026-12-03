package jack

import (
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

func TestMakeVST3PortPlan(t *testing.T) {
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
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := makeVST3PortPlan(tc.info)
			if err != nil {
				t.Fatalf("makeVST3PortPlan: %v", err)
			}
			if got != tc.want {
				t.Fatalf("makeVST3PortPlan = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestMakeVST3PortPlanErrors(t *testing.T) {
	for _, info := range []*vst3host.Info{
		nil,
		{Inputs: -1, Outputs: 2},
		{},
	} {
		if _, err := makeVST3PortPlan(info); err == nil {
			t.Errorf("makeVST3PortPlan(%+v) returned no error", info)
		}
	}
}

func TestVST3EventSlice(t *testing.T) {
	events := []vst3host.MIDIEvent{
		{Frame: 0, Data: []byte{0x90, 60, 100}},
		{Frame: 4, Data: []byte{0x80, 60, 0}},
		{Frame: 8, Data: []byte{0x90, 62, 90}},
	}
	got := vst3EventSlice(events, 4, 4)
	if len(got) != 1 {
		t.Fatalf("vst3EventSlice returned %d events, want 1", len(got))
	}
	if got[0].Frame != 0 || got[0].Data[1] != 60 {
		t.Errorf("vst3EventSlice = %+v", got[0])
	}
	if got := vst3EventSlice(events, 8, 4); len(got) != 1 || got[0].Frame != 0 {
		t.Errorf("second slice = %+v", got)
	}
}

func TestVST3ClientName(t *testing.T) {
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
