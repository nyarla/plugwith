package vst2

import upstream "pipelined.dev/audio/vst2"

// pipelined.dev/audio/vst2 keeps a few opcode constants unexported because its
// host convenience methods use them internally. The shim needs the same names
// to implement a compatible host API, so the missing values are declared here.
// Opcodes that upstream exports are aliased instead of duplicated. Every value
// is explicit because mixing aliases and iota in one block would make the bare
// entries repeat the previous expression rather than increment.
const (
	// PlugOpen opens the plugin.
	PlugOpen PluginOpcode = 0
	// PlugClose closes and destroys the plugin instance.
	PlugClose PluginOpcode = 1
	// PlugSetProgram selects the current program.
	PlugSetProgram PluginOpcode = 2
	// PlugGetProgram returns the current program number.
	PlugGetProgram PluginOpcode = 3
	// PlugSetProgramName sets the current program name.
	PlugSetProgramName PluginOpcode = 4
	// PlugGetProgramName returns the current program name.
	PlugGetProgramName PluginOpcode = 5
	// PlugGetParamLabel returns a parameter unit label.
	PlugGetParamLabel PluginOpcode = 6
	// PlugGetParamDisplay returns a parameter value label.
	PlugGetParamDisplay PluginOpcode = 7
	// PlugGetParamName returns a parameter name.
	PlugGetParamName PluginOpcode = 8
	// PlugGetVu is deprecated.
	PlugGetVu PluginOpcode = 9
	// PlugSetSampleRate sets the sample rate.
	PlugSetSampleRate PluginOpcode = 10
	// PlugSetBufferSize sets the maximum block size.
	PlugSetBufferSize PluginOpcode = 11
	// PlugStateChanged starts (value 1) or stops (value 0) processing.
	PlugStateChanged PluginOpcode = 12
	// PlugEditGetRect asks for the editor rectangle.
	PlugEditGetRect = upstream.PlugEditGetRect
	// PlugEditOpen opens the editor.
	PlugEditOpen = upstream.PlugEditOpen
	// PlugEditClose closes the editor.
	PlugEditClose = upstream.PlugEditClose
	// PlugEditDraw is deprecated.
	PlugEditDraw PluginOpcode = 16
	// PlugEditMouse is deprecated.
	PlugEditMouse PluginOpcode = 17
	// PlugEditKey is deprecated.
	PlugEditKey PluginOpcode = 18
	// PlugEditIdle notifies the plugin that the host is idle.
	PlugEditIdle = upstream.PlugEditIdle
	// PlugEditTop raises the editor window.
	PlugEditTop PluginOpcode = 20
	// PlugEditSleep is deprecated.
	PlugEditSleep PluginOpcode = 21
	// PlugIdentify is deprecated.
	PlugIdentify PluginOpcode = 22
	// PlugGetChunk returns the bank or program chunk.
	PlugGetChunk PluginOpcode = 23
	// PlugSetChunk restores the bank or program chunk.
	PlugSetChunk PluginOpcode = 24
	// PlugProcessEvents passes events to the plugin.
	PlugProcessEvents = upstream.PlugProcessEvents
	// PlugCanBeAutomated checks whether a parameter can be automated.
	PlugCanBeAutomated = upstream.PlugCanBeAutomated
	// PlugString2Parameter converts a string to a parameter value.
	PlugString2Parameter = upstream.PlugString2Parameter
	// PlugGetNumProgramCategories is deprecated.
	PlugGetNumProgramCategories PluginOpcode = 28
	// PlugGetProgramNameIndexed returns a program name by index.
	PlugGetProgramNameIndexed PluginOpcode = 29
	// PlugCopyProgram is deprecated.
	PlugCopyProgram PluginOpcode = 30
	// PlugConnectInput is deprecated.
	PlugConnectInput PluginOpcode = 31
	// PlugConnectOutput is deprecated.
	PlugConnectOutput PluginOpcode = 32
	// PlugGetInputProperties returns input pin properties.
	PlugGetInputProperties = upstream.PlugGetInputProperties
	// PlugGetOutputProperties returns output pin properties.
	PlugGetOutputProperties = upstream.PlugGetOutputProperties
	// PlugGetPlugCategory returns the plugin category.
	PlugGetPlugCategory = upstream.PlugGetPlugCategory
	// PlugGetCurrentPosition is deprecated.
	PlugGetCurrentPosition PluginOpcode = 36
	// PlugGetDestinationBuffer is deprecated.
	PlugGetDestinationBuffer PluginOpcode = 37
	// PlugOfflineNotify is used for offline processing.
	PlugOfflineNotify = upstream.PlugOfflineNotify
	// PlugOfflinePrepare is used for offline processing.
	PlugOfflinePrepare = upstream.PlugOfflinePrepare
	// PlugOfflineRun is used for offline processing.
	PlugOfflineRun = upstream.PlugOfflineRun
	// PlugProcessVarIo is used for variable I/O processing.
	PlugProcessVarIo = upstream.PlugProcessVarIo
	// PlugSetSpeakerArrangement sets the speaker arrangement.
	PlugSetSpeakerArrangement PluginOpcode = 42
	// PlugSetBlockSizeAndSampleRate is deprecated.
	PlugSetBlockSizeAndSampleRate PluginOpcode = 43
	// PlugSetBypass bypasses the plugin.
	PlugSetBypass = upstream.PlugSetBypass
	// PlugGetPluginName returns the plugin name.
	PlugGetPluginName = upstream.PlugGetPluginName
	// PlugGetErrorText is deprecated.
	PlugGetErrorText PluginOpcode = 46
	// PlugGetVendorString returns the vendor string.
	PlugGetVendorString = upstream.PlugGetVendorString
	// PlugGetProductString returns the product string.
	PlugGetProductString = upstream.PlugGetProductString
	// PlugGetVendorVersion returns the vendor version.
	PlugGetVendorVersion = upstream.PlugGetVendorVersion
	// PlugVendorSpecific is vendor specific.
	PlugVendorSpecific = upstream.PlugVendorSpecific
	// PlugCanDo answers a capability query.
	PlugCanDo = upstream.PlugCanDo
	// PlugGetTailSize returns the tail size.
	PlugGetTailSize = upstream.PlugGetTailSize
	// PlugIdle is deprecated.
	PlugIdle PluginOpcode = 53
	// PlugGetIcon is deprecated.
	PlugGetIcon PluginOpcode = 54
	// PlugSetViewPosition is deprecated.
	PlugSetViewPosition PluginOpcode = 55
	// PlugGetParameterProperties returns parameter properties.
	PlugGetParameterProperties PluginOpcode = 56
	// PlugKeysRequired is deprecated.
	PlugKeysRequired PluginOpcode = 57
	// PlugGetVstVersion returns the VST version of the plugin.
	PlugGetVstVersion = upstream.PlugGetVstVersion
	// PlugEditKeyDown is sent when a key is pressed.
	PlugEditKeyDown = upstream.PlugEditKeyDown
	// PlugEditKeyUp is sent when a key is released.
	PlugEditKeyUp = upstream.PlugEditKeyUp
	// PlugSetEditKnobMode sets the knob mode.
	PlugSetEditKnobMode = upstream.PlugSetEditKnobMode
	// PlugGetMidiProgramName returns a MIDI program name.
	PlugGetMidiProgramName = upstream.PlugGetMidiProgramName
	// PlugGetCurrentMidiProgram returns the current MIDI program.
	PlugGetCurrentMidiProgram = upstream.PlugGetCurrentMidiProgram
	// PlugGetMidiProgramCategory returns a MIDI program category.
	PlugGetMidiProgramCategory = upstream.PlugGetMidiProgramCategory
	// PlugHasMidiProgramsChanged checks whether MIDI programs changed.
	PlugHasMidiProgramsChanged = upstream.PlugHasMidiProgramsChanged
	// PlugGetMidiKeyName returns a MIDI key name.
	PlugGetMidiKeyName = upstream.PlugGetMidiKeyName
	// PlugBeginSetProgram is sent before a program is loaded.
	PlugBeginSetProgram = upstream.PlugBeginSetProgram
	// PlugEndSetProgram is sent after a program is loaded.
	PlugEndSetProgram = upstream.PlugEndSetProgram
	// PlugGetSpeakerArrangement returns the speaker arrangement.
	PlugGetSpeakerArrangement = upstream.PlugGetSpeakerArrangement
	// PlugShellGetNextPlugin returns the next plugin in a shell.
	PlugShellGetNextPlugin = upstream.PlugShellGetNextPlugin
	// PlugStartProcess starts processing.
	PlugStartProcess = upstream.PlugStartProcess
	// PlugStopProcess stops processing.
	PlugStopProcess = upstream.PlugStopProcess
	// PlugSetTotalSampleToProcess sets the offline sample count.
	PlugSetTotalSampleToProcess = upstream.PlugSetTotalSampleToProcess
	// PlugSetPanLaw sets the panning law.
	PlugSetPanLaw = upstream.PlugSetPanLaw
	// PlugBeginLoadBank is sent before a bank is loaded.
	PlugBeginLoadBank = upstream.PlugBeginLoadBank
	// PlugBeginLoadProgram is sent before a program is loaded.
	PlugBeginLoadProgram = upstream.PlugBeginLoadProgram
	// PlugSetProcessPrecision selects float or double processing.
	PlugSetProcessPrecision = upstream.PlugSetProcessPrecision
	// PlugGetNumMidiInputChannels returns the MIDI input channel count.
	PlugGetNumMidiInputChannels = upstream.PlugGetNumMidiInputChannels
	// PlugGetNumMidiOutputChannels returns the MIDI output channel count.
	PlugGetNumMidiOutputChannels = upstream.PlugGetNumMidiOutputChannels
)

// Local names used by the shim's convenience methods follow the upstream
// package's internal spelling.
const (
	plugOpen                   = PlugOpen
	plugClose                  = PlugClose
	plugSetProgram             = PlugSetProgram
	plugGetProgram             = PlugGetProgram
	plugSetProgramName         = PlugSetProgramName
	plugGetProgramName         = PlugGetProgramName
	plugGetParamLabel          = PlugGetParamLabel
	plugGetParamDisplay        = PlugGetParamDisplay
	plugGetParamName           = PlugGetParamName
	plugSetSampleRate          = PlugSetSampleRate
	plugSetBufferSize          = PlugSetBufferSize
	plugStateChanged           = PlugStateChanged
	plugEditTop                = PlugEditTop
	plugGetChunk               = PlugGetChunk
	plugSetChunk               = PlugSetChunk
	plugSetSpeakerArrangement  = PlugSetSpeakerArrangement
	plugGetParameterProperties = PlugGetParameterProperties
	plugIdle                   = PlugIdle
)
