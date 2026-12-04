package vst2plugin

import (
	"testing"

	"github.com/nyarla/plugwith/lib/vst2"
)

func TestPluginOpcodesMatchLocalLibrary(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  int32
		want int32
	}{
		{"open", opOpen, int32(vst2.PlugOpen)},
		{"close", opClose, int32(vst2.PlugClose)},
		{"setProgram", opSetProgram, int32(vst2.PlugSetProgram)},
		{"getProgram", opGetProgram, int32(vst2.PlugGetProgram)},
		{"setProgramName", opSetProgramName, int32(vst2.PlugSetProgramName)},
		{"getProgramName", opGetProgramName, int32(vst2.PlugGetProgramName)},
		{"getParamLabel", opGetParamLabel, int32(vst2.PlugGetParamLabel)},
		{"getParamDisplay", opGetParamDisplay, int32(vst2.PlugGetParamDisplay)},
		{"getParamName", opGetParamName, int32(vst2.PlugGetParamName)},
		{"setSampleRate", opSetSampleRate, int32(vst2.PlugSetSampleRate)},
		{"setBufferSize", opSetBufferSize, int32(vst2.PlugSetBufferSize)},
		{"mainsChanged", opMainsChanged, int32(vst2.PlugStateChanged)},
		{"editGetRect", opEditGetRect, int32(vst2.PlugEditGetRect)},
		{"editOpen", opEditOpen, int32(vst2.PlugEditOpen)},
		{"editClose", opEditClose, int32(vst2.PlugEditClose)},
		{"editIdle", opEditIdle, int32(vst2.PlugEditIdle)},
		{"getChunk", opGetChunk, int32(vst2.PlugGetChunk)},
		{"setChunk", opSetChunk, int32(vst2.PlugSetChunk)},
		{"processEvents", opProcessEvents, int32(vst2.PlugProcessEvents)},
		{"canBeAutomated", opCanBeAutomated, int32(vst2.PlugCanBeAutomated)},
		{"string2Parameter", opString2Parameter, int32(vst2.PlugString2Parameter)},
		{"getProgramNameIndexed", opGetProgramNameIndexed, int32(vst2.PlugGetProgramNameIndexed)},
		{"getInputProperties", opGetInputProperties, int32(vst2.PlugGetInputProperties)},
		{"getOutputProperties", opGetOutputProperties, int32(vst2.PlugGetOutputProperties)},
		{"getPlugCategory", opGetPlugCategory, int32(vst2.PlugGetPlugCategory)},
		{"getEffectName", opGetEffectName, int32(vst2.PlugGetPluginName)},
		{"getVendorString", opGetVendorString, int32(vst2.PlugGetVendorString)},
		{"getProductString", opGetProductString, int32(vst2.PlugGetProductString)},
		{"getVendorVersion", opGetVendorVersion, int32(vst2.PlugGetVendorVersion)},
		{"vendorSpecific", opVendorSpecific, int32(vst2.PlugVendorSpecific)},
		{"canDo", opCanDo, int32(vst2.PlugCanDo)},
		{"getTailSize", opGetTailSize, int32(vst2.PlugGetTailSize)},
		{"idle", opIdle, int32(vst2.PlugIdle)},
		{"getParameterProperties", opGetParameterProperties, int32(vst2.PlugGetParameterProperties)},
		{"getVstVersion", opGetVstVersion, int32(vst2.PlugGetVstVersion)},
		{"getNumMidiInputChannels", opGetNumMidiInputChannels, int32(vst2.PlugGetNumMidiInputChannels)},
		{"getNumMidiOutputChannels", opGetNumMidiOutputChannels, int32(vst2.PlugGetNumMidiOutputChannels)},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}

func TestHostOpcodesMatchLocalLibrary(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  int32
		want int32
	}{
		{"automate", hostAutomate, int32(vst2.HostAutomate)},
		{"version", hostVersion, int32(vst2.HostVersion)},
		{"currentID", hostCurrentID, int32(vst2.HostCurrentID)},
		{"idle", hostIdle, int32(vst2.HostIdle)},
		{"getTime", hostGetTime, int32(vst2.HostGetTime)},
		{"processEvents", hostProcessEvents, int32(vst2.HostProcessEvents)},
		{"ioChanged", hostIOChanged, int32(vst2.HostIOChanged)},
		{"needIdle", hostNeedIdle, int32(vst2.HostNeedIdle)},
		{"sizeWindow", hostSizeWindow, int32(vst2.HostSizeWindow)},
		{"getSampleRate", hostGetSampleRate, int32(vst2.HostGetSampleRate)},
		{"getBlockSize", hostGetBlockSize, int32(vst2.HostGetBufferSize)},
		{"getInputLatency", hostGetInputLatency, int32(vst2.HostGetInputLatency)},
		{"getOutputLatency", hostGetOutputLatency, int32(vst2.HostGetOutputLatency)},
		{"getCurrentProcessLevel", hostGetCurrentProcessLevel, int32(vst2.HostGetCurrentProcessLevel)},
		{"getAutomationState", hostGetAutomationState, int32(vst2.HostGetAutomationState)},
		{"canDo", hostCanDo, int32(vst2.HostCanDo)},
		{"vendorSpecific", hostVendorSpecific, int32(vst2.HostVendorSpecific)},
		{"getLanguage", hostGetLanguage, int32(vst2.HostGetLanguage)},
		{"getDirectory", hostGetDirectory, int32(vst2.HostGetDirectory)},
		{"updateDisplay", hostUpdateDisplay, int32(vst2.HostUpdateDisplay)},
		{"beginEdit", hostBeginEdit, int32(vst2.HostBeginEdit)},
		{"endEdit", hostEndEdit, int32(vst2.HostEndEdit)},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}
