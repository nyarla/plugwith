package vst2

import upstream "pipelined.dev/audio/vst2"

// This file re-exports the parts of pipelined.dev/audio/vst2 that the local
// shim can use without modification. Keeping type aliases (rather than new
// types) means values produced by the upstream package can be passed to and
// from this package without conversions.
type (
	AutomationState         = upstream.AutomationState
	CanDoResponse           = upstream.CanDoResponse
	DoubleBuffer            = upstream.DoubleBuffer
	EditorRectangle         = upstream.EditorRectangle
	Event                   = upstream.Event
	EventsPtr               = upstream.EventsPtr
	FloatBuffer             = upstream.FloatBuffer
	Host                    = upstream.Host
	HostCallbackFunc        = upstream.HostCallbackFunc
	HostCanDoString         = upstream.HostCanDoString
	HostGetBufferSizeFunc   = upstream.HostGetBufferSizeFunc
	HostGetProcessLevelFunc = upstream.HostGetProcessLevelFunc
	HostGetSampleRateFunc   = upstream.HostGetSampleRateFunc
	HostGetTimeInfoFunc     = upstream.HostGetTimeInfoFunc
	HostLanguage            = upstream.HostLanguage
	HostOpcode              = upstream.HostOpcode
	KeyCode                 = upstream.KeyCode
	MIDIEvent               = upstream.MIDIEvent
	MIDIEventFlag           = upstream.MIDIEventFlag
	MIDIKey                 = upstream.MIDIKey
	MIDIProgram             = upstream.MIDIProgram
	MIDIProgramCategory     = upstream.MIDIProgramCategory
	MIDIProgramFlag         = upstream.MIDIProgramFlag
	ModifierKeyFlag         = upstream.ModifierKeyFlag
	PanningLaw              = upstream.PanningLaw
	Parameter               = upstream.Parameter
	ParameterFlag           = upstream.ParameterFlag
	ParameterProperties     = upstream.ParameterProperties
	PatchChunk              = upstream.PatchChunk
	PinProperties           = upstream.PinProperties
	PinPropertiesFlag       = upstream.PinPropertiesFlag
	PluginCanDoString       = upstream.PluginCanDoString
	PluginCategory          = upstream.PluginCategory
	PluginFlag              = upstream.PluginFlag
	PluginOpcode            = upstream.PluginOpcode
	Preset                  = upstream.Preset
	ProcessLevel            = upstream.ProcessLevel
	ProcessPrecision        = upstream.ProcessPrecision
	SMPTEFrameRate          = upstream.SMPTEFrameRate
	Speaker                 = upstream.Speaker
	SpeakerArrangement      = upstream.SpeakerArrangement
	SpeakerArrangementType  = upstream.SpeakerArrangementType
	SpeakerType             = upstream.SpeakerType
	SysExDataPtr            = upstream.SysExDataPtr
	SysExMIDIEvent          = upstream.SysExMIDIEvent
	TimeInfo                = upstream.TimeInfo
	TimeInfoFlag            = upstream.TimeInfoFlag
	VirtualKey              = upstream.VirtualKey
)

const (
	// EffectMagic is the value every VST2 AEffect starts with.
	EffectMagic = upstream.EffectMagic
	// FileExtension is the VST2 shared library extension on this platform.
	FileExtension = upstream.FileExtension
)

// Functions that do not need any shim-specific behaviour are forwarded to the
// upstream implementation.
func ScanPaths() []string                { return upstream.ScanPaths() }
func NoopHostCallback() HostCallbackFunc { return upstream.NoopHostCallback() }
func NewDoubleBuffer(channels, frames int) DoubleBuffer {
	return upstream.NewDoubleBuffer(channels, frames)
}
func NewFloatBuffer(channels, frames int) FloatBuffer {
	return upstream.NewFloatBuffer(channels, frames)
}
func Events(events ...Event) *EventsPtr { return upstream.Events(events...) }
func SysExData(b []byte) SysExDataPtr   { return upstream.SysExData(b) }

