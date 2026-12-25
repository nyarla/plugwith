package clap

import "testing"

func TestKindOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		features []string
		want     Kind
	}{
		{[]string{"instrument", "synthesizer"}, KindInstrument},
		{[]string{"synthesizer"}, KindInstrument},
		{[]string{"audio-effect", "reverb"}, KindEffect},
		{[]string{"note-effect"}, KindEffect},
		{[]string{"note-detector"}, KindAnalysis},
		{[]string{"analyzer"}, KindAnalysis},
		{[]string{"audio-effect", "mastering"}, KindMastering},
		{nil, KindUnknown},
		{[]string{"unknown-feature"}, KindUnknown},
	}
	for _, test := range tests {
		if got := KindOf(test.features); got != test.want {
			t.Errorf("KindOf(%v) = %q, want %q", test.features, got, test.want)
		}
	}
}

func TestKindString(t *testing.T) {
	t.Parallel()
	if KindInstrument.String() != "instrument" || !KindInstrument.IsInstrument() {
		t.Fatal("KindInstrument helpers are inconsistent")
	}
	if KindEffect.IsInstrument() {
		t.Fatal("KindEffect reported itself as an instrument")
	}
}
