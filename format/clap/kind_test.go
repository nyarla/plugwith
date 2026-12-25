package clap

import (
	"testing"

	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/clap"
)

func TestKindOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		features []string
		want     host.Kind
	}{
		{[]string{"instrument", "synthesizer"}, host.KindInstrument},
		{[]string{"synthesizer"}, host.KindInstrument},
		{[]string{"sampler"}, host.KindInstrument},
		{[]string{"drum-machine"}, host.KindInstrument},
		{[]string{"audio-effect", "reverb"}, host.KindEffect},
		{[]string{"note-effect"}, host.KindEffect},
		{[]string{"note-detector"}, host.KindAnalysis},
		{[]string{"analyzer"}, host.KindAnalysis},
		{[]string{"audio-effect", "mastering"}, host.KindMastering},
		{[]string{"utility"}, host.KindUnknown},
		{nil, host.KindUnknown},
	}
	for _, test := range tests {
		if got := hostKindOf(core.KindOf(test.features)); got != test.want {
			t.Errorf("kindOf(%v) = %q, want %q", test.features, got, test.want)
		}
	}
}
