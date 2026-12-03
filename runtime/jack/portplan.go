package jack

import (
	"errors"
	"fmt"

	vst2host "github.com/nyarla/plugwith/format/vst2"
)

// portPlan describes the JACK ports that reflect a VST2 plugin's type and
// declared connectivity.
type portPlan struct {
	audioIn  int
	audioOut int
	midiIn   bool
	midiOut  bool
}

// makeVST2PortPlan builds the JACK ports that reflect a VST2 plugin's type
// and declared connectivity.
func makeVST2PortPlan(info *vst2host.Info) (portPlan, error) {
	if info == nil {
		return portPlan{}, errors.New("plugin information is missing")
	}
	if !info.HeaderAvailable {
		return portPlan{}, errors.New("cannot determine the plugin audio I/O on this platform")
	}
	if info.Inputs < 0 || info.Outputs < 0 {
		return portPlan{}, fmt.Errorf("invalid plugin I/O: %d in / %d out", info.Inputs, info.Outputs)
	}

	plan := portPlan{
		audioIn:  info.Inputs,
		audioOut: info.Outputs,
		// CanReceiveMIDI treats instruments as receiving MIDI even when the
		// plugin does not answer the capability query.
		midiIn: info.CanReceiveMIDI(),
		// A synth may also emit MIDI (arpeggiators, MIDI effects, ...), but
		// only create an output port when the plugin actually says it can.
		midiOut: info.CanSendMIDI(),
	}
	if plan.audioIn == 0 && plan.audioOut == 0 && !plan.midiIn && !plan.midiOut {
		return portPlan{}, errors.New("plugin exposes no usable JACK ports")
	}
	return plan, nil
}
