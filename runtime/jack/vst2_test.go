package jack

import (
	"reflect"
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/internal/midi"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestMakeVST2PortPlan(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		info *vst2host.Info
		want portPlan
	}{
		{
			name: "instrument",
			info: &vst2host.Info{
				HeaderAvailable: true,
				Kind:            host.KindInstrument,
				Inputs:          0,
				Outputs:         2,
			},
			want: portPlan{audioIn: 0, audioOut: 2, midiIn: true},
		},
		{
			name: "instrument with audio input",
			info: &vst2host.Info{
				HeaderAvailable: true,
				Kind:            host.KindInstrument,
				Inputs:          2,
				Outputs:         2,
			},
			want: portPlan{audioIn: 2, audioOut: 2, midiIn: true},
		},
		{
			name: "effect",
			info: &vst2host.Info{
				HeaderAvailable: true,
				Kind:            host.KindEffect,
				Inputs:          2,
				Outputs:         2,
			},
			want: portPlan{audioIn: 2, audioOut: 2},
		},
		{
			name: "effect with midi",
			info: &vst2host.Info{
				HeaderAvailable: true,
				Kind:            host.KindEffect,
				Inputs:          2,
				Outputs:         2,
				Capabilities: []vst2host.Capability{
					{Name: string(vst2.PluginCanReceiveMIDIEvent), Answer: 1},
					{Name: string(vst2.PluginCanSendMIDIEvent), Answer: 1},
				},
			},
			want: portPlan{audioIn: 2, audioOut: 2, midiIn: true, midiOut: true},
		},
		{
			name: "generator",
			info: &vst2host.Info{
				HeaderAvailable: true,
				Kind:            host.KindGenerator,
				Inputs:          0,
				Outputs:         1,
			},
			want: portPlan{audioIn: 0, audioOut: 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := makeVST2PortPlan(tc.info)
			if err != nil {
				t.Fatalf("makeVST2PortPlan: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("makeVST2PortPlan = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestMakeVST2PortPlanErrors(t *testing.T) {
	t.Parallel()
	for _, info := range []*vst2host.Info{
		nil,
		{HeaderAvailable: false, Kind: host.KindEffect, Inputs: 2, Outputs: 2},
		{HeaderAvailable: true, Kind: host.KindUnknown},
	} {
		if _, err := makeVST2PortPlan(info); err == nil {
			t.Errorf("makeVST2PortPlan(%+v) returned no error", info)
		}
	}
}

func TestVST2ClientName(t *testing.T) {
	t.Parallel()
	info := &vst2host.Info{PluginName: "My Synth: 1", FileName: "synth.so"}
	if got, want := vst2ClientName("", info), "My_Synth__1"; got != want {
		t.Errorf("vst2ClientName = %q, want %q", got, want)
	}
	if got, want := vst2ClientName("custom-name", info), "custom-name"; got != want {
		t.Errorf("vst2ClientName = %q, want %q", got, want)
	}
	if got := vst2ClientName("", &vst2host.Info{}); got != "plugwith" {
		t.Errorf("vst2ClientName = %q, want plugwith", got)
	}
}

func TestMIDIMessageLength(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status byte
		want   int
	}{
		{0x90, 3}, // note on
		{0x80, 3}, // note off
		{0xC0, 2}, // program change
		{0xD0, 2}, // channel pressure
		{0xF1, 2}, // MTC quarter frame
		{0xF2, 3}, // song position
		{0xF6, 1}, // tune request
		{0xF8, 1}, // clock
		{0xF0, 0}, // sysex start is variable length and handled separately
		{0x00, 0},
	} {
		if got := midi.MessageLength(tc.status); got != tc.want {
			t.Errorf("midi.MessageLength(%#x) = %d, want %d", tc.status, got, tc.want)
		}
	}
}
