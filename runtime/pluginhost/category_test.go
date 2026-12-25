package pluginhost

import (
	"testing"

	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestVST2Category(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		kind host.Kind
		want int32
	}{
		{"effect", host.KindEffect, int32(vst2.PluginCategoryEffect)},
		{"instrument", host.KindInstrument, int32(vst2.PluginCategorySynth)},
		{"analysis", host.KindAnalysis, int32(vst2.PluginCategoryAnalysis)},
		{"mastering", host.KindMastering, int32(vst2.PluginCategoryMastering)},
		{"spacializer", host.KindSpacializer, int32(vst2.PluginCategorySpacializer)},
		{"room-fx", host.KindRoomFx, int32(vst2.PluginCategoryRoomFx)},
		{"surround-fx", host.KindSurroundFx, int32(vst2.PluginCategorySurroundFx)},
		{"restoration", host.KindRestoration, int32(vst2.PluginCategoryRestoration)},
		{"offline-process", host.KindOfflineProcess, int32(vst2.PluginCategoryOfflineProcess)},
		{"shell", host.KindShell, int32(vst2.PluginCategoryShell)},
		{"generator", host.KindGenerator, int32(vst2.PluginCategoryGenerator)},
		{"unknown", host.KindUnknown, int32(vst2.PluginCategoryUnknown)},
		{"empty", "", int32(vst2.PluginCategoryUnknown)},
		{"unrecognized", host.Kind("future-kind"), int32(vst2.PluginCategoryUnknown)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := vst2Category(tc.kind); got != tc.want {
				t.Fatalf("vst2Category(%q) = %d, want %d", tc.kind, got, tc.want)
			}
		})
	}
}
