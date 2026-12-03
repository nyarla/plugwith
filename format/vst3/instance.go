package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/../../include/vst3
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"unsafe"
)

// OpenOptions controls how a VST3 plugin instance is opened.
type OpenOptions struct {
	// PluginID selects one audio module class inside a module that exposes
	// more than one. It is the 32 hexadecimal digit UniqueID reported by
	// Probe.
	PluginID string
	// Debug makes the shim print its progress to stderr.
	Debug func(string)
	// KeepModuleLoaded leaves the shared module mapped after Close. This is
	// useful for hosts that run until the process exits and for plugins
	// that crash while their module is being unloaded.
	KeepModuleLoaded bool
}

// Instance is an open VST3 audio module class. It is created and destroyed on
// the plugin's main thread; the caller must keep that goroutine locked to an
// OS thread for the lifetime of the instance, and must not call Activate,
// Deactivate or Close concurrently with Process.
type Instance struct {
	Info Info

	path       string
	modulePath string
	handle     *C.pw_vst3_instance

	active     bool
	sampleRate float64
	maxFrames  int
	sampleSize int

	floatProcessing  bool
	doubleProcessing bool
	audioInputs      int
	audioOutputs     int
	midiInput        bool
	midiOutput       bool
}

// Open loads the VST3 module at path and opens the selected audio module
// class. The class is selected by opts.PluginID; when the module exposes only
// one audio module class, an empty PluginID selects it. Info contains the
// class and bus information needed for processing; parameter and program
// lists are collected by Probe instead.
func Open(path string, opts OpenOptions) (*Instance, error) {
	if err := Preflight(path); err != nil {
		return nil, err
	}
	modulePath, err := ModulePath(path)
	if err != nil {
		return nil, err
	}

	debug := 0
	if opts.Debug != nil {
		debug = 1
	}
	keepLoaded := 0
	if opts.KeepModuleLoaded {
		keepLoaded = 1
	}
	handle, err := openInstance(modulePath, opts.PluginID, debug, keepLoaded)
	if err != nil {
		return nil, err
	}
	wire, err := instanceWireInfo(handle)
	if err != nil {
		C.pw_vst3_instance_close(handle)
		return nil, err
	}
	info := wire.info(path, modulePath)

	instance := &Instance{
		Info:       info,
		path:       path,
		modulePath: modulePath,
		handle:     handle,
	}
	instance.audioInputs = int(C.pw_vst3_instance_audio_inputs(handle))
	instance.audioOutputs = int(C.pw_vst3_instance_audio_outputs(handle))
	instance.midiInput = C.pw_vst3_instance_has_midi_input(handle) != 0
	instance.midiOutput = C.pw_vst3_instance_has_midi_output(handle) != 0
	instance.floatProcessing = C.pw_vst3_instance_supports_float(handle) != 0
	instance.doubleProcessing = C.pw_vst3_instance_supports_double(handle) != 0

	// Keep the probe information in sync with the actual instance. The
	// probe already uses these values, but a multi-class module can expose
	// slightly different information after the class was selected.
	instance.Info.Inputs = instance.audioInputs
	instance.Info.Outputs = instance.audioOutputs
	instance.Info.MIDIInputChannels = boolInt(instance.midiInput)
	instance.Info.MIDIOutputChannels = boolInt(instance.midiOutput)
	instance.Info.FloatProcessing = instance.floatProcessing
	instance.Info.DoubleProcessing = instance.doubleProcessing
	instance.Info.HasEditor = instance.HasEditor()
	return instance, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func selectInfo(infos []Info, pluginID string) (*Info, error) {
	if len(infos) == 0 {
		return nil, errors.New("module exposes no usable audio module classes")
	}
	if pluginID == "" {
		if len(infos) == 1 {
			return &infos[0], nil
		}
		ids := make([]string, 0, len(infos))
		for _, info := range infos {
			ids = append(ids, info.UniqueID)
		}
		return nil, fmt.Errorf("module exposes multiple audio module classes; use -plugin-id (%s)",
			strings.Join(ids, ", "))
	}
	for i := range infos {
		if strings.EqualFold(infos[i].UniqueID, pluginID) {
			return &infos[i], nil
		}
	}
	ids := make([]string, 0, len(infos))
	for _, info := range infos {
		ids = append(ids, info.UniqueID)
	}
	return nil, fmt.Errorf("VST3 class %q not found; available classes: %s",
		pluginID, strings.Join(ids, ", "))
}

func openInstance(modulePath, classID string, debug, keepLoaded int) (*C.pw_vst3_instance, error) {
	cpath := C.CString(modulePath)
	defer C.free(unsafe.Pointer(cpath))

	var cclass *C.char
	if classID != "" {
		cclass = C.CString(classID)
		defer C.free(unsafe.Pointer(cclass))
	}

	var outErr *C.char
	handle := C.pw_vst3_instance_open(cpath, cclass, C.int(debug), C.int(keepLoaded), &outErr)
	defer C.free(unsafe.Pointer(outErr))
	if handle == nil {
		if outErr != nil {
			return nil, errors.New(C.GoString(outErr))
		}
		return nil, errors.New("failed to open VST3 instance")
	}
	return handle, nil
}

func instanceWireInfo(handle *C.pw_vst3_instance) (wireInfo, error) {
	var outJSON, outErr *C.char
	ok := C.pw_vst3_instance_info(handle, &outJSON, &outErr)
	defer C.free(unsafe.Pointer(outJSON))
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return wireInfo{}, errors.New(C.GoString(outErr))
		}
		return wireInfo{}, errors.New("failed to read VST3 instance information")
	}
	var wire wireInfo
	if outJSON == nil {
		return wireInfo{}, errors.New("VST3 instance returned no information")
	}
	if err := json.Unmarshal([]byte(C.GoString(outJSON)), &wire); err != nil {
		return wireInfo{}, fmt.Errorf("invalid VST3 instance information: %w", err)
	}
	return wire, nil
}

