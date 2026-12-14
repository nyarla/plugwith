package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"unsafe"
)

// Instance is an open VST3 audio module class. It is created and destroyed
// on the plugin's main thread; the caller must keep that goroutine locked to
// an OS thread for the lifetime of the instance. The mutex in this type
// serializes calls but does not make a plugin that requires a particular
// thread safe.
type Instance struct {
	mu sync.Mutex

	ptr        *C.pwvst3_instance
	path       string
	modulePath string
	class      ClassInfo
	info       Info
	debug      func(string)

	active       bool
	sampleFormat SampleFormat
	maxFrames    int
	closed       bool

	// inPtrs and outPtrs are the C channel-pointer arrays passed to the
	// VST3 process call. They are allocated when the instance is activated
	// and reused for every block so the audio thread does not call malloc
	// (X-06).
	inPtrs  unsafe.Pointer
	outPtrs unsafe.Pointer
}

// Info returns a copy of the information collected when the instance was
// opened.
func (i *Instance) Info() Info {
	if i == nil {
		return Info{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return copyInfo(i.info)
}

// RefreshInfo re-reads the bus layout, sample format support, latency and
// tail from the component after a restartComponent flag such as kIoChanged or
// kLatencyChanged. The caller must not be processing while this runs. When
// the instance is still active, RefreshInfo is a no-op and returns the cached
// Info; call Deactivate first and then RefreshInfo.
func (i *Instance) RefreshInfo() Info {
	if i == nil {
		return Info{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return Info{}
	}
	C.pwvst3_instance_refresh_info(i.ptr)
	i.info = i.readInfo()
	return copyInfo(i.info)
}

// RefreshLatencyTail re-reads getLatencySamples and getTailSamples. Unlike
// RefreshInfo it works while the instance is active, which is what a
// kLatencyChanged restart request needs.
func (i *Instance) RefreshLatencyTail() (latency, tail uint32) {
	if i == nil {
		return 0, 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, 0
	}
	C.pwvst3_instance_refresh_latency_tail(i.ptr)
	i.info.LatencySamples = uint32(C.pwvst3_instance_latency_samples(i.ptr))
	i.info.TailSamples = uint32(C.pwvst3_instance_tail_samples(i.ptr))
	return i.info.LatencySamples, i.info.TailSamples
}

// RefreshMidiMapping re-queries the controller's IMidiMapping interface after
// a kMidiCCAssignmentChanged restart request. The shim uses the mapping to
// turn incoming MIDI CC events into parameter changes.
func (i *Instance) RefreshMidiMapping() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_refresh_midi_mapping(i.ptr)
}

// Path returns the absolute, cleaned bundle or module path passed to Open.
func (i *Instance) Path() string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.path
}

// ModulePath returns the shared library path inside the bundle.
func (i *Instance) ModulePath() string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.modulePath
}

// Class returns the factory metadata of the selected class.
func (i *Instance) Class() ClassInfo {
	if i == nil {
		return ClassInfo{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.class
}

// Close releases the component, controller and editor view. It is safe to
// call more than once.
func (i *Instance) Close() error {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	i.closed = true
	i.active = false
	if i.ptr != nil {
		C.pwvst3_instance_close(i.ptr)
		i.ptr = nil
	}
	i.freeChannelPtrsLocked()
	debugf(i.debug, "closed instance %s", i.class.Name)
	return nil
}

// SupportsFloat reports whether the plugin can process 32-bit samples.
func (i *Instance) SupportsFloat() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return !i.closed && i.ptr != nil && C.pwvst3_instance_supports_float(i.ptr) != 0
}

// SupportsDouble reports whether the plugin can process 64-bit samples.
func (i *Instance) SupportsDouble() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return !i.closed && i.ptr != nil && C.pwvst3_instance_supports_double(i.ptr) != 0
}

