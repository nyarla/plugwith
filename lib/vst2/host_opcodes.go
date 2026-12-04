package vst2

import upstream "pipelined.dev/audio/vst2"

// Upstream leaves these deprecated or rarely used host opcodes unexported.
// They are declared explicitly so callers do not need numeric literals.
const (
	HostPinConnected                HostOpcode = 4
	HostWantMidi                    HostOpcode = 6
	HostSetTime                     HostOpcode = 9
	HostTempoAt                     HostOpcode = 10
	HostGetNumAutomatableParameters HostOpcode = 11
	HostGetParameterQuantization    HostOpcode = 12
	HostNeedIdle                    HostOpcode = 14
	HostGetPreviousPlug             HostOpcode = 20
	HostGetNextPlug                 HostOpcode = 21
	HostWillReplaceOrAccumulate     HostOpcode = 22
	HostSetOutputSampleRate         HostOpcode = 30
	HostGetOutputSpeakerArrangement HostOpcode = 31
	HostSetIcon                     HostOpcode = 36
	HostOpenWindow                  HostOpcode = 39
	HostCloseWindow                 HostOpcode = 40
	HostEditFile                    HostOpcode = 47
	HostGetChunkFile                HostOpcode = 48
	HostGetInputSpeakerArrangement  HostOpcode = 49
)

// Host opcodes exported by pipelined.dev/audio/vst2 are aliased so the shim
// and its callers use exactly the same values.
const (
	HostAutomate                  = upstream.HostAutomate
	HostVersion                   = upstream.HostVersion
	HostCurrentID                 = upstream.HostCurrentID
	HostIdle                      = upstream.HostIdle
	HostGetTime                   = upstream.HostGetTime
	HostProcessEvents             = upstream.HostProcessEvents
	HostIOChanged                 = upstream.HostIOChanged
	HostSizeWindow                = upstream.HostSizeWindow
	HostGetSampleRate             = upstream.HostGetSampleRate
	HostGetBufferSize             = upstream.HostGetBufferSize
	HostGetInputLatency           = upstream.HostGetInputLatency
	HostGetOutputLatency          = upstream.HostGetOutputLatency
	HostGetCurrentProcessLevel    = upstream.HostGetCurrentProcessLevel
	HostGetAutomationState        = upstream.HostGetAutomationState
	HostOfflineStart              = upstream.HostOfflineStart
	HostOfflineRead               = upstream.HostOfflineRead
	HostOfflineWrite              = upstream.HostOfflineWrite
	HostOfflineGetCurrentPass     = upstream.HostOfflineGetCurrentPass
	HostOfflineGetCurrentMetaPass = upstream.HostOfflineGetCurrentMetaPass
	HostGetVendorString           = upstream.HostGetVendorString
	HostGetProductString          = upstream.HostGetProductString
	HostGetVendorVersion          = upstream.HostGetVendorVersion
	HostVendorSpecific            = upstream.HostVendorSpecific
	HostCanDo                     = upstream.HostCanDo
	HostGetLanguage               = upstream.HostGetLanguage
	HostGetDirectory              = upstream.HostGetDirectory
	HostUpdateDisplay             = upstream.HostUpdateDisplay
	HostBeginEdit                 = upstream.HostBeginEdit
	HostEndEdit                   = upstream.HostEndEdit
	HostOpenFileSelector          = upstream.HostOpenFileSelector
	HostCloseFileSelector         = upstream.HostCloseFileSelector
)
