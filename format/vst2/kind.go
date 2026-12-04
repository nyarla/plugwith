package vst2

import (
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

// kindOf classifies a plugin. The synth flag wins over the category because
// some instruments report kPlugCategEffect (or no category at all).
func kindOf(category vst2.PluginCategory, flags vst2.PluginFlag) host.Kind {
	if flags&vst2.PluginIsSynth != 0 {
		return host.KindInstrument
	}
	switch category {
	case vst2.PluginCategorySynth:
		return host.KindInstrument
	case vst2.PluginCategoryEffect:
		return host.KindEffect
	case vst2.PluginCategoryAnalysis:
		return host.KindAnalysis
	case vst2.PluginCategoryMastering:
		return host.KindMastering
	case vst2.PluginCategorySpacializer:
		return host.KindSpacializer
	case vst2.PluginCategoryRoomFx:
		return host.KindRoomFx
	case vst2.PluginCategorySurroundFx:
		return host.KindSurroundFx
	case vst2.PluginCategoryRestoration:
		return host.KindRestoration
	case vst2.PluginCategoryOfflineProcess:
		return host.KindOfflineProcess
	case vst2.PluginCategoryShell:
		return host.KindShell
	case vst2.PluginCategoryGenerator:
		return host.KindGenerator
	default:
		return host.KindUnknown
	}
}

// CanReceiveMIDI reports whether the plugin accepts MIDI or other VST events.
// Instruments are assumed to accept MIDI even when they do not answer the
// capability query, which is common for older plugins.
func (i *Info) CanReceiveMIDI() bool {
	if i == nil {
		return false
	}
	if i.Kind.IsInstrument() || i.MIDIInputChannels > 0 {
		return true
	}
	return i.capabilityAnsweredYes(vst2.PluginCanReceiveEvents) ||
		i.capabilityAnsweredYes(vst2.PluginCanReceiveMIDIEvent)
}

// CanSendMIDI reports whether the plugin can send MIDI or other VST events to
// the host.
func (i *Info) CanSendMIDI() bool {
	if i == nil {
		return false
	}
	if i.MIDIOutputChannels > 0 {
		return true
	}
	return i.capabilityAnsweredYes(vst2.PluginCanSendEvents) ||
		i.capabilityAnsweredYes(vst2.PluginCanSendMIDIEvent)
}

func (i *Info) capabilityAnsweredYes(name vst2.PluginCanDoString) bool {
	for _, c := range i.Capabilities {
		if c.Name == string(name) {
			return c.Answer > 0
		}
	}
	return false
}