const (
	// AutomationUnsupported is returned when the host does not support automation.
	AutomationUnsupported = upstream.AutomationUnsupported
	// AutomationOff is returned when automation is switched off.
	AutomationOff = upstream.AutomationOff
	// AutomationRead is returned when the host is reading automation.
	AutomationRead = upstream.AutomationRead
	// AutomationWrite is returned when the host is writing automation.
	AutomationWrite = upstream.AutomationWrite
	// AutomationReadWrite is returned when the host reads and writes automation.
	AutomationReadWrite = upstream.AutomationReadWrite

	// YesCanDo is returned by CanDo queries for a supported feature.
	YesCanDo = upstream.YesCanDo
	// NoCanDo is returned by CanDo queries for an unsupported feature.
	NoCanDo = upstream.NoCanDo
	// MaybeCanDo is returned when support is unknown.
	MaybeCanDo = upstream.MaybeCanDo
)

const (
	// SpeakerArrUserDefined is a user defined arrangement.
	SpeakerArrUserDefined = upstream.SpeakerArrUserDefined
	// SpeakerArrEmpty is an empty arrangement.
	SpeakerArrEmpty = upstream.SpeakerArrEmpty
	// SpeakerArrMono is M.
	SpeakerArrMono = upstream.SpeakerArrMono
	// SpeakerArrStereo is L R.
	SpeakerArrStereo = upstream.SpeakerArrStereo
	// SpeakerArrStereoSurround is Ls Rs.
	SpeakerArrStereoSurround = upstream.SpeakerArrStereoSurround
	// SpeakerArrStereoCenter is Lc Rc.
	SpeakerArrStereoCenter = upstream.SpeakerArrStereoCenter
	// SpeakerArrStereoSide is Sl Sr.
	SpeakerArrStereoSide = upstream.SpeakerArrStereoSide
	// SpeakerArrStereoCLfe is C Lfe.
	SpeakerArrStereoCLfe = upstream.SpeakerArrStereoCLfe
	// SpeakerArr30Cine is L R C.
	SpeakerArr30Cine = upstream.SpeakerArr30Cine
	// SpeakerArr30Music is L R S.
	SpeakerArr30Music = upstream.SpeakerArr30Music
	// SpeakerArr31Cine is L R C Lfe.
	SpeakerArr31Cine = upstream.SpeakerArr31Cine
	// SpeakerArr31Music is L R Lfe S.
	SpeakerArr31Music = upstream.SpeakerArr31Music
	// SpeakerArr40Cine is L R C S (LCRS).
	SpeakerArr40Cine = upstream.SpeakerArr40Cine
	// SpeakerArr40Music is L R Ls Rs (Quadro).
	SpeakerArr40Music = upstream.SpeakerArr40Music
	// SpeakerArr41Cine is L R C Lfe S (LCRS+Lfe).
	SpeakerArr41Cine = upstream.SpeakerArr41Cine
	// SpeakerArr41Music is L R Lfe Ls Rs (Quadro+Lfe).
	SpeakerArr41Music = upstream.SpeakerArr41Music
	// SpeakerArr50 is L R C Ls Rs.
	SpeakerArr50 = upstream.SpeakerArr50
	// SpeakerArr51 is L R C Lfe Ls Rs.
	SpeakerArr51 = upstream.SpeakerArr51
	// SpeakerArr60Cine is L R C Ls Rs Cs.
	SpeakerArr60Cine = upstream.SpeakerArr60Cine
	// SpeakerArr60Music is L R Ls Rs Sl Sr.
	SpeakerArr60Music = upstream.SpeakerArr60Music
	// SpeakerArr61Cine is L R C Lfe Ls Rs Cs.
	SpeakerArr61Cine = upstream.SpeakerArr61Cine
	// SpeakerArr61Music is L R Lfe Ls Rs Sl Sr.
	SpeakerArr61Music = upstream.SpeakerArr61Music
	// SpeakerArr70Cine is L R C Ls Rs Lc Rc.
	SpeakerArr70Cine = upstream.SpeakerArr70Cine
	// SpeakerArr70Music is L R C Ls Rs Sl Sr.
	SpeakerArr70Music = upstream.SpeakerArr70Music
	// SpeakerArr71Cine is L R C Lfe Ls Rs Lc Rc.
	SpeakerArr71Cine = upstream.SpeakerArr71Cine
	// SpeakerArr71Music is L R C Lfe Ls Rs Sl Sr.
	SpeakerArr71Music = upstream.SpeakerArr71Music
	// SpeakerArr80Cine is L R C Ls Rs Lc Rc Cs.
	SpeakerArr80Cine = upstream.SpeakerArr80Cine
	// SpeakerArr80Music is L R C Ls Rs Cs Sl Sr.
	SpeakerArr80Music = upstream.SpeakerArr80Music
	// SpeakerArr81Cine is L R C Lfe Ls Rs Lc Rc Cs.
	SpeakerArr81Cine = upstream.SpeakerArr81Cine
	// SpeakerArr81Music is L R C Lfe Ls Rs Cs Sl Sr.
	SpeakerArr81Music = upstream.SpeakerArr81Music
	// SpeakerArr102 is L R C Lfe Ls Rs Tfl Tfc Tfr Trl Trr Lfe2.
	SpeakerArr102 = upstream.SpeakerArr102
)

