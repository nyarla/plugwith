package vst2

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"runtime"
	"sync"
	"unsafe"

	"github.com/nyarla/plugwith/internal/ascii"
	"pipelined.dev/signal"
)

const (
	maxPluginNameLen = 32
	maxVendorStrLen  = 64
	maxProductStrLen = 64
	maxChunkSize     = 64 << 20
)

// Plugin is one loaded VST2 plugin instance. It has the same method set as
// pipelined.dev/audio/vst2.Plugin plus the AEffect accessors that the upstream
// host API does not expose.
//
// Calls are serialized with a mutex. A host callback is allowed to read host
// state but must not call back into the same Plugin, because the callback runs
// synchronously inside a Plugin method.
type Plugin struct {
	p        *C.CPlugin
	callback HostCallbackFunc
	owner    *VST

	mu        sync.Mutex
	closed    bool
	closeOnce sync.Once
}

// Dispatch calls the plugin dispatcher. The return value has the same meaning
// as in the VST2 dispatcher ABI. Dispatch(PlugClose, ...) closes the Go-side
// instance as well, so later calls are ignored.
func (p *Plugin) Dispatch(op PluginOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) uintptr {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dispatchLocked(op, index, value, ptr, opt)
}

func (p *Plugin) dispatchLocked(op PluginOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) uintptr {
	if p.closed || p.p == nil {
		return 0
	}
	ret := uintptr(C.plugwithDispatchHostBridge(p.p, C.int32_t(op), C.int32_t(index), C.int64_t(value), ptr, C.float(opt)))
	if op == plugClose {
		p.finishCloseLocked()
	}
	return ret
}

// Close sends PlugClose and removes the host callback. It is safe to call more
// than once.
func (p *Plugin) Close() {
	if p == nil {
		return
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.dispatchLocked(plugClose, 0, 0, nil, 0)
		p.finishCloseLocked()
	})
}

func (p *Plugin) finishCloseLocked() {
	if p.closed {
		return
	}
	p.closed = true
	if p.p != nil {
		unregisterCallback(unsafe.Pointer(p.p))
	}
	p.p = nil
	p.callback = nil
	if owner := p.owner; owner != nil {
		p.owner = nil
		owner.releaseInstance()
	}
}

// NumParams returns the number of parameters.
func (p *Plugin) NumParams() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return 0
	}
	n := int(p.p.numParams)
	if n < 0 {
		return 0
	}
	return n
}

// NumPrograms returns the number of programs.
func (p *Plugin) NumPrograms() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return 0
	}
	n := int(p.p.numPrograms)
	if n < 0 {
		return 0
	}
	return n
}

// Flags returns the plugin flags from the AEffect header.
func (p *Plugin) Flags() PluginFlag {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return 0
	}
	return PluginFlag(p.p.flags)
}

// CanProcessFloat32 checks whether the plugin supports float32 processing.
func (p *Plugin) CanProcessFloat32() bool {
	return p.Flags()&PluginFloatProcessing == PluginFloatProcessing
}

// CanProcessFloat64 checks whether the plugin supports float64 processing.
func (p *Plugin) CanProcessFloat64() bool {
	return p.Flags()&PluginDoubleProcessing == PluginDoubleProcessing
}

// Start sends PlugOpen. Like upstream, Plugin does not open the plugin
// automatically.
func (p *Plugin) Start() {
	p.Dispatch(plugOpen, 0, 0, nil, 0)
}

// Resume starts processing. It must be called before ProcessFloat or
// ProcessDouble.
func (p *Plugin) Resume() {
	p.Dispatch(plugStateChanged, 0, 1, nil, 0)
}

// Suspend stops processing.
func (p *Plugin) Suspend() {
	p.Dispatch(plugStateChanged, 0, 0, nil, 0)
}

// SetBufferSize sets the maximum number of frames per process call.
func (p *Plugin) SetBufferSize(bufferSize int) {
	p.Dispatch(plugSetBufferSize, 0, int64(bufferSize), nil, 0)
}

// SetSampleRate sets the sample rate reported to the plugin.
func (p *Plugin) SetSampleRate(sampleRate signal.Frequency) {
	p.Dispatch(plugSetSampleRate, 0, 0, nil, float32(sampleRate))
}

