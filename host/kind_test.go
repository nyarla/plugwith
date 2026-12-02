package host

import (
	"testing"

	"pipelined.dev/audio/vst2"
)

func TestKind(t *testing.T) {
	for _, tc := range []struct {
		category vst2.PluginCategory
		flags    vst2.PluginFlag
		want     Kind
	}{
		{vst2.PluginCategoryEffect, 0, KindEffect},
		{vst2.PluginCategorySynth, 0, KindInstrument},
		{vst2.PluginCategoryEffect, vst2.PluginIsSynth, KindInstrument},
		{vst2.PluginCategoryAnalysis, 0, KindAnalysis},
		{vst2.PluginCategoryMastering, 0, KindMastering},
		{vst2.PluginCategorySpacializer, 0, KindSpacializer},
		{vst2.PluginCategoryRoomFx, 0, KindRoomFx},
		{vst2.PluginCategorySurroundFx, 0, KindSurroundFx},
		{vst2.PluginCategoryRestoration, 0, KindRestoration},
		{vst2.PluginCategoryOfflineProcess, 0, KindOfflineProcess},
		{vst2.PluginCategoryShell, 0, KindShell},
		{vst2.PluginCategoryGenerator, 0, KindGenerator},
		{vst2.PluginCategoryUnknown, 0, KindUnknown},
	} {
		if got := kindOf(tc.category, tc.flags); got != tc.want {
			t.Errorf("kindOf(%v, %v) = %q, want %q", tc.category, tc.flags, got, tc.want)
		}
	}
}

func TestMIDICapabilities(t *testing.T) {
	instrument := &Info{Kind: KindInstrument}
	if !instrument.CanReceiveMIDI() {
		t.Error("instrument does not receive MIDI")
	}
	if instrument.CanSendMIDI() {
		t.Error("instrument sends MIDI without reporting the capability")
	}

	effect := &Info{
		Kind: KindEffect,
		Capabilities: []Capability{
			{Name: string(vst2.PluginCanReceiveMIDIEvent), Answer: 1},
			{Name: string(vst2.PluginCanSendMIDIEvent), Answer: -1},
		},
	}
	if !effect.CanReceiveMIDI() {
		t.Error("effect does not receive MIDI despite answering yes")
	}
	if effect.CanSendMIDI() {
		t.Error("effect sends MIDI despite answering no")
	}

	channels := &Info{Kind: KindUnknown, MIDIInputChannels: 1, MIDIOutputChannels: 1}
	if !channels.CanReceiveMIDI() || !channels.CanSendMIDI() {
		t.Error("MIDI channel counts were not used")
	}
}
