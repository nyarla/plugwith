package vst3

import core "github.com/nyarla/plugwith/lib/vst3"

// Bus media types, directions and types as they appear in Info.Buses and the
// JSON output. They are stable strings so the information survives the probe
// child process boundary and is usable without importing lib/vst3.
const (
	BusMediaAudio = "audio"
	BusMediaEvent = "event"

	BusDirectionInput  = "input"
	BusDirectionOutput = "output"

	// BusTypeMain is the main signal path. BusTypeAux is an auxiliary bus.
	// An auxiliary audio input is a sidechain input; an auxiliary audio
	// output is an additional output of an instrument or similar plugin.
	BusTypeMain = "main"
	BusTypeAux  = "aux"
)

// Bus describes one audio or event bus of a VST3 component. Buses are kept in
// the order the component reports them: audio inputs, audio outputs, event
// inputs and event outputs. Channels of the audio buses are the flat channel
// order used by ProcessFloat and ProcessDouble.
type Bus struct {
	MediaType string `json:"mediaType"`
	Direction string `json:"direction"`
	BusType   string `json:"busType"`
	// Index is the index within the media type and direction.
	Index    int    `json:"index"`
	Channels int    `json:"channels"`
	Name     string `json:"name,omitempty"`
}

// IsSidechain reports whether the bus is an auxiliary audio input. JACK
// clients expose those channels as sidechain_in_* ports.
func (b Bus) IsSidechain() bool {
	return b.MediaType == BusMediaAudio &&
		b.Direction == BusDirectionInput &&
		b.BusType == BusTypeAux
}

// busesFromCore converts the lib/vst3 buses. The result owns its slice so
// mutating an Info does not change the lib/vst3 instance.
func busesFromCore(buses []core.Bus) []Bus {
	if len(buses) == 0 {
		return nil
	}
	out := make([]Bus, 0, len(buses))
	for _, bus := range buses {
		out = append(out, Bus{
			MediaType: bus.MediaType.String(),
			Direction: bus.Direction.String(),
			BusType:   bus.Type.String(),
			Index:     bus.Index,
			Channels:  bus.Channels,
			Name:      bus.Name,
		})
	}
	return out
}