// SetSpeakerArrangement passes input and output speaker arrangements to the
// plugin. The pointers must remain valid for the duration of the call.
func (p *Plugin) SetSpeakerArrangement(in, out *SpeakerArrangement) {
	p.Dispatch(plugSetSpeakerArrangement, 0, int64(uintptr(unsafe.Pointer(in))), unsafe.Pointer(out), 0)
}

// ProcessFloat processes float32 audio from in into out. The block size is
// min(in.Frames, out.Frames), so a smaller output buffer is never overrun.
// The channels are read from the buffers by the plugin's AEffect input/output
// counts. A buffer that does not provide every channel declared by the plugin
// is ignored instead of panicking.
//
// Frames is a public field of the upstream buffer type, so these methods cannot
// tell whether it still matches the allocation. Callers must keep Frames equal
// to the frame count passed to NewFloatBuffer or otherwise allocated for every
// channel; a hand-built buffer that reports more frames than it owns is an out
// of bounds access.
func (p *Plugin) ProcessFloat(in, out FloatBuffer) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return
	}
	frames := min(in.Frames, out.Frames)
	if frames <= 0 {
		return
	}
	inputs, ok := floatChannelPointers(&in, int(p.p.numInputs), frames)
	if !ok {
		return
	}
	outputs, ok := floatChannelPointers(&out, int(p.p.numOutputs), frames)
	if !ok {
		return
	}
	C.plugwithProcessFloatHostBridge(p.p, inputs, outputs, C.int32_t(frames))
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(outputs)
}

// ProcessDouble is the float64 counterpart of ProcessFloat.
func (p *Plugin) ProcessDouble(in, out DoubleBuffer) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return
	}
	frames := min(in.Frames, out.Frames)
	if frames <= 0 {
		return
	}
	inputs, ok := doubleChannelPointers(&in, int(p.p.numInputs), frames)
	if !ok {
		return
	}
	outputs, ok := doubleChannelPointers(&out, int(p.p.numOutputs), frames)
	if !ok {
		return
	}
	C.plugwithProcessDoubleHostBridge(p.p, inputs, outputs, C.int32_t(frames))
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(outputs)
}

// floatChannel returns one channel of b. The upstream FloatBuffer does not
// expose its channel count and FloatBuffer.Channel panics for an index out of
// range, so the probe reports a missing channel instead of panicking.
func floatChannel(b *FloatBuffer, index int) (channel []float32, ok bool) {
	defer func() {
		if recover() != nil {
			channel, ok = nil, false
		}
	}()
	return b.Channel(index), true
}

func doubleChannel(b *DoubleBuffer, index int) (channel []float64, ok bool) {
	defer func() {
		if recover() != nil {
			channel, ok = nil, false
		}
	}()
	return b.Channel(index), true
}

// floatChannelPointers builds the channel pointer array passed to the plugin.
// ok is false when the buffer cannot supply count channels of frames samples;
// the caller must then skip the process call, because the plugin would read or
// write past the end of the buffer. The length test is redundant while upstream
// Channel returns b.Frames in every channel, but it keeps the guarantee if a
// buffer with a shorter channel is ever passed in.
func floatChannelPointers(b *FloatBuffer, count, frames int) (ptrs **C.float, ok bool) {
	if count <= 0 {
		return nil, true
	}
	channels := make([]*C.float, count)
	for i := range channels {
		channel, exists := floatChannel(b, i)
		if !exists || len(channel) < frames {
			return nil, false
		}
		channels[i] = (*C.float)(unsafe.Pointer(&channel[0]))
	}
	return (**C.float)(unsafe.Pointer(&channels[0])), true
}

func doubleChannelPointers(b *DoubleBuffer, count, frames int) (ptrs **C.double, ok bool) {
	if count <= 0 {
		return nil, true
	}
	channels := make([]*C.double, count)
	for i := range channels {
		channel, exists := doubleChannel(b, i)
		if !exists || len(channel) < frames {
			return nil, false
		}
		channels[i] = (*C.double)(unsafe.Pointer(&channel[0]))
	}
	return (**C.double)(unsafe.Pointer(&channels[0])), true
}

// ParamValue returns the current value of a parameter.
func (p *Plugin) ParamValue(index int) float32 {
	if index < 0 || index >= p.NumParams() {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return 0
	}
	return float32(C.plugwithGetParameterHostBridge(p.p, C.int32_t(index)))
}

// SetParamValue sets a parameter value. Values are not clamped; the plugin
// receives the value exactly as provided.
func (p *Plugin) SetParamValue(index int, value float32) {
	if index < 0 || index >= p.NumParams() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return
	}
	C.plugwithSetParameterHostBridge(p.p, C.int32_t(index), C.float(value))
}

