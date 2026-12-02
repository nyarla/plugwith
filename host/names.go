package host

import (
	"fmt"

	"pipelined.dev/audio/vst2"
)

var categoryNames = map[vst2.PluginCategory]string{
	vst2.PluginCategoryUnknown:        "Unknown",
	vst2.PluginCategoryEffect:         "Effect",
	vst2.PluginCategorySynth:          "Instrument",
	vst2.PluginCategoryAnalysis:       "Analysis",
	vst2.PluginCategoryMastering:      "Mastering",
	vst2.PluginCategorySpacializer:    "Spacializer",
	vst2.PluginCategoryRoomFx:         "RoomFx",
	vst2.PluginCategorySurroundFx:     "SurroundFx",
	vst2.PluginCategoryRestoration:    "Restoration",
	vst2.PluginCategoryOfflineProcess: "OfflineProcess",
	vst2.PluginCategoryShell:          "Shell",
	vst2.PluginCategoryGenerator:      "Generator",
}

// CategoryName returns a human readable name of the plugin category.
func CategoryName(c vst2.PluginCategory) string {
	if name, ok := categoryNames[c]; ok {
		return name
	}
	return fmt.Sprintf("Unknown(%d)", int64(c))
}

var flagNames = []struct {
	flag vst2.PluginFlag
	name string
}{
	{vst2.PluginHasEditor, "hasEditor"},
	{vst2.PluginFloatProcessing, "floatProcessing"},
	{vst2.PluginProgramChunks, "programChunks"},
	{vst2.PluginIsSynth, "isSynth"},
	{vst2.PluginNoSoundInStop, "noSoundInStop"},
	{vst2.PluginDoubleProcessing, "doubleProcessing"},
}

// FlagNames returns the names of the set plugin flags.
func FlagNames(f vst2.PluginFlag) []string {
	names := make([]string, 0, len(flagNames))
	for _, fn := range flagNames {
		if f&fn.flag != 0 {
			names = append(names, fn.name)
		}
	}
	return names
}
