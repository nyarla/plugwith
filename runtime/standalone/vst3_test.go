package standalone

import (
	"bytes"
	"strings"
	"testing"

	vst3host "github.com/nyarla/plugwith/format/vst3"
)

func TestVST3BusSummary(t *testing.T) {
	t.Parallel()
	if got := vst3BusSummary(nil); got != "none" {
		t.Errorf("vst3BusSummary(nil) = %q", got)
	}
	buses := []vst3host.Bus{
		{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Channels: 2},
		{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeAux, Channels: 1},
		{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionOutput, BusType: vst3host.BusTypeMain, Channels: 2},
		{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Channels: 1},
		{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Channels: 1},
		{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionOutput, BusType: vst3host.BusTypeMain, Channels: 1},
	}
	want := "2 audio in, 1 audio out, 2 event in, 1 event out"
	if got := vst3BusSummary(buses); got != want {
		t.Errorf("vst3BusSummary = %q, want %q", got, want)
	}
	// A disabled bus does not contribute a port, so it must not appear in
	// the summary that sits next to the channel totals.
	if got := vst3BusSummary([]vst3host.Bus{
		{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionOutput, BusType: vst3host.BusTypeMain, Channels: 2},
		{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Channels: 0},
	}); got != "1 audio out" {
		t.Errorf("vst3BusSummary with a zero-channel bus = %q", got)
	}
}

func TestWriteVST3InfoBuses(t *testing.T) {
	t.Parallel()
	info := &vst3host.Info{
		Path:               "/plugins/Gain.vst3",
		Format:             vst3host.Format,
		PluginName:         "Gain",
		Inputs:             3,
		Outputs:            2,
		MIDIInputChannels:  2,
		MIDIOutputChannels: 1,
		Buses: []vst3host.Bus{
			{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
			{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeAux, Index: 1, Channels: 1, Name: "Mono Side"},
			{MediaType: vst3host.BusMediaEvent, Direction: vst3host.BusDirectionInput, BusType: vst3host.BusTypeMain, Index: 0, Channels: 1, Name: "MIDI"},
		},
	}

	var short bytes.Buffer
	writeVST3Info(&short, info, true)
	text := short.String()
	if !strings.Contains(text, "Buses:") || !strings.Contains(text, "2 audio in, 1 event in") {
		t.Errorf("short output is missing the bus summary:\n%s", text)
	}
	if strings.Contains(text, "Mono Side") {
		t.Errorf("short output lists bus details:\n%s", text)
	}

	var full bytes.Buffer
	writeVST3Info(&full, info, false)
	text = full.String()
	for _, want := range []string{"Buses:", "Mono Side", "aux"} {
		if !strings.Contains(text, want) {
			t.Errorf("full output is missing %q:\n%s", want, text)
		}
	}
}