// Close deactivates and destroys the instance. It is safe to call more than
// once.
func (i *Instance) Close() error {
	if i == nil || i.handle == nil {
		return nil
	}
	C.pw_vst3_instance_close(i.handle)
	i.handle = nil
	i.active = false
	return nil
}

// SupportsFloat reports whether the plugin can process 32-bit samples.
func (i *Instance) SupportsFloat() bool { return i != nil && i.floatProcessing }

// SupportsDouble reports whether the plugin can process 64-bit samples.
func (i *Instance) SupportsDouble() bool { return i != nil && i.doubleProcessing }

// AudioInputs returns the number of audio input channels over all buses.
func (i *Instance) AudioInputs() int { return i.audioInputs }

// AudioOutputs returns the number of audio output channels over all buses.
func (i *Instance) AudioOutputs() int { return i.audioOutputs }

// HasMIDIInput reports whether the component has an event input bus.
func (i *Instance) HasMIDIInput() bool { return i.midiInput }

// HasMIDIOutput reports whether the component has an event output bus.
func (i *Instance) HasMIDIOutput() bool { return i.midiOutput }

// IsActive reports whether the instance is currently processing.
func (i *Instance) IsActive() bool { return i != nil && i.active }

// Activate prepares the plugin for processing. maxFrames is the largest
// block the caller will pass to ProcessFloat or ProcessDouble. When double is
// true the plugin is set up for 64-bit samples.
func (i *Instance) Activate(sampleRate float64, maxFrames int, double bool) error {
	if i == nil || i.handle == nil {
		return errors.New("VST3 instance is closed")
	}
	if sampleRate <= 0 || maxFrames <= 0 {
		return fmt.Errorf("invalid VST3 activation: %.0f Hz, %d frames", sampleRate, maxFrames)
	}
	sampleSize := C.int32_t(0)
	if double {
		sampleSize = 1
	}

	var outErr *C.char
	ok := C.pw_vst3_instance_activate(i.handle, C.double(sampleRate), C.int32_t(maxFrames),
		sampleSize, &outErr)
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return errors.New(C.GoString(outErr))
		}
		return errors.New("failed to activate VST3 instance")
	}
	i.active = true
	i.sampleRate = sampleRate
	i.maxFrames = maxFrames
	i.sampleSize = int(sampleSize)
	return nil
}

