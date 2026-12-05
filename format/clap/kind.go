package clap

import (
	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/clap"
)

// hostKindOf converts a lib/clap.Kind to the format-independent host.Kind.
func hostKindOf(kind core.Kind) host.Kind {
	switch kind {
	case core.KindInstrument:
		return host.KindInstrument
	case core.KindEffect:
		return host.KindEffect
	case core.KindAnalysis:
		return host.KindAnalysis
	case core.KindMastering:
		return host.KindMastering
	default:
		return host.KindUnknown
	}
}
