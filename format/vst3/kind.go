package vst3

import "github.com/nyarla/plugwith/host"

// kindOf classifies a plugin from its VST3 sub-category keywords. The
// sub-categories are documented in pluginterfaces/vst/ivstaudioprocessor.h
// (kFx, kInstrument, kFxAnalyzer, ...); the first matching rule wins because
// a class often lists a category and a sub-category together.
func kindOf(subCategories []string) host.Kind {
	has := func(name string) bool {
		for _, subCategory := range subCategories {
			if subCategory == name {
				return true
			}
		}
		return false
	}

	switch {
	case has("Instrument"):
		return host.KindInstrument
	case has("Analyzer"):
		return host.KindAnalysis
	case has("Mastering"):
		return host.KindMastering
	case has("Surround"):
		return host.KindSurroundFx
	case has("Spatial"):
		return host.KindSpacializer
	case has("Restoration"):
		return host.KindRestoration
	case has("OnlyOfflineProcess"):
		return host.KindOfflineProcess
	case has("Generator"):
		return host.KindGenerator
	case has("Fx"):
		return host.KindEffect
	default:
		return host.KindUnknown
	}
}