const (
	// SpeakerUndefined is an undefined speaker.
	SpeakerUndefined = upstream.SpeakerUndefined
	// SpeakerM is Mono (M).
	SpeakerM = upstream.SpeakerM
	// SpeakerL is Left (L).
	SpeakerL = upstream.SpeakerL
	// SpeakerR is Right (R).
	SpeakerR = upstream.SpeakerR
	// SpeakerC is Center (C).
	SpeakerC = upstream.SpeakerC
	// SpeakerLfe is Subbass (Lfe).
	SpeakerLfe = upstream.SpeakerLfe
	// SpeakerLs is Left Surround (Ls).
	SpeakerLs = upstream.SpeakerLs
	// SpeakerRs is Right Surround (Rs).
	SpeakerRs = upstream.SpeakerRs
	// SpeakerLc is Left of Center (Lc).
	SpeakerLc = upstream.SpeakerLc
	// SpeakerRc is Right of Center (Rc).
	SpeakerRc = upstream.SpeakerRc
	// SpeakerS is Surround (S).
	SpeakerS = upstream.SpeakerS
	// SpeakerCs is Center of Surround (Cs).
	SpeakerCs = upstream.SpeakerCs
	// SpeakerSl is Side Left (Sl).
	SpeakerSl = upstream.SpeakerSl
	// SpeakerSr is Side Right (Sr).
	SpeakerSr = upstream.SpeakerSr
	// SpeakerTm is Top Middle (Tm).
	SpeakerTm = upstream.SpeakerTm
	// SpeakerTfl is Top Front Left (Tfl).
	SpeakerTfl = upstream.SpeakerTfl
	// SpeakerTfc is Top Front Center (Tfc).
	SpeakerTfc = upstream.SpeakerTfc
	// SpeakerTfr is Top Front Right (Tfr).
	SpeakerTfr = upstream.SpeakerTfr
	// SpeakerTrl is Top Rear Left (Trl).
	SpeakerTrl = upstream.SpeakerTrl
	// SpeakerTrc is Top Rear Center (Trc).
	SpeakerTrc = upstream.SpeakerTrc
	// SpeakerTrr is Top Rear Right (Trr).
	SpeakerTrr = upstream.SpeakerTrr
	// SpeakerLfe2 is Subbass 2 (Lfe2).
	SpeakerLfe2 = upstream.SpeakerLfe2
)

const (
	// PluginHasEditor is set if the plugin has a custom editor.
	PluginHasEditor = upstream.PluginHasEditor
	// PluginFloatProcessing is set if the plugin supports float32 processing.
	PluginFloatProcessing = upstream.PluginFloatProcessing
	// PluginProgramChunks is set if the plugin stores state as opaque chunks.
	PluginProgramChunks = upstream.PluginProgramChunks
	// PluginIsSynth is set if the plugin is an instrument.
	PluginIsSynth = upstream.PluginIsSynth
	// PluginNoSoundInStop is set if the plugin is silent when stopped.
	PluginNoSoundInStop = upstream.PluginNoSoundInStop
	// PluginDoubleProcessing is set if the plugin supports float64 processing.
	PluginDoubleProcessing = upstream.PluginDoubleProcessing
)

const (
	// ProcessLevelUnknown means the host did not report a process level.
	ProcessLevelUnknown = upstream.ProcessLevelUnknown
	// ProcessLevelUser means a user (GUI) thread.
	ProcessLevelUser = upstream.ProcessLevelUser
	// ProcessLevelRealtime means the audio thread.
	ProcessLevelRealtime = upstream.ProcessLevelRealtime
	// ProcessLevelPrefetch means a sequencer or timer thread.
	ProcessLevelPrefetch = upstream.ProcessLevelPrefetch
	// ProcessLevelOffline means offline processing on a user thread.
	ProcessLevelOffline = upstream.ProcessLevelOffline
)

