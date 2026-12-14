package clap

/*
#include <stdlib.h>
#include <string.h>

#include "shim.h"
*/
import "C"

import (
	"fmt"
	"math"
	"sort"
	"sync"
	"unsafe"
)

const (
	// MaxBlockFrames is the largest block Activate accepts.
	MaxBlockFrames = 1 << 20
	// MaxPorts bounds audio and note port enumeration.
	MaxPorts = 256
	// MaxChannels bounds the channel count of one audio port.
	MaxChannels = 1024
)

// ProcessStatus is clap_process_status.
type ProcessStatus int32

const (
	ProcessError              ProcessStatus = 0
	ProcessContinue           ProcessStatus = 1
	ProcessContinueIfNotQuiet ProcessStatus = 2
	ProcessTail               ProcessStatus = 3
	ProcessSleep              ProcessStatus = 4
)

// ProcessResult reports what the plugin produced for a process call.
type ProcessResult struct {
	// Status is the clap_process_status of the last processed chunk.
	Status ProcessStatus
	// Events are the output events, with times relative to the start of the
	// frame passed to ProcessFloat or ProcessDouble. They are copied before
	// the process call returns, so concurrent process calls cannot overwrite
	// a result the caller still holds.
	Events []Event
}

// paramChange is a parameter value queued for the next process or flush.
type paramChange struct {
	id    uint32
	value float64
}

// Instance is a loaded and initialized CLAP plugin.
//
// Open, Activate, Deactivate, GUI calls and Close must run on the plugin's
// main thread. Process, StartProcessing, StopProcessing and Reset must run on
// the audio thread. The package serializes calls with a mutex, but it does not
// pin goroutines to OS threads; see the package documentation.
type Instance struct {
	mu sync.Mutex

	path       string
	modulePath string
	info       Info
	debug      func(string)

	entry  *moduleEntry
	host   *C.pwclap_host
	plugin *C.clap_plugin_t

	sampleRate float64
	minFrames  uint32
	maxFrames  uint32
	// The OpenOptions values are the defaults Activate uses when it is
	// called with zero (or an invalid sample rate). The active values above
	// are overwritten by Activate, so keeping both makes the option
	// meaningful instead of silently ignored (CL-02).
	openSampleRate float64
	openMinFrames  uint32
	openMaxFrames  uint32
	capacity       int
	steadyTime     int64

	active     bool
	processing bool
	closed     bool

	audioInputs  []AudioPort
	audioOutputs []AudioPort
	noteInputs   []NotePort
	noteOutputs  []NotePort
	inPorts      []C.uint32_t
	outPorts     []C.uint32_t

	inFloat       unsafe.Pointer
	outFloat      unsafe.Pointer
	inDouble      unsafe.Pointer
	outDouble     unsafe.Pointer
	inFloatPtrs   []unsafe.Pointer
	outFloatPtrs  []unsafe.Pointer
	inDoublePtrs  []unsafe.Pointer
	outDoublePtrs []unsafe.Pointer

	inEvents  *eventList
	outEvents *eventList

	pendingParams []paramChange

	// audioParams is a fixed ring for host parameter writes from the audio
	// thread. It is separate from pendingParams so QueueParameterValue does
	// not need i.mu or the plugin's clap.params callbacks (X-06/X-31).
	audioParamMu    sync.Mutex
	audioParams     []paramChange
	audioParamHead  int
	audioParamCount int

	// queuedEvents and resultEvents are process-call scratch space. They are
	// reused so a normal block does not allocate the event envelopes on the
	// audio thread (X-06). Event payload bytes are still copied per block.
	queuedEvents []Event
	resultEvents []Event

	guiCreated  bool
	guiFloating bool

	haveContext bool
	context     ProcessContext
}