// Activate prepares the plugin for processing. maxFrames is the largest
// block the caller will pass to ProcessFloat or ProcessDouble. The instance
// can be activated again with different parameters; Activate deactivates the
// previous setup first.
func (i *Instance) Activate(sampleRate float64, maxFrames int, format SampleFormat) error {
	if i == nil {
		return &Error{Op: "activate", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return &Error{Op: "activate", Message: "closed", Kind: ErrClosed}
	}
	if math.IsNaN(sampleRate) || math.IsInf(sampleRate, 0) {
		return &Error{Op: "activate", Message: "sample rate must be finite"}
	}
	if sampleRate <= 0 {
		return &Error{Op: "activate", Message: "sample rate must be positive"}
	}
	if maxFrames <= 0 {
		return &Error{Op: "activate", Message: "maximum block size must be positive"}
	}
	if format != SampleFloat32 && format != SampleFloat64 {
		return &Error{Op: "activate", Message: fmt.Sprintf("unknown sample format %d", format)}
	}
	var outErr *C.char
	ok := C.pwvst3_instance_activate(i.ptr, C.double(sampleRate), C.int32_t(maxFrames),
		C.int32_t(format), &outErr)
	if ok == 0 {
		// The shim deactivates an existing setup before installing the new
		// one, so a failed Activate always leaves the instance inactive.
		i.active = false
		i.maxFrames = 0
		i.freeChannelPtrsLocked()
		return withPath(takeCStringError(outErr, "failed to activate VST3 instance"), i.path, "activate")
	}
	if err := i.allocateChannelPtrsLocked(); err != nil {
		C.pwvst3_instance_deactivate(i.ptr)
		i.active = false
		i.sampleFormat = 0
		i.maxFrames = 0
		return err
	}
	i.active = true
	i.sampleFormat = format
	i.maxFrames = maxFrames
	return nil
}

// Deactivate stops processing. It is safe to call when the instance is not
// active.
func (i *Instance) Deactivate() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_deactivate(i.ptr)
	i.active = false
	i.freeChannelPtrsLocked()
}

// IsActive reports whether the instance is currently activated.
func (i *Instance) IsActive() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return !i.closed && i.active
}

