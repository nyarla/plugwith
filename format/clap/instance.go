package clap

/*
#include <stdlib.h>
#include <string.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"unsafe"
)

const (
	defaultOpenSampleRate = 44100
	defaultMinFrames      = 1
	defaultMaxFrames      = 8192

	// maxPorts bounds the port enumeration. A plugin that reports more
	// ports than this is treated as broken.
	maxPorts = 256

	// maxEventsPerBlock bounds the event lists handed to and received from
	// the plugin. MIDI merges rarely exceed this, and a fixed capacity
	// keeps the audio thread from growing the list.
	maxEventsPerBlock = 1024

	// processStatusError is CLAP_PROCESS_ERROR.
	processStatusError = 0
)

// Note dialect bits from clap/ext/note-ports.h.
const (
	// NoteDialectCLAP is the native clap_event_note encoding.
	NoteDialectCLAP = 1 << 0
	// NoteDialectMIDI is raw clap_event_midi.
	NoteDialectMIDI = 1 << 1
	// NoteDialectMIDIMPE is clap_event_midi with MPE semantics.
	NoteDialectMIDIMPE = 1 << 2
	// NoteDialectMIDI2 is clap_event_midi2.
	NoteDialectMIDI2 = 1 << 3
)

// AudioPort describes one CLAP audio port.
type AudioPort struct {
	ID           uint32
	Name         string
	ChannelCount int
	PortType     string
	Flags        uint32
	InPlacePair  uint32
}

// NotePort describes one CLAP note port.
type NotePort struct {
	ID                uint32
	Name              string
	SupportedDialects uint32
	PreferredDialect  uint32
}

// MIDIEvent is a raw MIDI message placed at a sample offset inside a process
// block.
type MIDIEvent struct {
	Frame uint32
	Data  []byte
}

// OpenOptions controls how a CLAP plugin instance is created.
type OpenOptions struct {
	// PluginID selects the plugin inside a bundled .clap library. When it is
	// empty, PluginIndex is used.
	PluginID string
	// PluginIndex selects the plugin when PluginID is empty. It defaults to
	// 0.
	PluginIndex int
	// SampleRate is reported to the plugin by Activate. It defaults to
	// 44100.
	SampleRate float64
	// MinFrames and MaxFrames bound the process block size. MaxFrames
	// defaults to 8192.
	MinFrames uint32
	MaxFrames uint32
	// Debug, when not nil, receives a line for every lifecycle call.
	Debug func(string)
}

func (o OpenOptions) withDefaults() OpenOptions {
	if o.SampleRate <= 0 {
		o.SampleRate = defaultOpenSampleRate
	}
	if o.MaxFrames == 0 {
		o.MaxFrames = defaultMaxFrames
	}
	if o.MinFrames == 0 {
		o.MinFrames = defaultMinFrames
	}
	if o.MinFrames > o.MaxFrames {
		o.MinFrames = o.MaxFrames
	}
	return o
}

// Instance is a loaded and initialized CLAP plugin. It keeps the library
// loaded until Close is called.
//
// The CLAP specification requires the plugin to be created, activated and
// destroyed on the main thread. Callers must make sure Open, Activate,
// Deactivate, OnMainThread and Close run on the same OS thread (for example
// by calling runtime.LockOSThread first). Process runs on the audio thread.
type Instance struct {
	// Info is the descriptor information of the selected plugin.
	Info *Info

	plugin  *C.clap_plugin_t
	host    *C.pw_host
	entry   *entry
	factory *pluginFactory

	audioInputs  []AudioPort
	audioOutputs []AudioPort
	noteInputs   []NotePort
	noteOutputs  []NotePort

	sampleRate  float64
	inChannels  int
	outChannels int

	capacity   int
	activated  bool
	processing bool

	inBuffers  []unsafe.Pointer
	outBuffers []unsafe.Pointer
	inPtrs     **C.float
	outPtrs    **C.float

	inEvents        *eventList
	outEvents       *eventList
	inPortChannels  []C.uint32_t
	outPortChannels []C.uint32_t

	steadyTime int64
	debug      func(string)

	pendingParams []paramChange

	guiCreated bool

	mu     sync.Mutex
	closed bool
}

// Open loads the CLAP library at path and creates one of its plugins. The
// plugin is initialized but not activated yet.
func Open(path string, opts OpenOptions) (*Instance, error) {
	opts = opts.withDefaults()

	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := Preflight(abs); err != nil {
		return nil, err
	}

	e, err := openEntry(abs)
	if err != nil {
		return nil, err
	}
	debug := func(format string, args ...any) {
		if opts.Debug != nil {
			opts.Debug(fmt.Sprintf(format, args...))
		}
	}

	if !e.version().IsCompatible() {
		e.close()
		return nil, fmt.Errorf("incompatible CLAP version %s", e.version())
	}
	if err := e.init(); err != nil {
		e.close()
		return nil, err
	}
	factory, err := e.factory()
	if err != nil {
		e.close()
		return nil, err
	}

	d, err := findDescriptor(factory, opts)
	if err != nil {
		e.close()
		return nil, err
	}
	info, err := describe(abs, d)
	if err != nil {
		e.close()
		return nil, err
	}
	debug("clap descriptor: %s (%s)", info.Details.ID, info.PluginName)

	host := C.pw_host_new()
	if host == nil {
		e.close()
		return nil, errors.New("cannot allocate the CLAP host")
	}

	inst := &Instance{
		Info:    &info,
		host:    host,
		entry:   e,
		factory: factory,
		debug:   opts.Debug,
	}
	if err := inst.create(info.Details.ID); err != nil {
		C.pw_host_free(host)
		e.close()
		return nil, err
	}
	debug("clap plugin created: %s", info.Details.ID)
	inst.Info.HasEditor = inst.HasGUI()

	inst.scanPorts()
	inst.inChannels = channelCount(inst.audioInputs)
	inst.outChannels = channelCount(inst.audioOutputs)
	inst.Info.Inputs = intPointer(inst.inChannels)
	inst.Info.Outputs = intPointer(inst.outChannels)
	inst.inPortChannels = portChannels(inst.audioInputs)
	inst.outPortChannels = portChannels(inst.audioOutputs)

	inst.inEvents, err = newEventList(maxEventsPerBlock)
	if err != nil {
		inst.Close()
		return nil, err
	}
	inst.outEvents, err = newEventList(maxEventsPerBlock)
	if err != nil {
		inst.Close()
		return nil, err
	}

	debug("clap ports: %d in / %d out audio, %d in / %d out note",
		inst.inChannels, inst.outChannels, len(inst.noteInputs), len(inst.noteOutputs))
	return inst, nil
}

func findDescriptor(factory *pluginFactory, opts OpenOptions) (*descriptor, error) {
	count := factory.pluginCount()
	if count <= 0 {
		return nil, errors.New("plugin factory exposes no plugins")
	}
	if count > maxPlugins {
		return nil, fmt.Errorf("plugin factory reports %d plugins (limit %d)", count, maxPlugins)
	}
	if opts.PluginID != "" {
		for index := 0; index < count; index++ {
			d := factory.descriptor(index)
			if d == nil {
				continue
			}
			if d.id() == opts.PluginID {
				return d, nil
			}
		}
		return nil, fmt.Errorf("plugin %q not found in %d plugin(s)", opts.PluginID, count)
	}
	if opts.PluginIndex < 0 || opts.PluginIndex >= count {
		return nil, fmt.Errorf("plugin index %d out of range (0..%d)", opts.PluginIndex, count-1)
	}
	d := factory.descriptor(opts.PluginIndex)
	if d == nil {
		return nil, fmt.Errorf("plugin %d: no descriptor", opts.PluginIndex)
	}
	return d, nil
}

func (i *Instance) create(pluginID string) error {
	cid := C.CString(pluginID)
	defer C.free(unsafe.Pointer(cid))

	plugin := C.pw_factory_create_plugin(i.factory.ptr, C.pw_host_iface(i.host), cid)
	if plugin == nil {
		return fmt.Errorf("plugin factory could not create %s", pluginID)
	}
	if !C.pw_plugin_init(plugin) {
		C.pw_plugin_destroy(plugin)
		return fmt.Errorf("plugin %s failed to initialize", pluginID)
	}
	i.plugin = plugin
	return nil
}

func (i *Instance) scanPorts() {
	// Audio ports.
	inCount := int(C.pw_audio_ports_count(i.plugin, C.bool(true)))
	outCount := int(C.pw_audio_ports_count(i.plugin, C.bool(false)))
	i.audioInputs = i.readAudioPorts(inCount, true)
	i.audioOutputs = i.readAudioPorts(outCount, false)

	// Note ports.
	inNotes := int(C.pw_note_ports_count(i.plugin, C.bool(true)))
	outNotes := int(C.pw_note_ports_count(i.plugin, C.bool(false)))
	i.noteInputs = i.readNotePorts(inNotes, true)
	i.noteOutputs = i.readNotePorts(outNotes, false)
}

func (i *Instance) readAudioPorts(count int, isInput bool) []AudioPort {
	if count <= 0 {
		return nil
	}
	if count > maxPorts {
		count = maxPorts
	}
	ports := make([]AudioPort, 0, count)
	for index := 0; index < count; index++ {
		var info C.clap_audio_port_info_t
		if !C.pw_audio_ports_get(i.plugin, C.uint32_t(index), C.bool(isInput), &info) {
			// Keep the entry so the port indices still match the plugin's
			// clap_process_t. A broken port gets no channels.
			ports = append(ports, AudioPort{})
			continue
		}
		channels := int(info.channel_count)
		if channels < 0 || channels > maxPorts {
			channels = 0
		}
		ports = append(ports, AudioPort{
			ID:           uint32(info.id),
			Name:         C.GoString(&info.name[0]),
			ChannelCount: channels,
			PortType:     C.GoString(info.port_type),
			Flags:        uint32(info.flags),
			InPlacePair:  uint32(info.in_place_pair),
		})
	}
	return ports
}

func (i *Instance) readNotePorts(count int, isInput bool) []NotePort {
	if count <= 0 {
		return nil
	}
	if count > maxPorts {
		count = maxPorts
	}
	ports := make([]NotePort, 0, count)
	for index := 0; index < count; index++ {
		var info C.clap_note_port_info_t
		if !C.pw_note_ports_get(i.plugin, C.uint32_t(index), C.bool(isInput), &info) {
			ports = append(ports, NotePort{})
			continue
		}
		ports = append(ports, NotePort{
			ID:                uint32(info.id),
			Name:              C.GoString(&info.name[0]),
			SupportedDialects: uint32(info.supported_dialects),
			PreferredDialect:  uint32(info.preferred_dialect),
		})
	}
	return ports
}

// AudioInputs returns the audio input ports of the plugin.
func (i *Instance) AudioInputs() []AudioPort { return i.audioInputs }

// AudioOutputs returns the audio output ports of the plugin.
func (i *Instance) AudioOutputs() []AudioPort { return i.audioOutputs }

// NoteInputs returns the note input ports of the plugin.
func (i *Instance) NoteInputs() []NotePort { return i.noteInputs }

// NoteOutputs returns the note output ports of the plugin.
func (i *Instance) NoteOutputs() []NotePort { return i.noteOutputs }

// SampleRate returns the sample rate passed to Activate.
func (i *Instance) SampleRate() float64 { return i.sampleRate }

// Activate prepares the plugin for processing with the given sample rate and
// block size range. It must run on the main thread.
func (i *Instance) Activate(sampleRate float64, minFrames, maxFrames uint32) error {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	if i.activated {
		return errors.New("clap plugin is already active")
	}
	if sampleRate <= 0 {
		sampleRate = defaultOpenSampleRate
	}
	if maxFrames == 0 {
		maxFrames = defaultMaxFrames
	}
	if minFrames == 0 {
		minFrames = defaultMinFrames
	}
	if minFrames > maxFrames {
		minFrames = maxFrames
	}

	if err := i.allocateBuffers(int(maxFrames)); err != nil {
		return err
	}
	i.debugf("clap activate: %.0f Hz, %d..%d frames", sampleRate, minFrames, maxFrames)
	if !C.pw_plugin_activate(i.plugin, C.double(sampleRate), C.uint32_t(minFrames), C.uint32_t(maxFrames)) {
		i.freeBuffers()
		return errors.New("clap plugin activate failed")
	}
	i.sampleRate = sampleRate
	i.capacity = int(maxFrames)
	i.activated = true
	i.steadyTime = 0
	return nil
}

// Deactivate stops processing and deactivates the plugin. It must run on the
// main thread.
func (i *Instance) Deactivate() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.deactivateLocked()
}

func (i *Instance) deactivateLocked() {
	if i.plugin == nil {
		return
	}
	if i.processing {
		// stop_processing is an audio-thread method. Normal shutdown stops
		// it from the JACK callback; when the audio thread is already gone
		// there is no safe place left to call it, so only clear our state.
		if C.pw_audio_thread_is_active() != 0 {
			C.pw_plugin_stop_processing(i.plugin)
		}
		i.processing = false
	}
	if i.activated {
		C.pw_plugin_deactivate(i.plugin)
		i.activated = false
	}
	i.freeBuffers()
}

// IsProcessing reports whether start_processing has been called and
// stop_processing has not.
func (i *Instance) IsProcessing() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.processing
}

// StartProcessing tells the plugin that processing is about to begin. The
// CLAP specification requires this on the audio thread; Process also calls it
// automatically on the first process cycle.
func (i *Instance) StartProcessing() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.startProcessingLocked()
}

func (i *Instance) startProcessingLocked() error {
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	if !i.activated {
		return errors.New("clap plugin is not active")
	}
	if i.processing {
		return nil
	}
	if !C.pw_plugin_start_processing(i.plugin) {
		return errors.New("clap plugin start_processing failed")
	}
	i.processing = true
	return nil
}

// StopProcessing tells the plugin that processing has stopped. The CLAP
// specification requires this on the audio thread.
func (i *Instance) StopProcessing() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && i.processing {
		C.pw_plugin_stop_processing(i.plugin)
		i.processing = false
	}
}

// Reset clears the plugin processing state.
func (i *Instance) Reset() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && i.activated {
		C.pw_plugin_reset(i.plugin)
		i.steadyTime = 0
	}
}

// ProcessFrame is one JACK process cycle.
type ProcessFrame struct {
	// Frames is the number of samples in this cycle.
	Frames int
	// Inputs holds one float32 slice per input channel, in audio port order.
	Inputs [][]float32
	// Outputs holds one float32 slice per output channel, in audio port
	// order. The slices are overwritten.
	Outputs [][]float32
	// Events are the input MIDI events for this cycle.
	Events []MIDIEvent
}

// ProcessResult reports what the plugin produced for a process cycle.
type ProcessResult struct {
	// Status is the clap_process_status of the last processed block.
	Status int32
	// Events are the MIDI events the plugin emitted.
	Events []MIDIEvent
}

// paramChange is a parameter value queued for the next process call.
type paramChange struct {
	id    uint32
	value float64
}

// QueueParameter asks the plugin to apply a plain parameter value in the next
// process call. CLAP delivers host automation through process events, so
// set_value from the main thread is not available in clap.params.
func (i *Instance) QueueParameter(id uint32, value float64) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || len(i.pendingParams) >= maxEventsPerBlock {
		return
	}
	i.pendingParams = append(i.pendingParams, paramChange{id: id, value: value})
}

// Process runs the plugin for one process cycle. Blocks larger than the
// activated maximum frame count are split into several plugin calls.
func (i *Instance) Process(frame ProcessFrame) (ProcessResult, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	if i.plugin == nil || i.closed {
		return ProcessResult{}, errors.New("clap plugin is closed")
	}
	if !i.activated {
		return ProcessResult{}, errors.New("clap plugin is not active")
	}
	if !i.processing {
		// start_processing is an audio-thread call. The JACK process
		// callback is the first safe place to make it.
		if err := i.startProcessingLocked(); err != nil {
			return ProcessResult{}, err
		}
	}
	if frame.Frames <= 0 {
		return ProcessResult{}, nil
	}
	if len(frame.Inputs) != i.inChannels {
		return ProcessResult{}, fmt.Errorf("got %d input channels, want %d", len(frame.Inputs), i.inChannels)
	}
	if len(frame.Outputs) != i.outChannels {
		return ProcessResult{}, fmt.Errorf("got %d output channels, want %d", len(frame.Outputs), i.outChannels)
	}
	for ch, data := range frame.Inputs {
		if len(data) < frame.Frames {
			return ProcessResult{}, fmt.Errorf("input channel %d has %d frames, want %d", ch, len(data), frame.Frames)
		}
	}
	for ch, data := range frame.Outputs {
		if len(data) < frame.Frames {
			return ProcessResult{}, fmt.Errorf("output channel %d has %d frames, want %d", ch, len(data), frame.Frames)
		}
	}

	var result ProcessResult
	offset := 0
	for offset < frame.Frames {
		n := frame.Frames - offset
		if n > i.capacity {
			n = i.capacity
		}

		i.copyInputs(frame.Inputs, offset, n)
		for _, buffer := range i.outBuffers {
			C.memset(buffer, 0, C.size_t(n)*C.size_t(unsafe.Sizeof(C.float(0))))
		}

		C.pw_event_list_clear(i.inEvents.ptr)
		for _, event := range frame.Events {
			if int(event.Frame) < offset || int(event.Frame) >= offset+n {
				continue
			}
			i.inEvents.pushMIDI(event.Frame-uint32(offset), event.Data)
		}
		for _, change := range i.pendingParams {
			C.pw_event_list_push_param_value(i.inEvents.ptr, 0, C.clap_id(change.id), C.double(change.value))
		}
		i.pendingParams = nil
		C.pw_event_list_clear(i.outEvents.ptr)

		i.debugf("clap process: %d frames at %d", n, i.steadyTime)
		status := int32(C.pw_plugin_process(
			i.plugin,
			C.int64_t(i.steadyTime),
			C.uint32_t(n),
			nil,
			pointerToUint32(i.inPortChannels),
			pointerToUint32(i.outPortChannels),
			C.uint32_t(len(i.audioInputs)),
			C.uint32_t(len(i.audioOutputs)),
			i.inPtrs,
			i.outPtrs,
			i.inEvents.ptr,
			i.outEvents.ptr,
		))
		result.Status = status

		if events := i.outEvents.midiEvents(uint32(offset)); len(events) > 0 {
			result.Events = append(result.Events, events...)
		}
		i.copyOutputs(frame.Outputs, offset, n)

		i.steadyTime += int64(n)
		offset += n
		if status == processStatusError {
			return result, errors.New("clap process failed")
		}
	}
	return result, nil
}

// OnMainThread calls the plugin's on_main_thread callback. It must run on the
// main thread.
func (i *Instance) OnMainThread() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && !i.closed {
		C.pw_plugin_on_main_thread(i.plugin)
	}
}

// Requests reports the host requests the plugin made since the last call.
type Requests struct {
	Restart  bool
	Process  bool
	Callback bool
}

// TakeRequests returns and clears the host request flags.
func (i *Instance) TakeRequests() Requests {
	if i.host == nil {
		return Requests{}
	}
	return Requests{
		Restart:  C.pw_host_take_restart(i.host) != 0,
		Process:  C.pw_host_take_process(i.host) != 0,
		Callback: C.pw_host_take_callback(i.host) != 0,
	}
}

// Close deactivates and destroys the plugin and unloads the library. It must
// run on the main thread. It is safe to call more than once.
func (i *Instance) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	i.closed = true

	i.deactivateLocked()

	if i.guiCreated && i.plugin != nil {
		C.pw_gui_destroy(i.plugin)
		i.guiCreated = false
	}

	if i.inEvents != nil {
		i.inEvents.free()
		i.inEvents = nil
	}
	if i.outEvents != nil {
		i.outEvents.free()
		i.outEvents = nil
	}
	if i.plugin != nil {
		C.pw_plugin_destroy(i.plugin)
		i.plugin = nil
	}
	if i.host != nil {
		C.pw_host_free(i.host)
		i.host = nil
	}
	if i.entry != nil {
		i.entry.close()
		i.entry = nil
	}
	i.factory = nil
	return nil
}

func (i *Instance) allocateBuffers(frames int) error {
	if frames <= 0 {
		frames = 1
	}
	if i.capacity == frames && i.inPtrs != nil && i.outPtrs != nil {
		return nil
	}
	i.freeBuffers()

	if i.inChannels > 0 {
		i.inBuffers = make([]unsafe.Pointer, i.inChannels)
		i.inPtrs = allocFloatPointers(i.inChannels)
	}
	if i.outChannels > 0 {
		i.outBuffers = make([]unsafe.Pointer, i.outChannels)
		i.outPtrs = allocFloatPointers(i.outChannels)
	}
	if (i.inChannels > 0 && i.inPtrs == nil) || (i.outChannels > 0 && i.outPtrs == nil) {
		i.freeBuffers()
		return errors.New("cannot allocate the CLAP audio buffers")
	}

	size := C.size_t(frames) * C.size_t(unsafe.Sizeof(C.float(0)))
	for ch := 0; ch < i.inChannels; ch++ {
		buffer := C.malloc(size)
		if buffer == nil {
			i.freeBuffers()
			return errors.New("cannot allocate the CLAP audio buffers")
		}
		i.inBuffers[ch] = buffer
	}
	for ch := 0; ch < i.outChannels; ch++ {
		buffer := C.malloc(size)
		if buffer == nil {
			i.freeBuffers()
			return errors.New("cannot allocate the CLAP audio buffers")
		}
		i.outBuffers[ch] = buffer
	}
	i.capacity = frames
	i.bindPointers()
	return nil
}

func (i *Instance) bindPointers() {
	if i.inPtrs != nil {
		pointers := unsafe.Slice(i.inPtrs, i.inChannels)
		for ch, buffer := range i.inBuffers {
			pointers[ch] = (*C.float)(buffer)
		}
	}
	if i.outPtrs != nil {
		pointers := unsafe.Slice(i.outPtrs, i.outChannels)
		for ch, buffer := range i.outBuffers {
			pointers[ch] = (*C.float)(buffer)
		}
	}
}

func (i *Instance) freeBuffers() {
	for _, buffer := range i.inBuffers {
		C.free(buffer)
	}
	for _, buffer := range i.outBuffers {
		C.free(buffer)
	}
	i.inBuffers = nil
	i.outBuffers = nil
	if i.inPtrs != nil {
		C.free(unsafe.Pointer(i.inPtrs))
		i.inPtrs = nil
	}
	if i.outPtrs != nil {
		C.free(unsafe.Pointer(i.outPtrs))
		i.outPtrs = nil
	}
	i.capacity = 0
}

func allocFloatPointers(count int) **C.float {
	if count <= 0 {
		return nil
	}
	return (**C.float)(C.malloc(C.size_t(count) * C.size_t(unsafe.Sizeof((*C.float)(nil)))))
}

func (i *Instance) copyInputs(inputs [][]float32, offset, frames int) {
	for ch, buffer := range i.inBuffers {
		src := inputs[ch][offset : offset+frames]
		if frames == 0 || len(src) == 0 {
			continue
		}
		C.memcpy(buffer, unsafe.Pointer(&src[0]), C.size_t(frames)*C.size_t(unsafe.Sizeof(C.float(0))))
	}
}

func (i *Instance) copyOutputs(outputs [][]float32, offset, frames int) {
	for ch, buffer := range i.outBuffers {
		dst := outputs[ch][offset : offset+frames]
		if frames == 0 || len(dst) == 0 {
			continue
		}
		C.memcpy(unsafe.Pointer(&dst[0]), buffer, C.size_t(frames)*C.size_t(unsafe.Sizeof(C.float(0))))
	}
}

func portChannels(ports []AudioPort) []C.uint32_t {
	if len(ports) == 0 {
		return nil
	}
	channels := make([]C.uint32_t, len(ports))
	for index, port := range ports {
		channels[index] = C.uint32_t(port.ChannelCount)
	}
	return channels
}

func pointerToUint32(values []C.uint32_t) *C.uint32_t {
	if len(values) == 0 {
		return nil
	}
	return &values[0]
}

func (i *Instance) debugf(format string, args ...any) {
	if i.debug != nil {
		i.debug(fmt.Sprintf(format, args...))
	}
}

func channelCount(ports []AudioPort) int {
	total := 0
	for _, port := range ports {
		total += port.ChannelCount
	}
	return total
}

func intPointer(value int) *int { return &value }
