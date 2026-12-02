package clap

import (
	"testing"

	"github.com/nyarla/plugwith/host"
)

func TestKindOf(t *testing.T) {
	tests := []struct {
		features []string
		want     host.Kind
	}{
		{[]string{"instrument", "synthesizer"}, host.KindInstrument},
		{[]string{"audio-effect", "reverb"}, host.KindEffect},
		{[]string{"note-effect"}, host.KindEffect},
		{[]string{"note-detector"}, host.KindAnalysis},
		{[]string{"analyzer"}, host.KindAnalysis},
		{[]string{"audio-effect", "mastering"}, host.KindMastering},
		{nil, host.KindUnknown},
	}
	for _, test := range tests {
		if got := kindOf(test.features); got != test.want {
			t.Errorf("kindOf(%v) = %q, want %q", test.features, got, test.want)
		}
	}
}