// Deactivate stops processing. The instance can be activated again with a
// different sample rate or block size.
func (i *Instance) Deactivate() {
	if i == nil || i.handle == nil {
		return
	}
	C.pw_vst3_instance_deactivate(i.handle)
	i.active = false
}

// MIDIEvent is a raw MIDI message at a sample offset within a block.
type MIDIEvent struct {
	Frame uint32
	Data  []byte
}

const maxMIDIEventSize = int(C.PW_VST3_EVENT_DATA_SIZE)

// ProcessFloat processes one float32 block. inputs and outputs are flat
// channel lists in VST3 bus order; every channel must contain at least frames
// samples. The returned events belong to this block.
func (i *Instance) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if i == nil || i.handle == nil {
		return nil, errors.New("VST3 instance is closed")
	}
	if i.sampleSize != 0 {
		return nil, errors.New("VST3 instance is not activated for float32 processing")
	}
	if err := checkBuffers(frames, len(inputs), len(outputs), i.audioInputs, i.audioOutputs); err != nil {
		return nil, err
	}
	if err := checkChannelLengthsFloat(inputs, outputs, frames); err != nil {
		return nil, err
	}

	inPtr := cFloatPtrArray(inputs)
	defer C.free(unsafe.Pointer(inPtr))
	outPtr := cFloatPtrArray(outputs)
	defer C.free(unsafe.Pointer(outPtr))
	cEvents := makeMIDIEvents(events)

	var eventPtr *C.pw_vst3_midi_event
	if len(cEvents) > 0 {
		eventPtr = &cEvents[0]
	}

	var outErr *C.char
	ok := C.pw_vst3_instance_process_f32(i.handle, C.int32_t(frames),
		(**C.float)(unsafe.Pointer(inPtr)), C.int32_t(len(inputs)),
		(**C.float)(unsafe.Pointer(outPtr)), C.int32_t(len(outputs)),
		eventPtr, C.int32_t(len(cEvents)), &outErr)
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(outputs)
	runtime.KeepAlive(cEvents)
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return nil, errors.New(C.GoString(outErr))
		}
		return nil, errors.New("VST3 process failed")
	}
	return i.outputEvents(), nil
}

// ProcessDouble is ProcessFloat for 64-bit sample buffers.
func (i *Instance) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if i == nil || i.handle == nil {
		return nil, errors.New("VST3 instance is closed")
	}
	if i.sampleSize != 1 {
		return nil, errors.New("VST3 instance is not activated for float64 processing")
	}
	if err := checkBuffers(frames, len(inputs), len(outputs), i.audioInputs, i.audioOutputs); err != nil {
		return nil, err
	}
	if err := checkChannelLengthsDouble(inputs, outputs, frames); err != nil {
		return nil, err
	}

	inPtr := cDoublePtrArray(inputs)
	defer C.free(unsafe.Pointer(inPtr))
	outPtr := cDoublePtrArray(outputs)
	defer C.free(unsafe.Pointer(outPtr))
	cEvents := makeMIDIEvents(events)

	var eventPtr *C.pw_vst3_midi_event
	if len(cEvents) > 0 {
		eventPtr = &cEvents[0]
	}

	var outErr *C.char
	ok := C.pw_vst3_instance_process_f64(i.handle, C.int32_t(frames),
		(**C.double)(unsafe.Pointer(inPtr)), C.int32_t(len(inputs)),
		(**C.double)(unsafe.Pointer(outPtr)), C.int32_t(len(outputs)),
		eventPtr, C.int32_t(len(cEvents)), &outErr)
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(outputs)
	runtime.KeepAlive(cEvents)
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return nil, errors.New(C.GoString(outErr))
		}
		return nil, errors.New("VST3 process failed")
	}
	return i.outputEvents(), nil
}

