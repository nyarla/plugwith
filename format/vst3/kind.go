package vst3

import (
	"strings"

	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/vst3"
)

// kindOf classifies a plugin from its VST3 sub-category keywords. The
// sub-categories are documented in pluginterfaces/vst/ivstaudioprocessor.h
// (kFx, kInstrument, kFxAnalyzer, ...); the first matching rule wins because
// a class often lists a category and a sub-category together.
//
// The classification itself lives in lib/vst3.ClassInfo.Kind so this package
// only translates the local Kind vocabulary into host.Kind.
func kindOf(subCategories []string) host.Kind {
	return kindFromCore(core.ClassInfo{SubCategory: strings.Join(subCategories, "|")}.Kind())
}

// kindFromCore translates a lib/vst3 Kind into the host vocabulary.
func kindFromCore(kind core.Kind) host.Kind {
	switch kind {
	case core.KindInstrument:
		return host.KindInstrument
	case core.KindEffect:
		return host.KindEffect
	case core.KindAnalysis:
		return host.KindAnalysis
	case core.KindMastering:
		return host.KindMastering
	case core.KindSurroundFx:
		return host.KindSurroundFx
	case core.KindSpatializer:
		return host.KindSpacializer
	case core.KindRestoration:
		return host.KindRestoration
	case core.KindOfflineProcess:
		return host.KindOfflineProcess
	case core.KindGenerator:
		return host.KindGenerator
	default:
		return host.KindUnknown
	}
}
