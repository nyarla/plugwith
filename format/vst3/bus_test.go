package vst3

import (
	"reflect"
	"testing"

	core "github.com/nyarla/plugwith/lib/vst3"
)

func TestBusesFromCore(t *testing.T) {
	t.Parallel()
	if got := busesFromCore(nil); got != nil {
		t.Fatalf("busesFromCore(nil) = %+v", got)
	}

	input := []core.Bus{
		{MediaType: core.MediaAudio, Direction: core.BusInput, Type: core.BusMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: core.MediaAudio, Direction: core.BusInput, Type: core.BusAux, Index: 1, Channels: 1, Name: "Mono Side"},
		{MediaType: core.MediaAudio, Direction: core.BusOutput, Type: core.BusMain, Index: 0, Channels: 2},
		{MediaType: core.MediaEvent, Direction: core.BusOutput, Type: core.BusMain, Index: 0, Channels: 1, Name: "MIDI"},
	}
	got := busesFromCore(input)
	want := []Bus{
		{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeAux, Index: 1, Channels: 1, Name: "Mono Side"},
		{MediaType: BusMediaAudio, Direction: BusDirectionOutput, BusType: BusTypeMain, Index: 0, Channels: 2},
		{MediaType: BusMediaEvent, Direction: BusDirectionOutput, BusType: BusTypeMain, Index: 0, Channels: 1, Name: "MIDI"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("busesFromCore = %+v, want %+v", got, want)
	}

	// The conversion copies the buses; the lib/vst3 slice cannot be used to
	// mutate the adapter result and the strings are independent.
	input[0].Name = "mutated"
	if got[0].Name != "Stereo" {
		t.Errorf("busesFromCore aliases the input: %+v", got)
	}
}

func TestBusIsSidechain(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		bus  Bus
		want bool
	}{
		{"aux audio input", Bus{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeAux}, true},
		{"main audio input", Bus{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeMain}, false},
		{"aux audio output", Bus{MediaType: BusMediaAudio, Direction: BusDirectionOutput, BusType: BusTypeAux}, false},
		{"event input", Bus{MediaType: BusMediaEvent, Direction: BusDirectionInput, BusType: BusTypeAux}, false},
		{"zero value", Bus{}, false},
	} {
		if got := tc.bus.IsSidechain(); got != tc.want {
			t.Errorf("%s: IsSidechain = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestOpenMultiBusInfo(t *testing.T) {
	t.Parallel()
	bundle := buildBundle(t, fixtureModule(t, "multibus"))
	inst, err := Open(bundle, OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	info := inst.Info
	if info.Inputs != 3 || info.Outputs != 2 {
		t.Fatalf("I/O = %d/%d, want 3/2", info.Inputs, info.Outputs)
	}
	if info.MIDIInputChannels != 2 || info.MIDIOutputChannels != 1 {
		t.Errorf("MIDI channels = %d/%d, want 2/1", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	want := []Bus{
		{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeAux, Index: 1, Channels: 1, Name: "Mono Side"},
		{MediaType: BusMediaAudio, Direction: BusDirectionOutput, BusType: BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: BusMediaEvent, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 1, Name: "MIDI"},
		{MediaType: BusMediaEvent, Direction: BusDirectionInput, BusType: BusTypeAux, Index: 1, Channels: 1, Name: "MIDI 2"},
		{MediaType: BusMediaEvent, Direction: BusDirectionOutput, BusType: BusTypeMain, Index: 0, Channels: 1, Name: "MIDI"},
	}
	if !reflect.DeepEqual(info.Buses, want) {
		t.Fatalf("Buses = %+v, want %+v", info.Buses, want)
	}
	if !info.Buses[1].IsSidechain() {
		t.Errorf("aux audio input is not marked as sidechain: %+v", info.Buses[1])
	}

}

func TestProbeMultiBusInfo(t *testing.T) {
	t.Parallel()
	bundle := buildBundle(t, fixtureModule(t, "multibus"))
	infos, err := Probe(bundle)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if len(infos) != 1 {
		t.Fatalf("Probe returned %d plugins, want 1", len(infos))
	}
	info := infos[0]
	if len(info.Buses) != 6 {
		t.Fatalf("Buses = %+v", info.Buses)
	}
	if info.Buses[1].BusType != BusTypeAux || info.Buses[1].Channels != 1 {
		t.Errorf("sidechain bus = %+v", info.Buses[1])
	}
}
