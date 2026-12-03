// Package host defines the host-side vocabulary shared by the plugin format
// implementations under format/.
package host

// Kind is the kind of plugin. It combines the format specific category with
// the flags that identify instruments, because plugins are not consistent
// about which of them they fill in.
type Kind string

const (
	// KindInstrument is an instrument plugin (synth, sampler, ...). It
	// normally consumes MIDI and produces audio.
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