const (
	// HostLanguageEnglish is English.
	HostLanguageEnglish = upstream.HostLanguageEnglish
	// HostLanguageGerman is German.
	HostLanguageGerman = upstream.HostLanguageGerman
	// HostLanguageFrench is French.
	HostLanguageFrench = upstream.HostLanguageFrench
	// HostLanguageItalian is Italian.
	HostLanguageItalian = upstream.HostLanguageItalian
	// HostLanguageSpanish is Spanish.
	HostLanguageSpanish = upstream.HostLanguageSpanish
	// HostLanguageJapanese is Japanese.
	HostLanguageJapanese = upstream.HostLanguageJapanese
)

const (
	// PinIsActive marks an active pin.
	PinIsActive = upstream.PinIsActive
	// PinIsStereo marks the first pin of a stereo pair.
	PinIsStereo = upstream.PinIsStereo
	// PinUseSpeaker marks a valid speaker arrangement.
	PinUseSpeaker = upstream.PinUseSpeaker
)

const (
	// PluginCategoryUnknown means the category is not known.
	PluginCategoryUnknown = upstream.PluginCategoryUnknown
	// PluginCategoryEffect is a simple effect.
	PluginCategoryEffect = upstream.PluginCategoryEffect
	// PluginCategorySynth is an instrument.
	PluginCategorySynth = upstream.PluginCategorySynth
	// PluginCategoryAnalysis is an analyzer.
	PluginCategoryAnalysis = upstream.PluginCategoryAnalysis
	// PluginCategoryMastering is a dynamics controller.
	PluginCategoryMastering = upstream.PluginCategoryMastering
	// PluginCategorySpacializer is a panner.
	PluginCategorySpacializer = upstream.PluginCategorySpacializer
	// PluginCategoryRoomFx is a delay or reverb.
	PluginCategoryRoomFx = upstream.PluginCategoryRoomFx
	// PluginCategorySurroundFx is a surround effect.
	PluginCategorySurroundFx = upstream.PluginCategorySurroundFx
	// PluginCategoryRestoration is a denoiser.
	PluginCategoryRestoration = upstream.PluginCategoryRestoration
	// PluginCategoryOfflineProcess is an offline processor.
	PluginCategoryOfflineProcess = upstream.PluginCategoryOfflineProcess
	// PluginCategoryShell is a shell for other plugins.
	PluginCategoryShell = upstream.PluginCategoryShell
	// PluginCategoryGenerator is a tone generator.
	PluginCategoryGenerator = upstream.PluginCategoryGenerator
)

const (
	// ProcessFloat is 32 bit processing.
	ProcessFloat = upstream.ProcessFloat
	// ProcessDouble is 64 bit processing.
	ProcessDouble = upstream.ProcessDouble
)

const (
	// MIDIProgramIsOmni marks an omni program.
	MIDIProgramIsOmni = upstream.MIDIProgramIsOmni
)

const (
	// PanningLawLinear is the linear panning law.
	PanningLawLinear = upstream.PanningLawLinear
	// PanningLawEqualPower is the equal power panning law.
	PanningLawEqualPower = upstream.PanningLawEqualPower
)

