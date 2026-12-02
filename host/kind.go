package host

import "pipelined.dev/audio/vst2"

// Kind is the kind of VST2 plugin. It combines the plugin category with the
// effFlagsIsSynth flag, because plugins are not consistent about which of the
// two they fill in.
type Kind string

const (
	// KindInstrument is a VST instrument (synth, sampler, ...). It normally
	// consumes MIDI and produces audio.
	KindInstrument Kind = "instrument"
	// KindEffect is an audio effect (including dynamics, reverb, ...).
	KindEffect Kind = "effect"
	// KindAnalysis is a scope, tuner or similar analysis plugin.
	KindAnalysis Kind = "analysis"
	// KindMastering is a mastering processor.
	KindMastering Kind = "mastering"
	// KindSpacializer is a panner or similar spatial processor.
	KindSpacializer Kind = "spacializer"
	// KindRoomFx is a delay or reverb.
	KindRoomFx Kind = "room-fx"
	// KindSurroundFx is a dedicated surround processor.
	KindSurroundFx Kind = "surround-fx"
	// KindRestoration is a denoiser or other restoration processor.
	KindRestoration Kind = "restoration"
	// KindOfflineProcess is a plugin that only makes sense for offline
	// processing.
	KindOfflineProcess Kind = "offline-process"
	// KindShell is a shell plugin that exposes other plugins.
	KindShell Kind = "shell"
	// KindGenerator is a tone generator.
	KindGenerator Kind = "generator"
	// KindUnknown is used when the plugin does not report a known category.
	KindUnknown Kind = "unknown"
)

// String implements fmt.Stringer.
func (k Kind) String() string { return string(k) }

// IsInstrument reports whether k is an instrument.
func (k Kind) IsInstrument() bool { return k == KindInstrument }

// kindOf classifies a plugin. The synth flag wins over the category because
// some instruments report kPlugCategEffect (or no category at all).
func kindOf(category vst2.PluginCategory, flags vst2.PluginFlag) Kind {
	if flags&vst2.PluginIsSynth != 0 {
		return KindInstrument
	}
	switch category {
	case vst2.PluginCategorySynth:
		return KindInstrument
	case vst2.PluginCategoryEffect:
		return KindEffect
	case vst2.PluginCategoryAnalysis:
		return KindAnalysis
	case vst2.PluginCategoryMastering:
		return KindMastering
	case vst2.PluginCategorySpacializer:
		return KindSpacializer
	case vst2.PluginCategoryRoomFx:
		return KindRoomFx
	case vst2.PluginCategorySurroundFx:
		return KindSurroundFx
	case vst2.PluginCategoryRestoration:
		return KindRestoration
	case vst2.PluginCategoryOfflineProcess:
		return KindOfflineProcess
	case vst2.PluginCategoryShell:
		return KindShell
	case vst2.PluginCategoryGenerator:
		return KindGenerator
	default:
		return KindUnknown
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
