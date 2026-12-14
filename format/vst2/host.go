// Package vst2 implements the host side of the VST2 interface on top of the
// local lib/vst2 package.
//
// The package provides plugin inspection (Probe), an audio-processing
// instance, and the host callback implementation that plugins use to query
// the host.
package vst2

import (
	"unsafe"

	"github.com/nyarla/plugwith/lib/vst2"
	"pipelined.dev/signal"
)

// Host identity and defaults reported to plugins.
const (
	// Vendor is the vendor string reported to plugins.
	Vendor = "nyarla"
	// Product is the product string reported to plugins.
	Product = "plugwith"
	// Version is the vendor specific version reported to plugins.
	Version = 1000

	// DefaultSampleRate is used when Host.SampleRate is not set.
	DefaultSampleRate signal.Frequency = 44100
	// DefaultBufferSize is used when Host.BufferSize is not set.
	DefaultBufferSize = 512

	// hostNeedIdle is audioMasterNeedIdle, exported by lib/vst2.
	hostNeedIdle = vst2.HostNeedIdle
)

// Host answers the callbacks a plugin sends to its host. The zero value is
// ready to use and reports sensible defaults.
type Host struct {
	// SampleRate is returned for HostGetSampleRate.
	SampleRate signal.Frequency
	// BufferSize is returned for HostGetBufferSize.
	BufferSize int
	// InputLatency and OutputLatency are returned for
	// HostGetInputLatency and HostGetOutputLatency. They describe the
	// host's own processing delay before / after the plugin, in samples.
	// They are not the plugin's AEffect.InitialDelay: the plugin reports
	// its own latency through the AEffect header. The zero value is the
	// correct answer for a standalone host with no upstream or downstream
	// chain.
	InputLatency  int
	OutputLatency int
	// ProcessLevel is returned for HostGetCurrentProcessLevel. It should
	// be ProcessLevelRealtime while processing audio and
	// ProcessLevelUser otherwise. Use ProcessLevelFunc when the level
	// changes from the audio thread, because reading this field from a GUI
	// thread while the audio thread writes it is a data race.
	ProcessLevel vst2.ProcessLevel
	// ProcessLevelFunc, when not nil, answers HostGetCurrentProcessLevel
	// and takes precedence over ProcessLevel. It lets a host keep the
	// current level in an atomic and publish it without writing a shared
	// field from the audio thread (V2-05).
	ProcessLevelFunc func() vst2.ProcessLevel
	// TimeInfo is returned for HostGetTime. A nil value tells the plugin
	// that time information is not available.
	TimeInfo *vst2.TimeInfo
	// TimeInfoFunc, when not nil, is called for HostGetTime with the
	// requested mask and takes precedence over TimeInfo. It lets a host
	// forward the time information it received from its own host.
	TimeInfoFunc func(flags vst2.TimeInfoFlag) *vst2.TimeInfo
	// SendEvents reports whether the host can send events (including MIDI)
	// to the plugin. It answers the HostCanDo queries "sendVstEvents" and
	// "sendVstMidiEvent".
	SendEvents bool
	// ReceiveEvents reports whether the host can receive events (including
	// MIDI) from the plugin. It answers the HostCanDo queries
	// "receiveVstEvents" and "receiveVstMidiEvent".
	ReceiveEvents bool
	// ProcessEvents, when not nil, is called when the plugin sends events
	// to the host. It must not retain the events after it returns.
	ProcessEvents func(*vst2.EventsPtr)
	// Automate, when not nil, is called when the plugin changes a
	// parameter from its editor. index is the parameter index and opt the
	// new normalized value.
	Automate func(index int32, value float32)
	// BeginEdit and EndEdit, when not nil, report the start and end of a
	// parameter gesture.
	BeginEdit func(index int32)
	EndEdit   func(index int32)
	// UpdateDisplay, when not nil, is called when the plugin asks the host
	// to refresh its parameter display.
	UpdateDisplay func()
	// NeedIdle, when not nil, is called when the plugin needs periodic
	// idle calls from the host.
	NeedIdle func()
	// Idle, when not nil, is called when the plugin performs a modal action
	// and wants the host to go idle.
	Idle func()
	// SizeWindow, when not nil, is called when the plugin asks the host to
	// resize its editor window. index is the requested width and value the
	// requested height.
	SizeWindow func(width, height int)
	// Forward, when not nil, is consulted before the built-in handlers. It
	// lets a host wrapper forward callbacks it does not implement to the
	// host that loaded it. Returning handled=false falls back to the built-in
	// behaviour.
	Forward func(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) (result int64, handled bool)
	// Debug, when not nil, is called for every callback the plugin sends.
	// It is used for verbose logging and must be cheap.
	Debug func(op vst2.HostOpcode, index int32, value int64, opt float32)
}