const (
	// VirtualKeyBack is the Backspace key.
	VirtualKeyBack = upstream.VirtualKeyBack
	// VirtualKeyTab is the Tab key.
	VirtualKeyTab = upstream.VirtualKeyTab
	// VirtualKeyClear is the Clear key.
	VirtualKeyClear = upstream.VirtualKeyClear
	// VirtualKeyReturn is the Return key.
	VirtualKeyReturn = upstream.VirtualKeyReturn
	// VirtualKeyPause is the Pause key.
	VirtualKeyPause = upstream.VirtualKeyPause
	// VirtualKeyEscape is the Escape key.
	VirtualKeyEscape = upstream.VirtualKeyEscape
	// VirtualKeySpace is the Space key.
	VirtualKeySpace = upstream.VirtualKeySpace
	// VirtualKeyNext is the Next key.
	VirtualKeyNext = upstream.VirtualKeyNext
	// VirtualKeyEnd is the End key.
	VirtualKeyEnd = upstream.VirtualKeyEnd
	// VirtualKeyHome is the Home key.
	VirtualKeyHome = upstream.VirtualKeyHome
	// VirtualKeyLeft is the Left key.
	VirtualKeyLeft = upstream.VirtualKeyLeft
	// VirtualKeyUp is the Up key.
	VirtualKeyUp = upstream.VirtualKeyUp
	// VirtualKeyRight is the Right key.
	VirtualKeyRight = upstream.VirtualKeyRight
	// VirtualKeyDown is the Down key.
	VirtualKeyDown = upstream.VirtualKeyDown
	// VirtualKeyPageUp is the PageUp key.
	VirtualKeyPageUp = upstream.VirtualKeyPageUp
	// VirtualKeyPageDown is the PageDown key.
	VirtualKeyPageDown = upstream.VirtualKeyPageDown
	// VirtualKeySelect is the Select key.
	VirtualKeySelect = upstream.VirtualKeySelect
	// VirtualKeyPrint is the Print key.
	VirtualKeyPrint = upstream.VirtualKeyPrint
	// VirtualKeyEnter is the Enter key.
	VirtualKeyEnter = upstream.VirtualKeyEnter
	// VirtualKeySnapshot is the Snapshot key.
	VirtualKeySnapshot = upstream.VirtualKeySnapshot
	// VirtualKeyInsert is the Insert key.
	VirtualKeyInsert = upstream.VirtualKeyInsert
	// VirtualKeyDelete is the Delete key.
	VirtualKeyDelete = upstream.VirtualKeyDelete
	// VirtualKeyHelp is the Help key.
	VirtualKeyHelp = upstream.VirtualKeyHelp
	// VirtualKeyNumpad0 is the Numpad0 key.
	VirtualKeyNumpad0 = upstream.VirtualKeyNumpad0
	// VirtualKeyNumpad1 is the Numpad1 key.
	VirtualKeyNumpad1 = upstream.VirtualKeyNumpad1
	// VirtualKeyNumpad2 is the Numpad2 key.
	VirtualKeyNumpad2 = upstream.VirtualKeyNumpad2
	// VirtualKeyNumpad3 is the Numpad3 key.
	VirtualKeyNumpad3 = upstream.VirtualKeyNumpad3
	// VirtualKeyNumpad4 is the Numpad4 key.
	VirtualKeyNumpad4 = upstream.VirtualKeyNumpad4
	// VirtualKeyNumpad5 is the Numpad5 key.
	VirtualKeyNumpad5 = upstream.VirtualKeyNumpad5
	// VirtualKeyNumpad6 is the Numpad6 key.
	VirtualKeyNumpad6 = upstream.VirtualKeyNumpad6
	// VirtualKeyNumpad7 is the Numpad7 key.
	VirtualKeyNumpad7 = upstream.VirtualKeyNumpad7
	// VirtualKeyNumpad8 is the Numpad8 key.
	VirtualKeyNumpad8 = upstream.VirtualKeyNumpad8
	// VirtualKeyNumpad9 is the Numpad9 key.
	VirtualKeyNumpad9 = upstream.VirtualKeyNumpad9
	// VirtualKeyMultiply is the Multiply key.
	VirtualKeyMultiply = upstream.VirtualKeyMultiply
	// VirtualKeyAdd is the Add key.
	VirtualKeyAdd = upstream.VirtualKeyAdd
	// VirtualKeySeparator is the Separator key.
	VirtualKeySeparator = upstream.VirtualKeySeparator
	// VirtualKeySubtract is the Subtract key.
	VirtualKeySubtract = upstream.VirtualKeySubtract
	// VirtualKeyDecimal is the Decimal key.
	VirtualKeyDecimal = upstream.VirtualKeyDecimal
	// VirtualKeyDivide is the Divide key.
	VirtualKeyDivide = upstream.VirtualKeyDivide
	// VirtualKeyF1 is the F1 key.
	VirtualKeyF1 = upstream.VirtualKeyF1
	// VirtualKeyF2 is the F2 key.
	VirtualKeyF2 = upstream.VirtualKeyF2
	// VirtualKeyF3 is the F3 key.
	VirtualKeyF3 = upstream.VirtualKeyF3
	// VirtualKeyF4 is the F4 key.
	VirtualKeyF4 = upstream.VirtualKeyF4
	// VirtualKeyF5 is the F5 key.
	VirtualKeyF5 = upstream.VirtualKeyF5
	// VirtualKeyF6 is the F6 key.
	VirtualKeyF6 = upstream.VirtualKeyF6
	// VirtualKeyF7 is the F7 key.
	VirtualKeyF7 = upstream.VirtualKeyF7
	// VirtualKeyF8 is the F8 key.
	VirtualKeyF8 = upstream.VirtualKeyF8
	// VirtualKeyF9 is the F9 key.
	VirtualKeyF9 = upstream.VirtualKeyF9
	// VirtualKeyF10 is the F10 key.
	VirtualKeyF10 = upstream.VirtualKeyF10
	// VirtualKeyF11 is the F11 key.
	VirtualKeyF11 = upstream.VirtualKeyF11
	// VirtualKeyF12 is the F12 key.
	VirtualKeyF12 = upstream.VirtualKeyF12
	// VirtualKeyNumlock is the Numlock key.
	VirtualKeyNumlock = upstream.VirtualKeyNumlock
	// VirtualKeyScroll is the Scroll key.
	VirtualKeyScroll = upstream.VirtualKeyScroll
	// VirtualKeyShift is the Shift key.
	VirtualKeyShift = upstream.VirtualKeyShift
	// VirtualKeyControl is the Control key.
	VirtualKeyControl = upstream.VirtualKeyControl
	// VirtualKeyAlt is the Alt key.
	VirtualKeyAlt = upstream.VirtualKeyAlt
	// VirtualKeyEquals is the Equals key.
	VirtualKeyEquals = upstream.VirtualKeyEquals
)

