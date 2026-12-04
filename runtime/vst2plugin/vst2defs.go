package vst2plugin

import "github.com/nyarla/plugwith/lib/vst2"

// VST2 plugin opcodes (AEffectOpcodes from aeffect.h). lib/vst2 exports the
// complete opcode table, including the entries the upstream package keeps
// unexported, so the wrapper derives every value from the same source as its
// host-side counterpart.
const (
	opOpen                     int32 = int32(vst2.PlugOpen)
	opClose                    int32 = int32(vst2.PlugClose)
	opSetProgram               int32 = int32(vst2.PlugSetProgram)
	opGetProgram               int32 = int32(vst2.PlugGetProgram)
	opSetProgramName           int32 = int32(vst2.PlugSetProgramName)
	opGetProgramName           int32 = int32(vst2.PlugGetProgramName)
	opGetParamLabel            int32 = int32(vst2.PlugGetParamLabel)
	opGetParamDisplay          int32 = int32(vst2.PlugGetParamDisplay)
	opGetParamName             int32 = int32(vst2.PlugGetParamName)
	opSetSampleRate            int32 = int32(vst2.PlugSetSampleRate)
	opSetBufferSize            int32 = int32(vst2.PlugSetBufferSize)
	opMainsChanged             int32 = int32(vst2.PlugStateChanged)
	opEditGetRect              int32 = int32(vst2.PlugEditGetRect)
	opEditOpen                 int32 = int32(vst2.PlugEditOpen)
	opEditClose                int32 = int32(vst2.PlugEditClose)
	opEditIdle                 int32 = int32(vst2.PlugEditIdle)
	opGetChunk                 int32 = int32(vst2.PlugGetChunk)
	opSetChunk                 int32 = int32(vst2.PlugSetChunk)
	opProcessEvents            int32 = int32(vst2.PlugProcessEvents)
	opCanBeAutomated           int32 = int32(vst2.PlugCanBeAutomated)
	opString2Parameter         int32 = int32(vst2.PlugString2Parameter)
	opGetProgramNameIndexed    int32 = int32(vst2.PlugGetProgramNameIndexed)
	opGetInputProperties       int32 = int32(vst2.PlugGetInputProperties)
	opGetOutputProperties      int32 = int32(vst2.PlugGetOutputProperties)
	opGetPlugCategory          int32 = int32(vst2.PlugGetPlugCategory)
	opGetEffectName            int32 = int32(vst2.PlugGetPluginName)
	opGetVendorString          int32 = int32(vst2.PlugGetVendorString)
	opGetProductString         int32 = int32(vst2.PlugGetProductString)
	opGetVendorVersion         int32 = int32(vst2.PlugGetVendorVersion)
	opVendorSpecific           int32 = int32(vst2.PlugVendorSpecific)
	opCanDo                    int32 = int32(vst2.PlugCanDo)
	opGetTailSize              int32 = int32(vst2.PlugGetTailSize)
	opIdle                     int32 = int32(vst2.PlugIdle)
	opGetParameterProperties   int32 = int32(vst2.PlugGetParameterProperties)
	opGetVstVersion            int32 = int32(vst2.PlugGetVstVersion)
	opGetNumMidiInputChannels  int32 = int32(vst2.PlugGetNumMidiInputChannels)
	opGetNumMidiOutputChannels int32 = int32(vst2.PlugGetNumMidiOutputChannels)
)

// VST2 host opcodes (audioMaster* from aeffect.h).
const (
	hostAutomate               int32 = int32(vst2.HostAutomate)
	hostVersion                int32 = int32(vst2.HostVersion)
	hostCurrentID              int32 = int32(vst2.HostCurrentID)
	hostIdle                   int32 = int32(vst2.HostIdle)
	hostGetTime                int32 = int32(vst2.HostGetTime)
	hostProcessEvents          int32 = int32(vst2.HostProcessEvents)
	hostIOChanged              int32 = int32(vst2.HostIOChanged)
	hostNeedIdle               int32 = int32(vst2.HostNeedIdle)
	hostSizeWindow             int32 = int32(vst2.HostSizeWindow)
	hostGetSampleRate          int32 = int32(vst2.HostGetSampleRate)
	hostGetBlockSize           int32 = int32(vst2.HostGetBufferSize)
	hostGetInputLatency        int32 = int32(vst2.HostGetInputLatency)
	hostGetOutputLatency       int32 = int32(vst2.HostGetOutputLatency)
	hostGetCurrentProcessLevel int32 = int32(vst2.HostGetCurrentProcessLevel)
	hostGetAutomationState     int32 = int32(vst2.HostGetAutomationState)
	hostCanDo                  int32 = int32(vst2.HostCanDo)
	hostVendorSpecific         int32 = int32(vst2.HostVendorSpecific)
	hostGetLanguage            int32 = int32(vst2.HostGetLanguage)
	hostGetDirectory           int32 = int32(vst2.HostGetDirectory)
	hostUpdateDisplay          int32 = int32(vst2.HostUpdateDisplay)
	hostBeginEdit              int32 = int32(vst2.HostBeginEdit)
	hostEndEdit                int32 = int32(vst2.HostEndEdit)
)

// vstEventHeader is the common prefix of VstEvent and VstMidiEvent. It is
// used to validate the byteSize of an event received from the host before
// casting it to a lib/vst2 MIDIEvent.
type vstEventHeader struct {
	Type     int32
	ByteSize int32
}

// Buffer sizes from the VST2 specification.
const (
	maxEffectNameLen = 32
	maxVendorLen     = 64
	maxProductLen    = 64
	maxParamLen      = 8
	maxProgramLen    = 24
)