// openInstance creates the selected plugin using a retained module entry. The
// caller owns one reference for the instance; openInstance releases it again
// if creation fails.
func openInstance(path, modulePath string, info Info, opts OpenOptions, entry *moduleEntry, debug func(string)) (*Instance, error) {
	opts = opts.withDefaults()
	factory, err := entry.factory()
	if err != nil {
		entry.release()
		return nil, err
	}
	host := C.pwclap_host_new()
	if host == nil {
		entry.release()
		return nil, &Error{Path: path, Op: "open instance", Message: "cannot allocate the CLAP host"}
	}
	cid := cString(info.ID)
	defer freeC(unsafe.Pointer(cid))
	plugin := C.pwclap_factory_create_plugin(factory, C.pwclap_host_iface(host), cid)
	if plugin == nil {
		C.pwclap_host_free(host)
		entry.release()
		return nil, &Error{Path: path, Op: "create plugin", Message: fmt.Sprintf("plugin factory could not create %s", info.ID), Kind: ErrPluginNotFound}
	}
	if !cBool(C.pwclap_plugin_init(plugin)) {
		C.pwclap_plugin_destroy(plugin)
		C.pwclap_host_free(host)
		entry.release()
		return nil, &Error{Path: path, Op: "init plugin", Message: fmt.Sprintf("plugin %s failed to initialize", info.ID)}
	}
	inst := &Instance{
		path:           path,
		modulePath:     modulePath,
		info:           info,
		debug:          debug,
		entry:          entry,
		host:           host,
		plugin:         plugin,
		sampleRate:     opts.SampleRate,
		minFrames:      opts.MinFrames,
		maxFrames:      opts.MaxFrames,
		openSampleRate: opts.SampleRate,
		openMinFrames:  opts.MinFrames,
		openMaxFrames:  opts.MaxFrames,
		audioInputs:    nil,
		audioParams:    make([]paramChange, MaxEventsPerBlock),
	}
	inst.inEvents, err = newEventList(MaxEventsPerBlock)
	if err != nil {
		_ = inst.Close()
		return nil, err
	}
	inst.outEvents, err = newEventList(MaxEventsPerBlock)
	if err != nil {
		_ = inst.Close()
		return nil, err
	}
	inst.refreshInfoLocked()
	debugf(debug, "clap ports: %d in / %d out audio, %d in / %d out note",
		inst.info.Inputs, inst.info.Outputs, len(inst.noteInputs), len(inst.noteOutputs))
	return inst, nil
}

// Info returns the cached descriptor and capability information. Parameters
// are not included; use Describe for a snapshot that includes them.
func (i *Instance) Info() Info {
	if i == nil {
		return Info{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return copyInfo(i.info)
}

// Describe returns Info together with the current parameter descriptors. It
// performs one query per parameter and is intended for inspection, not for the
// audio thread.
func (i *Instance) Describe() Info {
	info := i.Info()
	info.Parameters = i.Parameters()
	return info
}

// RefreshInfo re-reads ports, latency, tail and editor availability after a
// plugin restart. It is a no-op while the instance is active; deactivate first
// and call RefreshInfo before reactivating.
func (i *Instance) RefreshInfo() Info {
	if i == nil {
		return Info{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return Info{}
	}
	if i.active {
		return copyInfo(i.info)
	}
	i.refreshInfoLocked()
	return copyInfo(i.info)
}

// RefreshLatencyTail re-reads the values reported by clap.latency and
// clap.tail. Both extensions may report new values while the plugin is
// active, so the caller can answer a latency_changed / tail_changed request
// without deactivating the plugin. The returned values are also stored in the
// cached Info.
func (i *Instance) RefreshLatencyTail() (latency, tail uint32) {
	if i == nil {
		return 0, 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0, 0
	}
	i.info.LatencySamples = uint32(C.pwclap_plugin_latency(i.plugin))
	i.info.TailSamples = uint32(C.pwclap_plugin_tail(i.plugin))
	return i.info.LatencySamples, i.info.TailSamples
}

// Path returns the absolute, cleaned path passed to Open.
func (i *Instance) Path() string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.path
}

// ModulePath returns the absolute library path.
func (i *Instance) ModulePath() string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.modulePath
}

// PluginID returns the descriptor ID of the selected plugin.
func (i *Instance) PluginID() string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.info.ID
}

// PluginName returns the descriptor name of the selected plugin.
func (i *Instance) PluginName() string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.info.Name
}

// CLAPVersion returns the CLAP version the library was built against.
func (i *Instance) CLAPVersion() Version {
	if i == nil {
		return Version{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.info.CLAPVersion
}

// SupportsFloat reports whether 32-bit processing is available. CLAP audio
// ports always require 32-bit support, so an open instance returns true.
func (i *Instance) SupportsFloat() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.plugin != nil && !i.closed
}

// SupportsDouble reports whether every audio port allows 64-bit samples. A
// plugin without audio ports returns true because there is nothing to format.
func (i *Instance) SupportsDouble() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.plugin != nil && !i.closed && i.info.DoubleProcessing
}