const (
	// ModifierKeyShift is the Shift modifier.
	ModifierKeyShift = upstream.ModifierKeyShift
	// ModifierKeyAlternate is the Alt modifier.
	ModifierKeyAlternate = upstream.ModifierKeyAlternate
	// ModifierKeyCommand is the Command modifier.
	ModifierKeyCommand = upstream.ModifierKeyCommand
	// ModifierKeyControl is the Control modifier.
	ModifierKeyControl = upstream.ModifierKeyControl
)

const (
	// HostCanSendEvents means the host can send events.
	HostCanSendEvents = upstream.HostCanSendEvents
	// HostCanSendMIDIEvent means the host can send MIDI events.
	HostCanSendMIDIEvent = upstream.HostCanSendMIDIEvent
	// HostCanSendTimeInfo means the host can send time info.
	HostCanSendTimeInfo = upstream.HostCanSendTimeInfo
	// HostCanReceiveEvents means the host can receive events.
	HostCanReceiveEvents = upstream.HostCanReceiveEvents
	// HostCanReceiveMIDIEvent means the host can receive MIDI events.
	HostCanReceiveMIDIEvent = upstream.HostCanReceiveMIDIEvent
	// HostCanReportConnectionChanges means the host reports connection changes.
	HostCanReportConnectionChanges = upstream.HostCanReportConnectionChanges
	// HostCanAcceptIOChanges means the host accepts IO changes.
	HostCanAcceptIOChanges = upstream.HostCanAcceptIOChanges
	// HostCanSizeWindow means the host can resize the editor.
	HostCanSizeWindow = upstream.HostCanSizeWindow
	// HostCanOffline means the host supports offline processing.
	HostCanOffline = upstream.HostCanOffline
	// HostCanOpenFileSelector means the host can open a file selector.
	HostCanOpenFileSelector = upstream.HostCanOpenFileSelector
	// HostCanCloseFileSelector means the host can close a file selector.
	HostCanCloseFileSelector = upstream.HostCanCloseFileSelector
	// HostCanStartStopProcess means the host supports start/stop process.
	HostCanStartStopProcess = upstream.HostCanStartStopProcess
	// HostCanShellCategory means the host supports shell plugins.
	HostCanShellCategory = upstream.HostCanShellCategory
	// HostCanSendRealtimeMIDIEvent means the host can send realtime MIDI.
	HostCanSendRealtimeMIDIEvent = upstream.HostCanSendRealtimeMIDIEvent
)

const (
	// PluginCanSendEvents means the plugin can send events.
	PluginCanSendEvents = upstream.PluginCanSendEvents
	// PluginCanSendMIDIEvent means the plugin can send MIDI events.
	PluginCanSendMIDIEvent = upstream.PluginCanSendMIDIEvent
	// PluginCanReceiveEvents means the plugin can receive events.
	PluginCanReceiveEvents = upstream.PluginCanReceiveEvents
	// PluginCanReceiveMIDIEvent means the plugin can receive MIDI events.
	PluginCanReceiveMIDIEvent = upstream.PluginCanReceiveMIDIEvent
	// PluginCanReceiveTimeInfo means the plugin can receive time info.
	PluginCanReceiveTimeInfo = upstream.PluginCanReceiveTimeInfo
	// PluginCanOffline means the plugin supports offline processing.
	PluginCanOffline = upstream.PluginCanOffline
	// PluginCanMIDIProgramNames means the plugin exposes MIDI program names.
	PluginCanMIDIProgramNames = upstream.PluginCanMIDIProgramNames
	// PluginCanBypass means the plugin supports bypass.
	PluginCanBypass = upstream.PluginCanBypass
)