// ParamName returns the parameter name.
func (p *Plugin) ParamName(index int) string {
	return p.paramString(plugGetParamName, index)
}

// ParamValueName returns the displayed parameter value.
func (p *Plugin) ParamValueName(index int) string {
	return p.paramString(plugGetParamDisplay, index)
}

// ParamUnitName returns the parameter unit label.
func (p *Plugin) ParamUnitName(index int) string {
	return p.paramString(plugGetParamLabel, index)
}

func (p *Plugin) paramString(op PluginOpcode, index int) string {
	if index < 0 || index >= p.NumParams() {
		return ""
	}
	var s ascii8
	p.Dispatch(op, int32(index), 0, unsafe.Pointer(&s), 0)
	return s.String()
}

// InputProperties returns the properties of an input pin. The boolean result
// is false when the plugin does not implement the opcode.
func (p *Plugin) InputProperties(index int) (*PinProperties, bool) {
	return p.pinProperties(PlugGetInputProperties, index)
}

// OutputProperties returns the properties of an output pin. The boolean result
// is false when the plugin does not implement the opcode.
func (p *Plugin) OutputProperties(index int) (*PinProperties, bool) {
	return p.pinProperties(PlugGetOutputProperties, index)
}

func (p *Plugin) pinProperties(op PluginOpcode, index int) (*PinProperties, bool) {
	if index < 0 {
		return nil, false
	}
	var props PinProperties
	ret := p.Dispatch(op, int32(index), 0, unsafe.Pointer(&props), 0)
	if ret == 0 {
		return nil, false
	}
	return &props, true
}

// ParamProperties returns the parameter properties. The boolean result is
// false when the plugin does not implement the opcode.
func (p *Plugin) ParamProperties(index int) (*ParameterProperties, bool) {
	if index < 0 || index >= p.NumParams() {
		return nil, false
	}
	var props ParameterProperties
	ret := p.Dispatch(plugGetParameterProperties, int32(index), 0, unsafe.Pointer(&props), 0)
	if ret == 0 {
		return nil, false
	}
	return &props, true
}

// CurrentProgramName returns the current program name.
func (p *Plugin) CurrentProgramName() string {
	var s ascii24
	p.Dispatch(plugGetProgramName, 0, 0, unsafe.Pointer(&s), 0)
	return s.String()
}

// ProgramName returns the program name at index.
func (p *Plugin) ProgramName(index int) string {
	if index < 0 || index >= p.NumPrograms() {
		return ""
	}
	var s ascii24
	p.Dispatch(PlugGetProgramNameIndexed, int32(index), 0, unsafe.Pointer(&s), 0)
	return s.String()
}

// SetCurrentProgramName sets the current program name. At most 23 ASCII bytes
// are passed to the plugin.
func (p *Plugin) SetCurrentProgramName(name string) {
	var s ascii24
	ascii.Copy(s[:], name)
	p.Dispatch(plugSetProgramName, 0, 0, unsafe.Pointer(&s), 0)
}

// Program returns the current program number.
func (p *Plugin) Program() int {
	return int(p.Dispatch(plugGetProgram, 0, 0, nil, 0))
}

// SetProgram selects the current program.
func (p *Plugin) SetProgram(index int) {
	p.Dispatch(plugSetProgram, 0, int64(index), nil, 0)
}

// GetProgramData returns a copy of the current preset chunk. The plugin keeps
// ownership of the pointer returned by effGetChunk; this package copies the
// bytes and never frees plugin memory.
func (p *Plugin) GetProgramData() []byte {
	return p.getChunk(1)
}

// SetProgramData restores a preset chunk. The bytes are copied into temporary
// C memory for the duration of the dispatch call.
func (p *Plugin) SetProgramData(data []byte) {
	p.setChunk(1, data)
}

// GetBankData returns a copy of the current bank chunk. The plugin keeps
// ownership of the pointer returned by effGetChunk.
func (p *Plugin) GetBankData() []byte {
	return p.getChunk(0)
}

// SetBankData restores a bank chunk. The bytes are copied into temporary C
// memory for the duration of the dispatch call.
func (p *Plugin) SetBankData(data []byte) {
	p.setChunk(0, data)
}