// Activate prepares the plugin for processing. It must run on the main thread.
func (i *Instance) Activate(sampleRate float64, minFrames, maxFrames uint32) error {
	if i == nil {
		return &Error{Op: "activate", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: "activate", Message: "closed", Kind: ErrClosed}
	}
	if i.active {
		return &Error{Op: "activate", Message: "already activated", Kind: ErrAlreadyActive}
	}
	if sampleRate <= 0 || math.IsNaN(sampleRate) || math.IsInf(sampleRate, 0) {
		// A zero or invalid rate means "use the value from OpenOptions".
		sampleRate = i.openSampleRate
		if sampleRate <= 0 {
			sampleRate = 44100
		}
	}
	if minFrames == 0 {
		minFrames = i.openMinFrames
		if minFrames == 0 {
			minFrames = 1
		}
	}
	if maxFrames == 0 {
		maxFrames = i.openMaxFrames
		if maxFrames == 0 {
			maxFrames = 8192
		}
	}
	if maxFrames > MaxBlockFrames {
		return &Error{Op: "activate", Message: fmt.Sprintf("max frames %d exceeds the limit %d", maxFrames, MaxBlockFrames)}
	}
	if minFrames > maxFrames {
		minFrames = maxFrames
	}
	if err := i.allocateBuffersLocked(int(maxFrames)); err != nil {
		return err
	}
	debugf(i.debug, "clap activate: %.0f Hz, %d..%d frames", sampleRate, minFrames, maxFrames)
	if !cBool(C.pwclap_plugin_activate(i.plugin, C.double(sampleRate), C.uint32_t(minFrames), C.uint32_t(maxFrames))) {
		i.freeBuffersLocked()
		return &Error{Op: "activate", Message: "plugin activate failed"}
	}
	i.sampleRate = sampleRate
	i.minFrames = minFrames
	i.maxFrames = maxFrames
	i.capacity = int(maxFrames)
	i.active = true
	i.processing = false
	i.steadyTime = 0
	return nil
}

// Deactivate stops processing and deactivates the plugin. It must run on the
// main thread. When processing was started without the audio-thread marker,
// Deactivate clears the local state without calling stop_processing; use
// StopProcessing on the audio thread for that.
func (i *Instance) Deactivate() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.deactivateLocked()
}

func (i *Instance) deactivateLocked() {
	if i.plugin == nil {
		return
	}
	if i.processing {
		if C.pwclap_audio_thread_is_active() != 0 {
			C.pwclap_plugin_stop_processing(i.plugin)
		}
		i.processing = false
	}
	if i.active {
		C.pwclap_plugin_deactivate(i.plugin)
		i.active = false
	}
	i.freeBuffersLocked()
	i.steadyTime = 0
}

// IsActive reports whether the plugin is activated.
func (i *Instance) IsActive() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.active
}

// IsProcessing reports whether StartProcessing succeeded and StopProcessing
// has not run.
func (i *Instance) IsProcessing() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.processing
}

// SampleRate returns the sample rate passed to Activate.
func (i *Instance) SampleRate() float64 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.sampleRate
}

// MaxFrames returns the maximum block size passed to Activate.
func (i *Instance) MaxFrames() uint32 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.maxFrames
}

// MinFrames returns the minimum block size passed to Activate.
func (i *Instance) MinFrames() uint32 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.minFrames
}

// StartProcessing tells the plugin that processing is about to begin. The CLAP
// specification requires this on the audio thread. Process calls it
// automatically on the first process cycle.
func (i *Instance) StartProcessing() error {
	if i == nil {
		return &Error{Op: "start processing", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.startProcessingLocked()
}

func (i *Instance) startProcessingLocked() error {
	if i.plugin == nil || i.closed {
		return &Error{Op: "start processing", Message: "closed", Kind: ErrClosed}
	}
	if !i.active {
		return &Error{Op: "start processing", Message: "not activated", Kind: ErrNotActivated}
	}
	if i.processing {
		return nil
	}
	if !cBool(C.pwclap_plugin_start_processing(i.plugin)) {
		return &Error{Op: "start processing", Message: "plugin rejected start_processing"}
	}
	i.processing = true
	return nil
}

// StopProcessing tells the plugin that processing has stopped. It must run on
// the audio thread.
func (i *Instance) StopProcessing() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && i.processing {
		C.pwclap_plugin_stop_processing(i.plugin)
		i.processing = false
	}
}

// Reset clears the plugin processing state without changing parameters.
func (i *Instance) Reset() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && !i.closed && i.active {
		C.pwclap_plugin_reset(i.plugin)
		i.steadyTime = 0
	}
}

// EnterAudioThread marks the calling OS thread as the plugin's audio thread
// until the returned function is called. It makes clap.thread-check report the
// truth around Process and the other audio-thread calls.
func (i *Instance) EnterAudioThread() func() {
	return EnterAudioThread()
}

