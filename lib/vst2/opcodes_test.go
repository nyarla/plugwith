package vst2

import (
	"testing"

	upstream "pipelined.dev/audio/vst2"
)

func TestLocalOpcodeValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		op   PluginOpcode
		want uint32
	}{
		{PlugOpen, 0},
		{PlugClose, 1},
		{PlugSetProgram, 2},
		{PlugGetProgram, 3},
		{PlugSetProgramName, 4},
		{PlugGetProgramName, 5},
		{PlugGetParamLabel, 6},
		{PlugGetParamDisplay, 7},
		{PlugGetParamName, 8},
		{PlugGetVu, 9},
		{PlugSetSampleRate, 10},
		{PlugSetBufferSize, 11},
		{PlugStateChanged, 12},
		{PlugEditDraw, 16},
		{PlugEditMouse, 17},
		{PlugEditKey, 18},
		{PlugEditTop, 20},
		{PlugEditSleep, 21},
		{PlugIdentify, 22},
		{PlugGetChunk, 23},
		{PlugSetChunk, 24},
		{PlugGetNumProgramCategories, 28},
		{PlugGetProgramNameIndexed, 29},
		{PlugCopyProgram, 30},
		{PlugConnectInput, 31},
		{PlugConnectOutput, 32},
		{PlugGetCurrentPosition, 36},
		{PlugGetDestinationBuffer, 37},
		{PlugSetSpeakerArrangement, 42},
		{PlugSetBlockSizeAndSampleRate, 43},
		{PlugGetErrorText, 46},
		{PlugIdle, 53},
		{PlugGetIcon, 54},
		{PlugSetViewPosition, 55},
		{PlugGetParameterProperties, 56},
		{PlugKeysRequired, 57},
	} {
		if got := uint32(tc.op); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.op, got, tc.want)
		}
	}
}

func TestExportedOpcodesMatchUpstream(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		local    PluginOpcode
		upstream upstream.PluginOpcode
	}{
		{PlugEditGetRect, upstream.PlugEditGetRect},
		{PlugEditOpen, upstream.PlugEditOpen},
		{PlugEditClose, upstream.PlugEditClose},
		{PlugEditIdle, upstream.PlugEditIdle},
		{PlugProcessEvents, upstream.PlugProcessEvents},
		{PlugCanBeAutomated, upstream.PlugCanBeAutomated},
		{PlugString2Parameter, upstream.PlugString2Parameter},
		{PlugGetInputProperties, upstream.PlugGetInputProperties},
		{PlugGetOutputProperties, upstream.PlugGetOutputProperties},
		{PlugGetPlugCategory, upstream.PlugGetPlugCategory},
		{PlugSetBypass, upstream.PlugSetBypass},
		{PlugGetPluginName, upstream.PlugGetPluginName},
		{PlugGetVendorString, upstream.PlugGetVendorString},
		{PlugGetProductString, upstream.PlugGetProductString},
		{PlugGetVendorVersion, upstream.PlugGetVendorVersion},
		{PlugVendorSpecific, upstream.PlugVendorSpecific},
		{PlugCanDo, upstream.PlugCanDo},
		{PlugGetTailSize, upstream.PlugGetTailSize},
		{PlugGetVstVersion, upstream.PlugGetVstVersion},
		{PlugEditKeyDown, upstream.PlugEditKeyDown},
		{PlugEditKeyUp, upstream.PlugEditKeyUp},
		{PlugSetEditKnobMode, upstream.PlugSetEditKnobMode},
		{PlugGetMidiProgramName, upstream.PlugGetMidiProgramName},
		{PlugGetCurrentMidiProgram, upstream.PlugGetCurrentMidiProgram},
		{PlugGetMidiProgramCategory, upstream.PlugGetMidiProgramCategory},
		{PlugHasMidiProgramsChanged, upstream.PlugHasMidiProgramsChanged},
		{PlugGetMidiKeyName, upstream.PlugGetMidiKeyName},
		{PlugBeginSetProgram, upstream.PlugBeginSetProgram},
		{PlugEndSetProgram, upstream.PlugEndSetProgram},
		{PlugGetSpeakerArrangement, upstream.PlugGetSpeakerArrangement},
		{PlugShellGetNextPlugin, upstream.PlugShellGetNextPlugin},
		{PlugStartProcess, upstream.PlugStartProcess},
		{PlugStopProcess, upstream.PlugStopProcess},
		{PlugSetTotalSampleToProcess, upstream.PlugSetTotalSampleToProcess},
		{PlugSetPanLaw, upstream.PlugSetPanLaw},
		{PlugBeginLoadBank, upstream.PlugBeginLoadBank},
		{PlugBeginLoadProgram, upstream.PlugBeginLoadProgram},
		{PlugSetProcessPrecision, upstream.PlugSetProcessPrecision},
		{PlugGetNumMidiInputChannels, upstream.PlugGetNumMidiInputChannels},
		{PlugGetNumMidiOutputChannels, upstream.PlugGetNumMidiOutputChannels},
	} {
		if uint32(tc.local) != uint32(tc.upstream) {
			t.Errorf("%s = %d, upstream = %d", tc.local, tc.local, tc.upstream)
		}
	}
}

func TestLocalHostOpcodeValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		op   HostOpcode
		want uint32
	}{
		{HostPinConnected, 4},
		{HostWantMidi, 6},
		{HostSetTime, 9},
		{HostTempoAt, 10},
		{HostGetNumAutomatableParameters, 11},
		{HostGetParameterQuantization, 12},
		{HostNeedIdle, 14},
		{HostGetPreviousPlug, 20},
		{HostGetNextPlug, 21},
		{HostWillReplaceOrAccumulate, 22},
		{HostSetOutputSampleRate, 30},
		{HostGetOutputSpeakerArrangement, 31},
		{HostSetIcon, 36},
		{HostOpenWindow, 39},
		{HostCloseWindow, 40},
		{HostEditFile, 47},
		{HostGetChunkFile, 48},
		{HostGetInputSpeakerArrangement, 49},
	} {
		if got := uint32(tc.op); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.op, got, tc.want)
		}
	}
}

func TestHostOpcodesMatchUpstream(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		local    HostOpcode
		upstream upstream.HostOpcode
	}{
		{HostAutomate, upstream.HostAutomate},
		{HostVersion, upstream.HostVersion},
		{HostCurrentID, upstream.HostCurrentID},
		{HostIdle, upstream.HostIdle},
		{HostGetTime, upstream.HostGetTime},
		{HostProcessEvents, upstream.HostProcessEvents},
		{HostIOChanged, upstream.HostIOChanged},
		{HostSizeWindow, upstream.HostSizeWindow},
		{HostGetSampleRate, upstream.HostGetSampleRate},
		{HostGetBufferSize, upstream.HostGetBufferSize},
		{HostGetCurrentProcessLevel, upstream.HostGetCurrentProcessLevel},
		{HostGetAutomationState, upstream.HostGetAutomationState},
		{HostGetVendorString, upstream.HostGetVendorString},
		{HostGetProductString, upstream.HostGetProductString},
		{HostGetVendorVersion, upstream.HostGetVendorVersion},
		{HostCanDo, upstream.HostCanDo},
		{HostGetLanguage, upstream.HostGetLanguage},
		{HostUpdateDisplay, upstream.HostUpdateDisplay},
		{HostBeginEdit, upstream.HostBeginEdit},
		{HostEndEdit, upstream.HostEndEdit},
		{HostOpenFileSelector, upstream.HostOpenFileSelector},
		{HostCloseFileSelector, upstream.HostCloseFileSelector},
	} {
		if uint32(tc.local) != uint32(tc.upstream) {
			t.Errorf("%s = %d, upstream = %d", tc.local, tc.local, tc.upstream)
		}
	}
}
