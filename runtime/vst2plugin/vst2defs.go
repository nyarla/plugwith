package vst2plugin

// VST2 plugin opcodes (AEffectOpcodes from aeffect.h). The pipelined vst2
// package exports only some of them, and the exported names are inconsistent
// about the historic effMainsChanged opcode, so the wrapper spells out the
// values it uses.
const (
	opOpen                     int32 = 0
	opClose                    int32 = 1
	opSetProgram               int32 = 2
	opGetProgram               int32 = 3
	opSetProgramName           int32 = 4
	opGetProgramName           int32 = 5
	opGetParamLabel            int32 = 6
	opGetParamDisplay          int32 = 7
	opGetParamName             int32 = 8
	opSetSampleRate            int32 = 10
	opSetBufferSize            int32 = 11
	opMainsChanged             int32 = 12
	opEditGetRect              int32 = 13
	opEditOpen                 int32 = 14
	opEditClose                int32 = 15
	opEditIdle                 int32 = 19
	opGetChunk                 int32 = 23
	opSetChunk                 int32 = 24
	opProcessEvents            int32 = 25
	opCanBeAutomated           int32 = 26
	opString2Parameter         int32 = 27
	opGetProgramNameIndexed    int32 = 29
	opGetInputProperties       int32 = 33
	opGetOutputProperties      int32 = 34
	opGetPlugCategory          int32 = 35
	opGetEffectName            int32 = 45
	opGetVendorString          int32 = 47
	opGetProductString         int32 = 48
	opGetVendorVersion         int32 = 49
	opVendorSpecific           int32 = 50
	opCanDo                    int32 = 51
	opGetTailSize              int32 = 52
	opIdle                     int32 = 53
	opGetParameterProperties   int32 = 56
	opGetVstVersion            int32 = 58
	opGetNumMidiInputChannels  int32 = 78
	opGetNumMidiOutputChannels int32 = 79
)

// VST2 host opcodes (audioMaster* from aeffect.h).
const (
	hostAutomate               int32 = 0
	hostVersion                int32 = 1
	hostCurrentID              int32 = 2
	hostIdle                   int32 = 3
	hostGetTime                int32 = 7
	hostProcessEvents          int32 = 8
	hostIOChanged              int32 = 13
	hostNeedIdle               int32 = 14
	hostSizeWindow             int32 = 15
	hostGetSampleRate          int32 = 16
	hostGetBlockSize           int32 = 17
	hostGetInputLatency        int32 = 18
	hostGetOutputLatency       int32 = 19
	hostGetCurrentProcessLevel int32 = 23
	hostGetAutomationState     int32 = 24
	hostCanDo                  int32 = 37
	hostVendorSpecific         int32 = 35
	hostGetLanguage            int32 = 38
	hostGetDirectory           int32 = 41
	hostUpdateDisplay          int32 = 42
	hostBeginEdit              int32 = 43
	hostEndEdit                int32 = 44
)

// vstEventHeader is the common prefix of VstEvent and VstMidiEvent. It is
// used to validate the byteSize of an event received from the host before
// casting it to a pipelined vst2.MIDIEvent.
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