// Callback returns the vst2 callback that forwards plugin requests to h.
func (h *Host) Callback() vst2.HostCallbackFunc {
	return func(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
		if h.Debug != nil {
			h.Debug(op, index, value, opt)
		}
		if h.Forward != nil {
			if result, handled := h.Forward(op, index, value, ptr, opt); handled {
				return result
			}
		}
		switch op {
		case vst2.HostAutomate:
			if h.Automate != nil {
				h.Automate(index, opt)
			}
			return 0
		case vst2.HostVersion:
			return 2400
		case vst2.HostGetSampleRate:
			if h.SampleRate <= 0 {
				return int64(DefaultSampleRate)
			}
			return int64(h.SampleRate)
		case vst2.HostGetBufferSize:
			if h.BufferSize <= 0 {
				return DefaultBufferSize
			}
			return int64(h.BufferSize)
		case vst2.HostGetInputLatency:
			if h.InputLatency < 0 {
				return 0
			}
			return int64(h.InputLatency)
		case vst2.HostGetOutputLatency:
			if h.OutputLatency < 0 {
				return 0
			}
			return int64(h.OutputLatency)
		case vst2.HostGetCurrentProcessLevel:
			if h.ProcessLevelFunc != nil {
				return int64(h.ProcessLevelFunc())
			}
			return int64(h.ProcessLevel)
		case vst2.HostGetAutomationState:
			return int64(vst2.AutomationOff)
		case vst2.HostGetLanguage:
			return int64(vst2.HostLanguageEnglish)
		case vst2.HostGetVendorVersion:
			return Version
		case vst2.HostGetVendorString:
			writeASCII(ptr, 64, Vendor)
			return 1
		case vst2.HostGetProductString:
			writeASCII(ptr, 64, Product)
			return 1
		case vst2.HostGetTime:
			if h.TimeInfoFunc != nil {
				if info := h.TimeInfoFunc(vst2.TimeInfoFlag(value)); info != nil {
					return int64(uintptr(unsafe.Pointer(info)))
				}
				return 0
			}
			if h.TimeInfo == nil {
				return 0
			}
			return int64(uintptr(unsafe.Pointer(h.TimeInfo)))
		case vst2.HostProcessEvents:
			if h.ProcessEvents == nil {
				return 0
			}
			h.ProcessEvents((*vst2.EventsPtr)(ptr))
			return 1
		case vst2.HostCanDo:
			return h.canDo(vst2.HostCanDoString(cString(ptr)))
		case vst2.HostGetDirectory, vst2.HostCurrentID:
			return 0
		case vst2.HostIdle:
			if h.Idle != nil {
				h.Idle()
			}
			return 0
		case hostNeedIdle:
			if h.NeedIdle != nil {
				h.NeedIdle()
			}
			return 0
		case vst2.HostSizeWindow:
			if h.SizeWindow == nil {
				return 0
			}
			h.SizeWindow(int(index), int(value))
			return 1
		case vst2.HostUpdateDisplay:
			if h.UpdateDisplay != nil {
				h.UpdateDisplay()
			}
			return 1
		case vst2.HostBeginEdit:
			if h.BeginEdit != nil {
				h.BeginEdit(index)
			}
			return 1
		case vst2.HostEndEdit:
			if h.EndEdit != nil {
				h.EndEdit(index)
			}
			return 1
		case vst2.HostIOChanged:
			return 1
		default:
			return 0
		}
	}
}

func (h *Host) canDo(name vst2.HostCanDoString) int64 {
	switch name {
	case vst2.HostCanSendEvents, vst2.HostCanSendMIDIEvent, vst2.HostCanSendRealtimeMIDIEvent:
		if h.SendEvents {
			return 1
		}
	case vst2.HostCanReceiveEvents, vst2.HostCanReceiveMIDIEvent:
		if h.ReceiveEvents {
			return 1
		}
	case vst2.HostCanSendTimeInfo:
		if h.TimeInfo != nil || h.TimeInfoFunc != nil {
			return 1
		}
	case vst2.HostCanSizeWindow:
		if h.SizeWindow != nil {
			return 1
		}
	case vst2.HostCanStartStopProcess:
		return 1
	}
	return 0
}

// cString converts a NUL terminated C string to a Go string. It reads at most
// 1024 bytes so a missing terminator can not make it run off the end.
func cString(ptr unsafe.Pointer) string {
	if ptr == nil {
		return ""
	}
	const max = 1024
	for n := 0; n < max; n++ {
		if *(*byte)(unsafe.Add(ptr, n)) == 0 {
			return string(unsafe.Slice((*byte)(ptr), n))
		}
	}
	return string(unsafe.Slice((*byte)(ptr), max))
}

// writeASCII writes s as a NUL terminated ASCII string to ptr. Bytes above
// 127 are dropped. It never writes more than n bytes.
func writeASCII(ptr unsafe.Pointer, n int, s string) {
	if ptr == nil || n <= 0 {
		return
	}
	buf := unsafe.Slice((*byte)(ptr), n)
	w := 0
	for r := 0; r < len(s) && w < n-1; r++ {
		if s[r] > 127 {
			continue
		}
		buf[w] = s[r]
		w++
	}
	buf[w] = 0
}