// ProcessFloat processes one float32 block. inputs and outputs are flat
// channel lists in VST3 bus order; every channel must contain at least frames
// samples. The returned events belong to this block. At most MaxOutputEvents
// output events are returned; events beyond that limit are discarded.
//
// Output parameter changes from this block can be read with
// OutputParameterChanges until the next process call.
func (i *Instance) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if i == nil {
		return nil, &Error{Op: "process", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.checkProcessLocked(frames, len(inputs), len(outputs), SampleFloat32); err != nil {
		return nil, err
	}
	if err := checkChannelLengthsFloat(inputs, outputs, frames); err != nil {
		return nil, err
	}
	inPtr := i.fillFloatPtrArray(inputs, i.inPtrs)
	outPtr := i.fillFloatPtrArray(outputs, i.outPtrs)
	if len(inputs) > 0 && inPtr == nil {
		return nil, &Error{Op: "process", Message: "input channel pointers are not allocated"}
	}
	if len(outputs) > 0 && outPtr == nil {
		return nil, &Error{Op: "process", Message: "output channel pointers are not allocated"}
	}
	cEvents := makeMIDIEvents(events)
	var eventPtr *C.pwvst3_midi_event
	if len(cEvents) > 0 {
		eventPtr = &cEvents[0]
	}
	var outErr *C.char
	ok := C.pwvst3_instance_process_f32(i.ptr, C.int32_t(frames),
		(**C.float)(inPtr), C.int32_t(len(inputs)),
		(**C.float)(outPtr), C.int32_t(len(outputs)),
		eventPtr, C.int32_t(len(cEvents)), &outErr)
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(outputs)
	runtime.KeepAlive(cEvents)
	if ok == 0 {
		return nil, withPath(takeCStringError(outErr, "VST3 process failed"), i.path, "process")
	}
	return i.outputEventsLocked(), nil
}

// ProcessDouble is ProcessFloat for float64 sample buffers.
func (i *Instance) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if i == nil {
		return nil, &Error{Op: "process", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := i.checkProcessLocked(frames, len(inputs), len(outputs), SampleFloat64); err != nil {
		return nil, err
	}
	if err := checkChannelLengthsDouble(inputs, outputs, frames); err != nil {
		return nil, err
	}
	inPtr := i.fillDoublePtrArray(inputs, i.inPtrs)
	outPtr := i.fillDoublePtrArray(outputs, i.outPtrs)
	if len(inputs) > 0 && inPtr == nil {
		return nil, &Error{Op: "process", Message: "input channel pointers are not allocated"}
	}
	if len(outputs) > 0 && outPtr == nil {
		return nil, &Error{Op: "process", Message: "output channel pointers are not allocated"}
	}
	cEvents := makeMIDIEvents(events)
	var eventPtr *C.pwvst3_midi_event
	if len(cEvents) > 0 {
		eventPtr = &cEvents[0]
	}
	var outErr *C.char
	ok := C.pwvst3_instance_process_f64(i.ptr, C.int32_t(frames),
		(**C.double)(inPtr), C.int32_t(len(inputs)),
		(**C.double)(outPtr), C.int32_t(len(outputs)),
		eventPtr, C.int32_t(len(cEvents)), &outErr)
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(outputs)
	runtime.KeepAlive(cEvents)
	if ok == 0 {
		return nil, withPath(takeCStringError(outErr, "VST3 process failed"), i.path, "process")
	}
	return i.outputEventsLocked(), nil
}

func (i *Instance) checkProcessLocked(frames, inputs, outputs int, format SampleFormat) error {
	if i.closed || i.ptr == nil {
		return &Error{Op: "process", Message: "closed", Kind: ErrClosed}
	}
	if !i.active {
		return &Error{Op: "process", Message: "not activated", Kind: ErrNotActivated}
	}
	if i.sampleFormat != format {
		return &Error{Op: "process", Message: fmt.Sprintf("instance is activated for %d-bit samples", sampleFormatBits(i.sampleFormat))}
	}
	if frames <= 0 {
		return &Error{Op: "process", Message: "block size must be positive"}
	}
	if i.maxFrames > 0 && frames > i.maxFrames {
		return &Error{Op: "process", Message: fmt.Sprintf("block size %d exceeds the activated maximum %d", frames, i.maxFrames)}
	}
	if inputs != i.info.Inputs || outputs != i.info.Outputs {
		return &Error{Op: "process", Message: fmt.Sprintf("channel count changed: got %d in/%d out, want %d in/%d out",
			inputs, outputs, i.info.Inputs, i.info.Outputs)}
	}
	return nil
}

func sampleFormatBits(format SampleFormat) int {
	if format == SampleFloat64 {
		return 64
	}
	return 32
}

// OutputEvents returns the events produced by the most recent process call.
// They remain valid until the next process call; this method copies them.
func (i *Instance) OutputEvents() []MIDIEvent {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil
	}
	return i.outputEventsLocked()
}

func (i *Instance) outputEventsLocked() []MIDIEvent {
	count := int(C.pwvst3_instance_output_event_count(i.ptr))
	if count <= 0 {
		return nil
	}
	events := make([]MIDIEvent, 0, count)
	for index := 0; index < count; index++ {
		var frame C.uint32_t
		var data *C.uint8_t
		var size C.uint32_t
		if C.pwvst3_instance_output_event(i.ptr, C.int32_t(index), &frame, &data, &size) == 0 {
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

// OutputParameterChanges returns the automation emitted by the plugin during
// the most recent process call. The slice is a copy; the values are valid
// until the next process call.
func (i *Instance) OutputParameterChanges() []ParameterChange {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil
	}
	count := int(C.pwvst3_instance_output_parameter_change_count(i.ptr))
	if count <= 0 {
		return nil
	}
	changes := make([]ParameterChange, 0, count)
	for index := 0; index < count; index++ {
		var id C.uint32_t
		var offset C.int32_t
		var value C.double
		if C.pwvst3_instance_output_parameter_change(i.ptr, C.int32_t(index), &id, &offset, &value) == 0 {
			continue
		}
		changes = append(changes, ParameterChange{
			ID:           uint32(id),
			SampleOffset: int(offset),
			Value:        float64(value),
		})
	}
	return changes
}

// SetProcessContext sets the transport context used by subsequent process
// calls. The library advances projectTimeSamples and continuousTimeSamples by
// the processed frame count after every block; all other fields are preserved
// until the caller sets a new context.
func (i *Instance) SetProcessContext(ctx ProcessContext) {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	cctx := ctx.toC()
	C.pwvst3_instance_set_process_context(i.ptr, &cctx)
}

// ClearPendingParameters discards host automation queued for the next process
// call. It is used after restoring state so automation from before the restore
// does not overwrite the restored values.
func (i *Instance) ClearPendingParameters() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_clear_pending_parameters(i.ptr)
}

// ClearProcessContext removes a context supplied by SetProcessContext and
// restores the default context that is derived from the processed sample
// count.
func (i *Instance) ClearProcessContext() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_clear_process_context(i.ptr)
}

// ProcessContext returns the context used by the most recent process call.
// Before the first process call it returns the zero context until
// SetProcessContext is called.
func (i *Instance) ProcessContext() ProcessContext {
	if i == nil {
		return ProcessContext{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return ProcessContext{}
	}
	var cctx C.pwvst3_process_context
	C.pwvst3_instance_get_process_context(i.ptr, &cctx)
	return processContextFromC(cctx)
}

// TakeRestartFlags returns and clears the flags the plugin passed to
// IComponentHandler::restartComponent.
func (i *Instance) TakeRestartFlags() int32 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0
	}
	return int32(C.pwvst3_instance_take_restart_flags(i.ptr))
}

