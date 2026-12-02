package clap

import "github.com/nyarla/plugwith/host"

// kindOf classifies a plugin from its descriptor features.
//
// CLAP has no direct equivalent of the VST2 plugin category. The standard
// feature keywords are documented in clap/plugin-features.h; the first
// matching rule wins, because descriptors often list a category and a
// sub-category together.
func kindOf(features []string) host.Kind {
	has := func(name string) bool {
		for _, feature := range features {
			if feature == name {
				return true
			}
		}
		return false
	}

	switch {
	case has("instrument"):
		return host.KindInstrument
	case has("note-detector"), has("analyzer"):
		return host.KindAnalysis
	case has("mastering"):
		return host.KindMastering
	case has("audio-effect"), has("note-effect"):
		return host.KindEffect
	default:
		return host.KindUnknown
	}
}