func cFloatPtrArray(buffers [][]float32) unsafe.Pointer {
	if len(buffers) == 0 {
		return nil
	}
	size := C.size_t(len(buffers)) * C.size_t(unsafe.Sizeof(uintptr(0)))
	ptr := C.malloc(size)
	if ptr == nil {
		return nil
	}
	view := unsafe.Slice((*unsafe.Pointer)(ptr), len(buffers))
	for ch := range buffers {
		view[ch] = unsafe.Pointer(&buffers[ch][0])
	}
	return ptr
}

func cDoublePtrArray(buffers [][]float64) unsafe.Pointer {
	if len(buffers) == 0 {
		return nil
	}
	size := C.size_t(len(buffers)) * C.size_t(unsafe.Sizeof(uintptr(0)))
	ptr := C.malloc(size)
	if ptr == nil {
		return nil
	}
	view := unsafe.Slice((*unsafe.Pointer)(ptr), len(buffers))
	for ch := range buffers {
		view[ch] = unsafe.Pointer(&buffers[ch][0])
	}
	return ptr
}

func checkBuffers(frames, gotIn, gotOut, wantIn, wantOut int) error {
	if frames <= 0 {
		return errors.New("invalid VST3 block size")
	}
	if gotIn != wantIn || gotOut != wantOut {
		return fmt.Errorf("VST3 channel count changed: got %d in/%d out, want %d in/%d out",
			gotIn, gotOut, wantIn, wantOut)
	}
	return nil
}

func checkChannelLengthsFloat(inputs, outputs [][]float32, frames int) error {
	for ch := range inputs {
		if len(inputs[ch]) < frames {
			return fmt.Errorf("VST3 input channel %d has %d frames, want %d", ch, len(inputs[ch]), frames)
		}
	}
	for ch := range outputs {
		if len(outputs[ch]) < frames {
			return fmt.Errorf("VST3 output channel %d has %d frames, want %d", ch, len(outputs[ch]), frames)
		}
	}
	return nil
}

func checkChannelLengthsDouble(inputs, outputs [][]float64, frames int) error {
	for ch := range inputs {
		if len(inputs[ch]) < frames {
			return fmt.Errorf("VST3 input channel %d has %d frames, want %d", ch, len(inputs[ch]), frames)
		}
	}
	for ch := range outputs {
		if len(outputs[ch]) < frames {
			return fmt.Errorf("VST3 output channel %d has %d frames, want %d", ch, len(outputs[ch]), frames)
		}
	}
	return nil
}

func makeMIDIEvents(events []MIDIEvent) []C.pw_vst3_midi_event {
	if len(events) == 0 {
		return nil
	}
	out := make([]C.pw_vst3_midi_event, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		var cEvent C.pw_vst3_midi_event
		cEvent.frame = C.uint32_t(event.Frame)
		size := len(event.Data)
		if size > maxMIDIEventSize {
			size = maxMIDIEventSize
		}
		cEvent.size = C.uint32_t(size)
		dst := unsafe.Slice((*byte)(unsafe.Pointer(&cEvent.data[0])), size)
		copy(dst, event.Data[:size])
		out = append(out, cEvent)
	}
	return out
}

func (i *Instance) outputEvents() []MIDIEvent {
	count := int(C.pw_vst3_instance_output_event_count(i.handle))
	if count <= 0 {
		return nil
	}
	events := make([]MIDIEvent, 0, count)
	for index := 0; index < count; index++ {
		var frame C.uint32_t
		var data *C.uint8_t
		var size C.uint32_t
		if C.pw_vst3_instance_output_event(i.handle, C.int32_t(index), &frame, &data, &size) == 0 {
			continue
		}
		if data == nil || size == 0 {
			continue
		}
		payload := C.GoBytes(unsafe.Pointer(data), C.int(size))
		events = append(events, MIDIEvent{Frame: uint32(frame), Data: payload})
	}
	return events
}

// TakeRestartFlags returns and clears the flags the plugin passed to
// IComponentHandler::restartComponent.
func (i *Instance) TakeRestartFlags() int32 {
	if i == nil || i.handle == nil {
		return 0
	}
	return int32(C.pw_vst3_instance_take_restart_flags(i.handle))
}
