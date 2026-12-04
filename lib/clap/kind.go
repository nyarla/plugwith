package clap

// Kind classifies a plugin from its CLAP descriptor feature keywords.
type Kind string

const (
	KindUnknown    Kind = "unknown"
	KindInstrument Kind = "instrument"
	KindEffect     Kind = "effect"
	KindAnalysis   Kind = "analysis"
	KindMastering  Kind = "mastering"
)

// String returns the stable lower-case name of the kind.
func (k Kind) String() string { return string(k) }

// IsInstrument reports whether the plugin is an instrument.
func (k Kind) IsInstrument() bool { return k == KindInstrument }

// KindOf classifies a plugin from its descriptor features. CLAP has no direct
// equivalent of the VST2 plugin category; the standard feature keywords are
// documented in clap/plugin-features.h. The first matching rule wins because
// descriptors often list a category and a sub-category together.
func KindOf(features []string) Kind {
	has := func(name string) bool {
		for _, feature := range features {
			if feature == name {
				return true
			}
		}
		return false
	}

	switch {
	case has("instrument"), has("synthesizer"), has("sampler"), has("drum-machine"):
		return KindInstrument
	case has("note-detector"), has("analyzer"):
		return KindAnalysis
	case has("mastering"):
		return KindMastering
	case has("audio-effect"), has("note-effect"):
		return KindEffect
	default:
		return KindUnknown
	}
}