const (
	// ParameterIsSwitch marks a switch parameter.
	ParameterIsSwitch = upstream.ParameterIsSwitch
	// ParameterUsesIntegerMinMax marks integer min/max.
	ParameterUsesIntegerMinMax = upstream.ParameterUsesIntegerMinMax
	// ParameterUsesFloatStep marks float steps.
	ParameterUsesFloatStep = upstream.ParameterUsesFloatStep
	// ParameterUsesIntStep marks integer steps.
	ParameterUsesIntStep = upstream.ParameterUsesIntStep
	// ParameterSupportsDisplayIndex marks a display index.
	ParameterSupportsDisplayIndex = upstream.ParameterSupportsDisplayIndex
	// ParameterSupportsDisplayCategory marks a display category.
	ParameterSupportsDisplayCategory = upstream.ParameterSupportsDisplayCategory
	// ParameterCanRamp marks a ramping parameter.
	ParameterCanRamp = upstream.ParameterCanRamp
)

const (
	// TransportChanged is set when transport state changed.
	TransportChanged = upstream.TransportChanged
	// TransportPlaying is set while the host is playing.
	TransportPlaying = upstream.TransportPlaying
	// TransportCycleActive is set while cycle mode is active.
	TransportCycleActive = upstream.TransportCycleActive
	// TransportRecording is set while recording.
	TransportRecording = upstream.TransportRecording
	// AutomationWriting is set while automation is written.
	AutomationWriting = upstream.AutomationWriting
	// AutomationReading is set while automation is read.
	AutomationReading = upstream.AutomationReading
	// NanosValid marks TimeInfo.NanoSeconds as valid.
	NanosValid = upstream.NanosValid
	// PpqPosValid marks TimeInfo.PpqPos as valid.
	PpqPosValid = upstream.PpqPosValid
	// TempoValid marks TimeInfo.Tempo as valid.
	TempoValid = upstream.TempoValid
	// BarsValid marks TimeInfo.BarStartPos as valid.
	BarsValid = upstream.BarsValid
	// CyclePosValid marks the cycle positions as valid.
	CyclePosValid = upstream.CyclePosValid
	// TimeSigValid marks the time signature as valid.
	TimeSigValid = upstream.TimeSigValid
	// SMPTEValid marks the SMPTE fields as valid.
	SMPTEValid = upstream.SMPTEValid
	// ClockValid marks SamplesToNextClock as valid.
	ClockValid = upstream.ClockValid
)

const (
	// SMPTE24fps is 24 fps.
	SMPTE24fps = upstream.SMPTE24fps
	// SMPTE25fps is 25 fps.
	SMPTE25fps = upstream.SMPTE25fps
	// SMPTE2997fps is 29.97 fps.
	SMPTE2997fps = upstream.SMPTE2997fps
	// SMPTE30fps is 30 fps.
	SMPTE30fps = upstream.SMPTE30fps
	// SMPTE2997dfps is 29.97 drop frame.
	SMPTE2997dfps = upstream.SMPTE2997dfps
	// SMPTE30dfps is 30 drop frame.
	SMPTE30dfps = upstream.SMPTE30dfps
	// SMPTEFilm16mm is film 16 mm.
	SMPTEFilm16mm = upstream.SMPTEFilm16mm
	// SMPTEFilm35mm is film 35 mm.
	SMPTEFilm35mm = upstream.SMPTEFilm35mm
	// SMPTE239fps is HDTV 23.976 fps.
	SMPTE239fps = upstream.SMPTE239fps
	// SMPTE249fps is HDTV 24.976 fps.
	SMPTE249fps = upstream.SMPTE249fps
	// SMPTE599fps is HDTV 59.94 fps.
	SMPTE599fps = upstream.SMPTE599fps
	// SMPTE60fps is HDTV 60 fps.
	SMPTE60fps = upstream.SMPTE60fps
)

const (
	// MIDIEventRealtime marks a realtime MIDI event.
	MIDIEventRealtime = upstream.MIDIEventRealtime
)