// TakeParameterChanges returns and clears the parameter edits requested by
// the plugin editor through IComponentHandler::performEdit. At most
// MaxPendingParameterChanges edits are retained; newer edits beyond that limit
// are discarded.
func (i *Instance) TakeParameterChanges() []ParameterChange {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil
	}
	count := int(C.pwvst3_instance_parameter_change_count(i.ptr))
	if count <= 0 {
		return nil
	}
	changes := make([]ParameterChange, 0, count)
	for index := 0; index < count; index++ {
		var id C.uint32_t
		var value C.double
		if C.pwvst3_instance_parameter_change(i.ptr, C.int32_t(index), &id, &value) == 0 {
			continue
		}
		changes = append(changes, ParameterChange{ID: uint32(id), Value: float64(value)})
	}
	C.pwvst3_instance_clear_parameter_changes(i.ptr)
	return changes
}

func (i *Instance) readInfo() Info {
	info := Info{
		Path:       i.path,
		FileName:   FileNameOf(i.path),
		ModulePath: i.modulePath,
		Class:      i.class,
	}
	if i.ptr == nil {
		return info
	}
	info.Inputs = int(C.pwvst3_instance_audio_inputs(i.ptr))
	info.Outputs = int(C.pwvst3_instance_audio_outputs(i.ptr))
	info.MIDIInputChannels = int(C.pwvst3_instance_midi_input_channels(i.ptr))
	info.MIDIOutputChannels = int(C.pwvst3_instance_midi_output_channels(i.ptr))
	info.FloatProcessing = C.pwvst3_instance_supports_float(i.ptr) != 0
	info.DoubleProcessing = C.pwvst3_instance_supports_double(i.ptr) != 0
	info.LatencySamples = uint32(C.pwvst3_instance_latency_samples(i.ptr))
	info.TailSamples = uint32(C.pwvst3_instance_tail_samples(i.ptr))
	info.HasEditor = C.pwvst3_instance_has_editor(i.ptr) != 0
	busCount := int(C.pwvst3_instance_bus_count(i.ptr))
	if busCount > 0 {
		info.Buses = make([]Bus, 0, busCount)
		for index := 0; index < busCount; index++ {
			var bus C.pwvst3_bus_info
			if C.pwvst3_instance_bus_info(i.ptr, C.int32_t(index), &bus) == 0 {
				continue
			}
			info.Buses = append(info.Buses, Bus{
				MediaType: MediaType(bus.media_type),
				Direction: BusDirection(bus.direction),
				Type:      BusType(bus.bus_type),
				Index:     int(bus.index),
				Channels:  int(bus.channels),
				Name:      C.GoString(&bus.name[0]),
			})
		}
	}
	return info
}

// Describe returns Info together with the parameter and program lists of the
// edit controller. It performs one controller query per parameter and program
// and is therefore intended for inspection, not for the audio thread.
func (i *Instance) Describe() Info {
	info := i.Info()
	count := i.ParameterCount()
	if count > 0 {
		info.Parameters = make([]Parameter, 0, count)
		for index := 0; index < count; index++ {
			if parameter, ok := i.Parameter(index); ok {
				info.Parameters = append(info.Parameters, parameter)
			}
		}
	}
	for _, list := range i.ProgramLists() {
		names := i.ProgramNames(list.ID)
		info.ProgramLists = append(info.ProgramLists, ProgramList{
			ID:           list.ID,
			Name:         list.Name,
			ProgramCount: list.ProgramCount,
			Programs:     names,
		})
		info.Programs = append(info.Programs, names...)
	}
	return info
}

