package vst2

import (
	"testing"

	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		category vst2.PluginCategory
		flags    vst2.PluginFlag
		want     host.Kind
	}{
		{vst2.PluginCategoryEffect, 0, host.KindEffect},
		{vst2.PluginCategorySynth, 0, host.KindInstrument},
		{vst2.PluginCategoryEffect, vst2.PluginIsSynth, host.KindInstrument},
		{vst2.PluginCategoryAnalysis, 0, host.KindAnalysis},
		{vst2.PluginCategoryMastering, 0, host.KindMastering},
		{vst2.PluginCategorySpacializer, 0, host.KindSpacializer},
		{vst2.PluginCategoryRoomFx, 0, host.KindRoomFx},
		{vst2.PluginCategorySurroundFx, 0, host.KindSurroundFx},
		{vst2.PluginCategoryRestoration, 0, host.KindRestoration},
		{vst2.PluginCategoryOfflineProcess, 0, host.KindOfflineProcess},
		{vst2.PluginCategoryShell, 0, host.KindShell},
		{vst2.PluginCategoryGenerator, 0, host.KindGenerator},
		{vst2.PluginCategoryUnknown, 0, host.KindUnknown},
	} {
		if got := kindOf(tc.category, tc.flags); got != tc.want {
			t.Errorf("kindOf(%v, %v) = %q, want %q", tc.category, tc.flags, got, tc.want)
		}
	}
}

func TestMIDICapabilities(t *testing.T) {
	t.Parallel()
	instrument := &Info{Kind: host.KindInstrument}
	if !instrument.CanReceiveMIDI() {
		t.Error("instrument does not receive MIDI")
	}
	if instrument.CanSendMIDI() {
		t.Error("instrument sends MIDI without reporting the capability")
	}

	effect := &Info{
		Kind: host.KindEffect,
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

	channels := &Info{Kind: host.KindUnknown, MIDIInputChannels: 1, MIDIOutputChannels: 1}
	if !channels.CanReceiveMIDI() || !channels.CanSendMIDI() {
		t.Error("MIDI channel counts were not used")
	}
}