func (p *Plugin) getChunk(index int32) []byte {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return nil
	}
	var ptr unsafe.Pointer
	length := int64(C.plugwithDispatchHostBridge(p.p, C.int32_t(plugGetChunk), C.int32_t(index), 0, unsafe.Pointer(&ptr), 0))
	if length <= 0 || length > maxChunkSize || ptr == nil {
		return nil
	}
	return C.GoBytes(ptr, C.int(length))
}

func (p *Plugin) setChunk(index int32, data []byte) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return
	}
	if len(data) > maxChunkSize {
		return
	}
	var ptr unsafe.Pointer
	if len(data) > 0 {
		ptr = C.CBytes(data)
		if ptr == nil {
			return
		}
		defer C.free(ptr)
	}
	C.plugwithDispatchHostBridge(p.p, C.int32_t(plugSetChunk), C.int32_t(index), C.int64_t(len(data)), ptr, 0)
}

// PluginName returns the plugin name.
func (p *Plugin) PluginName() string {
	return p.dispatchString(PlugGetPluginName, maxPluginNameLen)
}

// VendorString returns the vendor name.
func (p *Plugin) VendorString() string {
	return p.dispatchString(PlugGetVendorString, maxVendorStrLen)
}

// ProductString returns the product name.
func (p *Plugin) ProductString() string {
	return p.dispatchString(PlugGetProductString, maxProductStrLen)
}

func (p *Plugin) dispatchString(op PluginOpcode, size int) string {
	buf := make([]byte, size)
	p.Dispatch(op, 0, 0, unsafe.Pointer(&buf[0]), 0)
	return trimNull(string(buf))
}

// VendorVersion returns the vendor specific version.
func (p *Plugin) VendorVersion() int32 {
	return int32(p.Dispatch(PlugGetVendorVersion, 0, 0, nil, 0))
}

// VSTVersion returns the VST version reported by the plugin.
func (p *Plugin) VSTVersion() int32 {
	return int32(p.Dispatch(PlugGetVstVersion, 0, 0, nil, 0))
}

// Category returns the plugin category.
func (p *Plugin) Category() PluginCategory {
	return PluginCategory(p.Dispatch(PlugGetPlugCategory, 0, 0, nil, 0))
}

// TailSize returns the reported tail size.
func (p *Plugin) TailSize() int {
	return int(p.Dispatch(PlugGetTailSize, 0, 0, nil, 0))
}

// InitialDelay returns the latency in samples reported by the AEffect header.
// It is the value VST2 hosts use as the plugin's processing delay.
func (p *Plugin) InitialDelay() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.p == nil {
		return 0
	}
	return int(p.p.initialDelay)
}

// MIDIInputChannels returns the number of MIDI input channels reported by the
// plugin, sanitized to 0..16.
func (p *Plugin) MIDIInputChannels() int {
	return sanitizeMIDIChannels(int64(p.Dispatch(PlugGetNumMidiInputChannels, 0, 0, nil, 0)))
}

// MIDIOutputChannels returns the number of MIDI output channels reported by
// the plugin, sanitized to 0..16.
func (p *Plugin) MIDIOutputChannels() int {
	return sanitizeMIDIChannels(int64(p.Dispatch(PlugGetNumMidiOutputChannels, 0, 0, nil, 0)))
}

func sanitizeMIDIChannels(n int64) int {
	if n < 0 || n > 16 {
		return 0
	}
	return int(n)
}

// CanDo sends a capability query to the plugin.
func (p *Plugin) CanDo(name PluginCanDoString) CanDoResponse {
	cname := C.CString(string(name))
	defer C.free(unsafe.Pointer(cname))
	return CanDoResponse(p.Dispatch(PlugCanDo, 0, 0, unsafe.Pointer(cname), 0))
}

// SetBypass asks the plugin to enable or disable bypass.
func (p *Plugin) SetBypass(bypass bool) {
	value := int64(0)
	if bypass {
		value = 1
	}
	p.Dispatch(PlugSetBypass, 0, value, nil, 0)
}

// EditorRect returns the editor rectangle. The boolean result is false when
// the plugin does not implement PlugEditGetRect or returns no rectangle.
func (p *Plugin) EditorRect() (EditorRectangle, bool) {
	var rect *EditorRectangle
	ret := p.Dispatch(PlugEditGetRect, 0, 0, unsafe.Pointer(&rect), 0)
	if ret == 0 || rect == nil {
		return EditorRectangle{}, false
	}
	return *rect, true
}