// EnterAudioThread marks the calling OS thread as a CLAP audio thread until the
// returned function is called. Unlike Instance.EnterAudioThread it does not
// need an open plugin, so a host can finish the audio-thread protocol
// (stop_processing) on a dedicated thread after its own audio thread stopped
// calling Process.
func EnterAudioThread() func() {
	previous := int(C.pwclap_audio_thread_enter())
	return func() {
		C.pwclap_audio_thread_leave(C.int(previous))
	}
}

// ProcessFloat runs the plugin for one block of 32-bit audio. Blocks larger
// than the activated maximum are split into several plugin calls. Events with
// a time outside [0, frames) are ignored.
func (i *Instance) ProcessFloat(frames int, inputs, outputs [][]float32, events []Event) (ProcessResult, error) {
	if i == nil {
		return ProcessResult{}, &Error{Op: "process", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.processLocked(frames, floatChannels(inputs), floatChannels(outputs), events, false)
}

// ProcessDouble runs the plugin for one block of 64-bit audio. The plugin must
// advertise 64-bit support on every audio port. Events with a time outside
// [0, frames) are ignored.
func (i *Instance) ProcessDouble(frames int, inputs, outputs [][]float64, events []Event) (ProcessResult, error) {
	if i == nil {
		return ProcessResult{}, &Error{Op: "process", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.processLocked(frames, doubleChannels(inputs), doubleChannels(outputs), events, true)
}

// channelSet is either a float32 or float64 set of channel slices.
type channelSet struct {
	f32 [][]float32
	f64 [][]float64
}

func floatChannels(channels [][]float32) channelSet  { return channelSet{f32: channels} }
func doubleChannels(channels [][]float64) channelSet { return channelSet{f64: channels} }
func (c channelSet) len() int {
	if c.f64 != nil {
		return len(c.f64)
	}
	return len(c.f32)
}

func (c channelSet) length(index int) int {
	if c.f64 != nil {
		return len(c.f64[index])
	}
	return len(c.f32[index])
}

func (i *Instance) processLocked(frames int, inputs, outputs channelSet, events []Event, double bool) (result ProcessResult, err error) {
	// The event envelopes accumulate in a reusable scratch slice, but the
	// caller may keep ProcessResult.Events until (and while) another Process
	// call runs. Copy them before releasing i.mu so concurrent process calls
	// can safely reuse the scratch (X-06, format/clap.TestConcurrentProcess).
	defer func() {
		if len(result.Events) > 0 {
			result.Events = append([]Event(nil), result.Events...)
		}
	}()
	if i.plugin == nil || i.closed {
		return ProcessResult{}, &Error{Op: "process", Message: "closed", Kind: ErrClosed}
	}
	if !i.active {
		return ProcessResult{}, &Error{Op: "process", Message: "not activated", Kind: ErrNotActivated}
	}
	if double && !i.info.DoubleProcessing {
		return ProcessResult{}, &Error{Op: "process", Message: "plugin does not support 64-bit audio", Kind: ErrUnsupportedSampleFormat}
	}
	if frames < 0 {
		return ProcessResult{}, &Error{Op: "process", Message: "negative frame count"}
	}
	if frames == 0 {
		return ProcessResult{}, nil
	}
	if !i.processing {
		if err := i.startProcessingLocked(); err != nil {
			return ProcessResult{}, err
		}
	}
	if got, want := inputs.len(), i.info.Inputs; got != want {
		return ProcessResult{}, &Error{Op: "process", Message: fmt.Sprintf("got %d input channels, want %d", got, want)}
	}
	if got, want := outputs.len(), i.info.Outputs; got != want {
		return ProcessResult{}, &Error{Op: "process", Message: fmt.Sprintf("got %d output channels, want %d", got, want)}
	}
	for channel := 0; channel < inputs.len(); channel++ {
		if inputs.length(channel) < frames {
			return ProcessResult{}, &Error{Op: "process", Message: fmt.Sprintf("input channel %d has %d frames, want %d", channel, inputs.length(channel), frames)}
		}
	}
	for channel := 0; channel < outputs.len(); channel++ {
		if outputs.length(channel) < frames {
			return ProcessResult{}, &Error{Op: "process", Message: fmt.Sprintf("output channel %d has %d frames, want %d", channel, outputs.length(channel), frames)}
		}
	}

	var transport *C.pwclap_transport
	if i.haveContext {
		context := i.context.toC()
		transport = &context
	}
	i.resultEvents = i.resultEvents[:0]
	offset := 0
	for offset < frames {
		n := frames - offset
		if n > i.capacity {
			n = i.capacity
		}

		i.copyInputsLocked(inputs, offset, n, double)
		i.clearOutputsLocked(n, double)

		i.inEvents.clear()
		queued := i.queuedEvents[:0]
		pendingCount := 0
		if offset == 0 {
			pendingCount = len(i.pendingParams)
			queued = i.appendPendingParameterEventsLocked(queued)
			queued = i.appendAudioParameterEvents(queued)
		}
		for _, event := range events {
			if event.Time < uint32(offset) || event.Time >= uint32(offset+n) {
				continue
			}
			copy := event
			copy.Time -= uint32(offset)
			queued = append(queued, copy)
		}
		sort.SliceStable(queued, func(a, b int) bool { return queued[a].Time < queued[b].Time })
		if len(queued) > i.inEvents.capacity {
			// Report the overflow instead of feeding a truncated event list
			// to the plugin. Pending parameter changes stay queued because
			// they are only cleared after a successful push (CL-03).
			i.queuedEvents = queued[:0]
			return result, &Error{
				Op:      "process",
				Message: fmt.Sprintf("%d input events exceed the %d event limit for this block", len(queued), i.inEvents.capacity),
			}
		}
		if err := i.inEvents.pushAll(queued, 0); err != nil {
			i.queuedEvents = queued[:0]
			return result, err
		}
		i.queuedEvents = queued[:0]
		if offset == 0 && pendingCount > 0 {
			i.pendingParams = nil
		}
		i.outEvents.clear()

		var in32, out32 **C.float
		var in64, out64 **C.double
		if double {
			in64 = doublePointerArray(i.inDoublePtrs)
			out64 = doublePointerArray(i.outDoublePtrs)
		} else {
			in32 = floatPointerArray(i.inFloatPtrs)
			out32 = floatPointerArray(i.outFloatPtrs)
		}
		status := C.pwclap_plugin_process(
			i.plugin,
			C.int64_t(i.steadyTime),
			C.uint32_t(n),
			transport,
			uint32Pointer(i.inPorts),
			uint32Pointer(i.outPorts),
			C.uint32_t(len(i.inPorts)),
			C.uint32_t(len(i.outPorts)),
			in32,
			out32,
			in64,
			out64,
			i.inEvents.ptr,
			i.outEvents.ptr,
		)
		result.Status = ProcessStatus(status)
		i.resultEvents = i.outEvents.appendEvents(i.resultEvents, uint32(offset))
		result.Events = i.resultEvents
		i.copyOutputsLocked(outputs, offset, n, double)
		i.steadyTime += int64(n)
		if status == C.int32_t(ProcessError) {
			return result, &Error{Op: "process", Message: "plugin processing failed", Kind: ErrProcessFailed}
		}
		offset += n
		// A sleeping plugin does not want more calls. Stop splitting the
		// block and leave the rest silent instead of calling it again with
		// a status it already declared terminal (CL-03). Tail and
		// ContinueIfNotQuiet callers keep processing: both allow further
		// calls, and treating them as terminal would cut off a tail.
		if ProcessStatus(status) == ProcessSleep {
			zeroOutputRange(outputs, offset, frames, double)
			// The host still advances the timeline for the frames it
			// chose not to process, so steady_time keeps tracking real
			// time across a sleep period (CL-03).
			i.steadyTime += int64(frames - offset)
			break
		}
	}
	sort.SliceStable(result.Events, func(a, b int) bool { return result.Events[a].Time < result.Events[b].Time })
	return result, nil
}

// SetProcessContext supplies the transport passed to every process call. The
// fields are used as-is; the host is responsible for advancing positions
// between blocks. Pass nil to clear it.
func (i *Instance) SetProcessContext(context *ProcessContext) {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if context == nil {
		i.haveContext = false
		i.context = ProcessContext{}
		return
	}
	i.haveContext = true
	i.context = *context
}

// ProcessContext returns the transport supplied to process calls.
func (i *Instance) ProcessContext() (ProcessContext, bool) {
	if i == nil {
		return ProcessContext{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.context, i.haveContext
}

// ClearProcessContext removes the transport from process calls.
func (i *Instance) ClearProcessContext() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.haveContext = false
	i.context = ProcessContext{}
}

// SetTransport is an alias for SetProcessContext.
func (i *Instance) SetTransport(context *ProcessContext) { i.SetProcessContext(context) }

// OnMainThread calls the plugin's on_main_thread callback. It must run on the
// main thread.
func (i *Instance) OnMainThread() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && !i.closed {
		C.pwclap_plugin_on_main_thread(i.plugin)
	}
}

// Requests reports the host requests a plugin made since the last call.
type Requests struct {
	Restart          bool
	Process          bool
	Callback         bool
	ParameterRescan  uint32
	ParameterClear   []ParameterClear
	ParameterFlush   bool
	StateDirty       bool
	LatencyChanged   bool
	TailChanged      bool
	AudioPortsRescan uint32
	NotePortsRescan  uint32
}

// ParameterClear is one clap_host_params.clear request. The C host keeps at
// most 16 entries per drain; excess requests are dropped.
type ParameterClear struct {
	ID    uint32
	Flags uint32
}

// TakeRequests returns and clears the host request flags.
func (i *Instance) TakeRequests() Requests {
	if i == nil {
		return Requests{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.host == nil || i.closed {
		return Requests{}
	}
	requests := Requests{
		Restart:          C.pwclap_host_take_restart(i.host) != 0,
		Process:          C.pwclap_host_take_process(i.host) != 0,
		Callback:         C.pwclap_host_take_callback(i.host) != 0,
		ParameterRescan:  uint32(C.pwclap_host_take_param_rescan(i.host)),
		ParameterFlush:   C.pwclap_host_take_param_flush(i.host) != 0,
		StateDirty:       C.pwclap_host_take_state_dirty(i.host) != 0,
		LatencyChanged:   C.pwclap_host_take_latency_changed(i.host) != 0,
		TailChanged:      C.pwclap_host_take_tail_changed(i.host) != 0,
		AudioPortsRescan: uint32(C.pwclap_host_take_audio_ports_rescan(i.host)),
		NotePortsRescan:  uint32(C.pwclap_host_take_note_ports_rescan(i.host)),
	}
	var clears [16]C.pwclap_param_clear
	count := int(C.pwclap_host_take_param_clear(i.host, &clears[0], C.int(len(clears))))
	for index := 0; index < count; index++ {
		requests.ParameterClear = append(requests.ParameterClear, ParameterClear{
			ID:    uint32(clears[index].id),
			Flags: uint32(clears[index].flags),
		})
	}
	return requests
}

// FireTimers runs the plugin timers that are due. It must run on the main
// thread. The host clamps the period to at least 8 ms and supports 16 timers.
func (i *Instance) FireTimers() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.host == nil || i.closed {
		return
	}
	var ids [16]C.uint32_t
	count := int(C.pwclap_host_take_due_timers(i.host, &ids[0], C.int(len(ids))))
	for index := 0; index < count; index++ {
		C.pwclap_plugin_on_timer(i.plugin, ids[index])
	}
}

// Close deactivates and destroys the plugin, then deinitializes and unloads
// the library. It is safe to call more than once.
func (i *Instance) Close() error {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed {
		return nil
	}
	i.destroyGUILocked()
	i.deactivateLocked()
	i.closed = true
	if i.inEvents != nil {
		i.inEvents.free()
		i.inEvents = nil
	}
	if i.outEvents != nil {
		i.outEvents.free()
		i.outEvents = nil
	}
	if i.plugin != nil {
		C.pwclap_plugin_destroy(i.plugin)
		i.plugin = nil
	}
	if i.host != nil {
		C.pwclap_host_free(i.host)
		i.host = nil
	}
	if i.entry != nil {
		i.entry.release()
		i.entry = nil
	}
	return nil
}

func (i *Instance) refreshInfoLocked() {
	if i.plugin == nil {
		return
	}
	i.audioInputs = i.readAudioPortsLocked(true)
	i.audioOutputs = i.readAudioPortsLocked(false)
	i.noteInputs = i.readNotePortsLocked(true)
	i.noteOutputs = i.readNotePortsLocked(false)
	i.info.Inputs = channelCount(i.audioInputs)
	i.info.Outputs = channelCount(i.audioOutputs)
	i.info.AudioInputs = append([]AudioPort(nil), i.audioInputs...)
	i.info.AudioOutputs = append([]AudioPort(nil), i.audioOutputs...)
	i.info.NoteInputs = append([]NotePort(nil), i.noteInputs...)
	i.info.NoteOutputs = append([]NotePort(nil), i.noteOutputs...)
	i.info.MIDIInputChannels = len(i.noteInputs)
	i.info.MIDIOutputChannels = len(i.noteOutputs)
	i.info.FloatProcessing = true
	i.info.DoubleProcessing = supportsDouble(i.audioInputs) && supportsDouble(i.audioOutputs)
	i.info.LatencySamples = uint32(C.pwclap_plugin_latency(i.plugin))
	i.info.TailSamples = uint32(C.pwclap_plugin_tail(i.plugin))
	i.info.HasGUI = C.pwclap_plugin_has_gui(i.plugin) != 0
	i.info.HasEditor = i.info.HasGUI
	i.inPorts = portChannels(i.audioInputs)
	i.outPorts = portChannels(i.audioOutputs)
}

func (i *Instance) readAudioPortsLocked(input bool) []AudioPort {
	count := int(C.pwclap_plugin_audio_ports_count(i.plugin, C.bool(input)))
	if count <= 0 {
		return nil
	}
	if count > MaxPorts {
		count = MaxPorts
	}
	ports := make([]AudioPort, 0, count)
	for index := 0; index < count; index++ {
		var info C.clap_audio_port_info_t
		if !cBool(C.pwclap_plugin_audio_ports_get(i.plugin, C.uint32_t(index), C.bool(input), &info)) {
			ports = append(ports, AudioPort{})
			continue
		}
		channels := int(info.channel_count)
		if channels < 0 || channels > MaxChannels {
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

func (i *Instance) readNotePortsLocked(input bool) []NotePort {
	count := int(C.pwclap_plugin_note_ports_count(i.plugin, C.bool(input)))
	if count <= 0 {
		return nil
	}
	if count > MaxPorts {
		count = MaxPorts
	}
	ports := make([]NotePort, 0, count)
	for index := 0; index < count; index++ {
		var info C.clap_note_port_info_t
		if !cBool(C.pwclap_plugin_note_ports_get(i.plugin, C.uint32_t(index), C.bool(input), &info)) {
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

// AudioInputs returns the audio input ports.
func (i *Instance) AudioInputs() []AudioPort {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.plugin == nil {
		return nil
	}
	return append([]AudioPort(nil), i.audioInputs...)
}

// AudioOutputs returns the audio output ports.
func (i *Instance) AudioOutputs() []AudioPort {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.plugin == nil {
		return nil
	}
	return append([]AudioPort(nil), i.audioOutputs...)
}

// NoteInputs returns the note input ports.
func (i *Instance) NoteInputs() []NotePort {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.plugin == nil {
		return nil
	}
	return append([]NotePort(nil), i.noteInputs...)
}

// NoteOutputs returns the note output ports.
func (i *Instance) NoteOutputs() []NotePort {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.plugin == nil {
		return nil
	}
	return append([]NotePort(nil), i.noteOutputs...)
}

func supportsDouble(ports []AudioPort) bool {
	for _, port := range ports {
		if !port.Supports64Bit() {
			return false
		}
	}
	return true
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

func uint32Pointer(values []C.uint32_t) *C.uint32_t {
	if len(values) == 0 {
		return nil
	}
	return &values[0]
}

func floatPointerArray(values []unsafe.Pointer) **C.float {
	if len(values) == 0 {
		return nil
	}
	return (**C.float)(unsafe.Pointer(&values[0]))
}

func doublePointerArray(values []unsafe.Pointer) **C.double {
	if len(values) == 0 {
		return nil
	}
	return (**C.double)(unsafe.Pointer(&values[0]))
}

func (i *Instance) allocateBuffersLocked(frames int) error {
	if frames <= 0 {
		frames = 1
	}
	if i.capacity == frames && i.inFloatPtrs != nil {
		return nil
	}
	i.freeBuffersLocked()
	i.inFloatPtrs = make([]unsafe.Pointer, i.info.Inputs)
	i.outFloatPtrs = make([]unsafe.Pointer, i.info.Outputs)
	i.inDoublePtrs = make([]unsafe.Pointer, i.info.Inputs)
	i.outDoublePtrs = make([]unsafe.Pointer, i.info.Outputs)
	if i.info.Inputs > 0 {
		i.inFloat = allocateChannelBlock(frames, i.info.Inputs, 4)
		i.inDouble = allocateChannelBlock(frames, i.info.Inputs, 8)
		if i.inFloat == nil || i.inDouble == nil {
			i.freeBuffersLocked()
			return &Error{Op: "activate", Message: "cannot allocate input audio buffers"}
		}
		fillChannelPointers(i.inFloatPtrs, i.inFloat, frames, 4)
		fillChannelPointers(i.inDoublePtrs, i.inDouble, frames, 8)
	}
	if i.info.Outputs > 0 {
		i.outFloat = allocateChannelBlock(frames, i.info.Outputs, 4)
		i.outDouble = allocateChannelBlock(frames, i.info.Outputs, 8)
		if i.outFloat == nil || i.outDouble == nil {
			i.freeBuffersLocked()
			return &Error{Op: "activate", Message: "cannot allocate output audio buffers"}
		}
		fillChannelPointers(i.outFloatPtrs, i.outFloat, frames, 4)
		fillChannelPointers(i.outDoublePtrs, i.outDouble, frames, 8)
	}
	i.capacity = frames
	return nil
}

func allocateChannelBlock(frames, channels, sampleSize int) unsafe.Pointer {
	if frames <= 0 || channels <= 0 {
		return nil
	}
	size := uint64(frames) * uint64(channels) * uint64(sampleSize)
	if size == 0 || size > uint64(^uintptr(0)) {
		return nil
	}
	return C.malloc(C.size_t(size))
}

func fillChannelPointers(pointers []unsafe.Pointer, base unsafe.Pointer, frames, sampleSize int) {
	if base == nil {
		return
	}
	stride := uintptr(frames * sampleSize)
	for index := range pointers {
		pointers[index] = unsafe.Pointer(uintptr(base) + uintptr(index)*stride)
	}
}

func (i *Instance) freeBuffersLocked() {
	if i.inFloat != nil {
		C.free(i.inFloat)
		i.inFloat = nil
	}
	if i.outFloat != nil {
		C.free(i.outFloat)
		i.outFloat = nil
	}
	if i.inDouble != nil {
		C.free(i.inDouble)
		i.inDouble = nil
	}
	if i.outDouble != nil {
		C.free(i.outDouble)
		i.outDouble = nil
	}
	i.inFloatPtrs = nil
	i.outFloatPtrs = nil
	i.inDoublePtrs = nil
	i.outDoublePtrs = nil
	i.capacity = 0
}

func (i *Instance) copyInputsLocked(inputs channelSet, offset, frames int, double bool) {
	if double {
		for channel := 0; channel < i.info.Inputs; channel++ {
			src := inputs.f64[channel][offset : offset+frames]
			if len(src) == 0 {
				continue
			}
			C.memcpy(i.inDoublePtrs[channel], unsafe.Pointer(&src[0]), C.size_t(frames)*C.size_t(unsafe.Sizeof(C.double(0))))
		}
		return
	}
	for channel := 0; channel < i.info.Inputs; channel++ {
		src := inputs.f32[channel][offset : offset+frames]
		if len(src) == 0 {
			continue
		}
		C.memcpy(i.inFloatPtrs[channel], unsafe.Pointer(&src[0]), C.size_t(frames)*C.size_t(unsafe.Sizeof(C.float(0))))
	}
}

func (i *Instance) clearOutputsLocked(frames int, double bool) {
	if double {
		for channel := 0; channel < i.info.Outputs; channel++ {
			C.memset(i.outDoublePtrs[channel], 0, C.size_t(frames)*C.size_t(unsafe.Sizeof(C.double(0))))
		}
		return
	}
	for channel := 0; channel < i.info.Outputs; channel++ {
		C.memset(i.outFloatPtrs[channel], 0, C.size_t(frames)*C.size_t(unsafe.Sizeof(C.float(0))))
	}
}

// zeroOutputRange writes silence to the caller's output channels for the
// frames a sleeping plugin did not process.
func zeroOutputRange(outputs channelSet, start, end int, double bool) {
	if start >= end {
		return
	}
	if double {
		for channel := 0; channel < outputs.len(); channel++ {
			dst := outputs.f64[channel]
			if start >= len(dst) {
				continue
			}
			limit := end
			if limit > len(dst) {
				limit = len(dst)
			}
			clear(dst[start:limit])
		}
		return
	}
	for channel := 0; channel < outputs.len(); channel++ {
		dst := outputs.f32[channel]
		if start >= len(dst) {
			continue
		}
		limit := end
		if limit > len(dst) {
			limit = len(dst)
		}
		clear(dst[start:limit])
	}
}

func (i *Instance) copyOutputsLocked(outputs channelSet, offset, frames int, double bool) {
	if double {
		for channel := 0; channel < i.info.Outputs; channel++ {
			dst := outputs.f64[channel][offset : offset+frames]
			if len(dst) == 0 {
				continue
			}
			C.memcpy(unsafe.Pointer(&dst[0]), i.outDoublePtrs[channel], C.size_t(frames)*C.size_t(unsafe.Sizeof(C.double(0))))
		}
		return
	}
	for channel := 0; channel < i.info.Outputs; channel++ {
		dst := outputs.f32[channel][offset : offset+frames]
		if len(dst) == 0 {
			continue
		}
		C.memcpy(unsafe.Pointer(&dst[0]), i.outFloatPtrs[channel], C.size_t(frames)*C.size_t(unsafe.Sizeof(C.float(0))))
	}
}