func copyInfo(info Info) Info {
	info.Buses = append([]Bus(nil), info.Buses...)
	info.Parameters = append([]Parameter(nil), info.Parameters...)
	if len(info.ProgramLists) > 0 {
		lists := make([]ProgramList, len(info.ProgramLists))
		for index, list := range info.ProgramLists {
			lists[index] = list
			lists[index].Programs = append([]string(nil), list.Programs...)
		}
		info.ProgramLists = lists
	}
	info.Programs = append([]string(nil), info.Programs...)
	return info
}

// allocateChannelPtrsLocked reserves the channel pointer arrays for the
// current bus layout. Activate calls it once per activation; Deactivate and
// Close release them again.
func (i *Instance) allocateChannelPtrsLocked() error {
	i.freeChannelPtrsLocked()
	pointerSize := C.size_t(unsafe.Sizeof(C.uintptr_t(0)))
	if i.info.Inputs > 0 {
		i.inPtrs = C.malloc(C.size_t(i.info.Inputs) * pointerSize)
		if i.inPtrs == nil {
			return &Error{Op: "activate", Message: "cannot allocate input channel pointers"}
		}
	}
	if i.info.Outputs > 0 {
		i.outPtrs = C.malloc(C.size_t(i.info.Outputs) * pointerSize)
		if i.outPtrs == nil {
			i.freeChannelPtrsLocked()
			return &Error{Op: "activate", Message: "cannot allocate output channel pointers"}
		}
	}
	return nil
}

func (i *Instance) freeChannelPtrsLocked() {
	if i.inPtrs != nil {
		C.free(i.inPtrs)
		i.inPtrs = nil
	}
	if i.outPtrs != nil {
		C.free(i.outPtrs)
		i.outPtrs = nil
	}
}

// fillFloatPtrArray writes the channel addresses into the preallocated C
// pointer array and returns it.
func (i *Instance) fillFloatPtrArray(buffers [][]float32, dst unsafe.Pointer) unsafe.Pointer {
	if len(buffers) == 0 || dst == nil {
		return nil
	}
	view := unsafe.Slice((*C.uintptr_t)(dst), len(buffers))
	for ch := range buffers {
		view[ch] = C.uintptr_t(uintptr(unsafe.Pointer(&buffers[ch][0])))
	}
	return dst
}

func (i *Instance) fillDoublePtrArray(buffers [][]float64, dst unsafe.Pointer) unsafe.Pointer {
	if len(buffers) == 0 || dst == nil {
		return nil
	}
	view := unsafe.Slice((*C.uintptr_t)(dst), len(buffers))
	for ch := range buffers {
		view[ch] = C.uintptr_t(uintptr(unsafe.Pointer(&buffers[ch][0])))
	}
	return dst
}

func checkChannelLengthsFloat(inputs, outputs [][]float32, frames int) error {
	for ch := range inputs {
		if len(inputs[ch]) < frames {
			return &Error{Op: "process", Message: fmt.Sprintf("input channel %d has %d frames, want %d", ch, len(inputs[ch]), frames)}
		}
	}
	for ch := range outputs {
		if len(outputs[ch]) < frames {
			return &Error{Op: "process", Message: fmt.Sprintf("output channel %d has %d frames, want %d", ch, len(outputs[ch]), frames)}
		}
	}
	return nil
}

func checkChannelLengthsDouble(inputs, outputs [][]float64, frames int) error {
	for ch := range inputs {
		if len(inputs[ch]) < frames {
			return &Error{Op: "process", Message: fmt.Sprintf("input channel %d has %d frames, want %d", ch, len(inputs[ch]), frames)}
		}
	}
	for ch := range outputs {
		if len(outputs[ch]) < frames {
			return &Error{Op: "process", Message: fmt.Sprintf("output channel %d has %d frames, want %d", ch, len(outputs[ch]), frames)}
		}
	}
	return nil
}
