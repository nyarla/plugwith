package clap

import (
	"errors"
	"fmt"
	"path/filepath"
	goruntime "runtime"

	core "github.com/nyarla/plugwith/lib/clap"
)

const (
	defaultOpenSampleRate = 44100
	defaultMinFrames      = 1
	defaultMaxFrames      = 8192
)

// MIDIEvent is a raw MIDI message placed at a sample offset inside a process
// block. Data is copied by the conversion to lib/clap events.
type MIDIEvent struct {
	Frame uint32
	Data  []byte
}

// OpenOptions controls how a CLAP plugin instance is created.
type OpenOptions struct {
	// PluginID selects the plugin inside a bundled .clap library. When it is
	// empty, PluginIndex is used.
	PluginID string
	// PluginIndex selects the plugin when PluginID is empty. It indexes the
	// usable descriptors collected by lib/clap; a descriptor that is missing
	// its mandatory id or name is skipped and does not occupy an index. It
	// defaults to 0.
	PluginIndex int
	// RequirePluginID rejects an empty PluginID when the module exposes more
	// than one usable plugin. Single-plugin modules still open without an ID.
	// Hosts that must disambiguate bundles, such as pwnet-plugin-host, set it.
	RequirePluginID bool
	// SampleRate is the default used by Activate when its sample rate is
	// zero or invalid. It defaults to 44100. An explicit Activate argument
	// always wins (CL-02).
	SampleRate float64
	// MinFrames and MaxFrames are the defaults used by Activate when its
	// frame arguments are zero. MaxFrames defaults to 8192. An explicit
	// Activate argument always wins (CL-02).
	MinFrames uint32
	MaxFrames uint32
	// Debug, when not nil, receives a line for every lifecycle call.
	Debug func(string)
	// KeepModuleLoaded leaves the shared library mapped and initialized after
	// Close. This is the CLAP counterpart of the VST3 option with the same
	// name (CL-16). It is intended for hosts that run until process exit and
	// for plugins that crash while their helper threads are still running.
	KeepModuleLoaded bool
	// KeepLoaded is the format-independent alias for KeepModuleLoaded. Either
	// field enables the same policy; KeepLoaded is the common name shared by
	// VST2, VST3 and CLAP (X-22).
	KeepLoaded bool
}

func (o OpenOptions) keepLoaded() bool {
	return o.KeepLoaded || o.KeepModuleLoaded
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

// Instance is a loaded and initialized CLAP plugin. It owns a lib/clap
// instance, which keeps the library loaded until Close is called. When the
// instance was opened with KeepModuleLoaded or KeepLoaded, the library stays
// mapped and initialized after Close.
//
// The CLAP specification requires the plugin to be created, activated and
// destroyed on the main thread. Callers must make sure Open, Activate,
// Deactivate, OnMainThread and Close run on the same OS thread (for example
// by calling runtime.LockOSThread first). Process runs on the audio thread.
type Instance struct {
	// Info is the descriptor information of the selected plugin. It also
	// contains the audio/note port counts and the parameter count, which are
	// known after Open.
	Info *Info

	core *core.Instance
	// noteInput selects how raw MIDI is delivered to the plugin. When no
	// note input advertises CLAP_NOTE_DIALECT_MIDI, note on/off messages are
	// converted to clap_event_note for the first port that accepts the CLAP
	// dialect (CL-03).
	noteInput noteInputMode
}

// Open loads the CLAP library at path and creates one of its plugins. The
// plugin is initialized but not activated yet.
func Open(path string, opts OpenOptions) (*Instance, error) {
	opts = opts.withDefaults()

	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	module, err := core.Open(abs, core.Options{Debug: opts.Debug})
	if err != nil {
		return nil, err
	}
	defer module.Close()

	// KeepModuleLoaded is passed only to the instance, not to the module
	// handle, so a failed instance creation releases the library instead of
	// leaving it initialized. A successful instance makes the policy sticky.
	coreOpts := core.OpenOptions{
		SampleRate:       opts.SampleRate,
		MinFrames:        opts.MinFrames,
		MaxFrames:        opts.MaxFrames,
		Debug:            opts.Debug,
		KeepModuleLoaded: opts.keepLoaded(),
	}
	var opened *core.Instance
	if opts.PluginID != "" {
		opened, err = module.Open(opts.PluginID, coreOpts)
	} else if opts.RequirePluginID && module.PluginCount() > 1 {
		return nil, &core.Error{
			Path:    abs,
			Op:      "select plugin",
			Message: fmt.Sprintf("library exposes %d plugins; pass a plugin ID", module.PluginCount()),
			Kind:    core.ErrMultiplePlugins,
		}
	} else {
		opened, err = module.OpenIndex(opts.PluginIndex, coreOpts)
	}
	if err != nil {
		return nil, err
	}

	info := infoFromInstance(opened.Info(), opened.ParameterCount())
	info.HasGUI, info.HasEditor = editorCapabilities(opened)
	return &Instance{
		Info:      &info,
		core:      opened,
		noteInput: chooseNoteInputMode(opened.NoteInputs()),
	}, nil
}

// Close deactivates and destroys the plugin and releases the library. The
// library is unloaded unless the instance was opened with KeepModuleLoaded or
// KeepLoaded. It must run on the main thread. It is safe to call more than once
// and on a nil receiver.
func (i *Instance) Close() error {
	if i == nil || i.core == nil {
		return nil
	}
	return i.core.Close()
}

// AudioInputs returns the audio input ports of the plugin.
func (i *Instance) AudioInputs() []AudioPort {
	if i == nil || i.core == nil {
		return nil
	}
	return i.core.AudioInputs()
}

// AudioOutputs returns the audio output ports of the plugin.
func (i *Instance) AudioOutputs() []AudioPort {
	if i == nil || i.core == nil {
		return nil
	}
	return i.core.AudioOutputs()
}

// NoteInputs returns the note input ports of the plugin.
func (i *Instance) NoteInputs() []NotePort {
	if i == nil || i.core == nil {
		return nil
	}
	return i.core.NoteInputs()
}

// NoteOutputs returns the note output ports of the plugin.
func (i *Instance) NoteOutputs() []NotePort {
	if i == nil || i.core == nil {
		return nil
	}
	return i.core.NoteOutputs()
}

// SampleRate returns the sample rate passed to Activate.
func (i *Instance) SampleRate() float64 {
	if i == nil || i.core == nil {
		return 0
	}
	return i.core.SampleRate()
}

// Activate prepares the plugin for processing with the given sample rate and
// block size range. It must run on the main thread.
func (i *Instance) Activate(sampleRate float64, minFrames, maxFrames uint32) error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.Activate(sampleRate, minFrames, maxFrames)
}

// Deactivate stops processing and deactivates the plugin. It must run on the
// main thread.
func (i *Instance) Deactivate() {
	if i == nil || i.core == nil {
		return
	}
	i.core.Deactivate()
}

// IsProcessing reports whether start_processing has been called and
// stop_processing has not.
func (i *Instance) IsProcessing() bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.IsProcessing()
}

// StartProcessing tells the plugin that processing is about to begin. The
// CLAP specification requires this on the audio thread; Process also calls it
// automatically on the first process cycle.
func (i *Instance) StartProcessing() error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.StartProcessing()
}

// StopProcessing tells the plugin that processing has stopped. The CLAP
// specification requires this on the audio thread.
func (i *Instance) StopProcessing() {
	if i == nil || i.core == nil {
		return
	}
	i.core.StopProcessing()
}

// Reset clears the plugin processing state.
func (i *Instance) Reset() {
	if i == nil || i.core == nil {
		return
	}
	i.core.Reset()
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

// DoubleFrame is one JACK process cycle with 64-bit audio. It mirrors
// ProcessFrame and is used by ProcessDouble.
type DoubleFrame struct {
	// Frames is the number of samples in this cycle.
	Frames int
	// Inputs holds one float64 slice per input channel, in audio port order.
	Inputs [][]float64
	// Outputs holds one float64 slice per output channel, in audio port
	// order. The slices are overwritten.
	Outputs [][]float64
	// Events are the input MIDI events for this cycle.
	Events []MIDIEvent
}

// ParameterChange is one output parameter change emitted during a process
// call. ID is the clap.id of the parameter; Frame is the sample offset inside
// the processed block; Value is the plain value in the parameter's [Min, Max]
// range.
type ParameterChange struct {
	ID    uint32
	Frame uint32
	Value float64
}

// ProcessResult reports what the plugin produced for a process cycle.
type ProcessResult struct {
	// Status is the clap_process_status of the last processed block.
	Status int32
	// Events are the MIDI events the plugin emitted. Events that have no
	// MIDI encoding are omitted.
	Events []MIDIEvent
	// ParameterChanges are the output parameter values the plugin emitted.
	// Note expressions, gesture events and transport events are not included.
	ParameterChanges []ParameterChange
}

// Process runs the plugin for one process cycle with 32-bit audio. Blocks
// larger than the activated maximum frame count are split into several plugin
// calls. Raw MIDI note on/off events are converted to clap_event_note when the
// plugin's note input ports only accept the CLAP dialect; other MIDI messages
// (including SysEx) are dropped in that mode (CL-03). Use ProcessDouble for
// 64-bit audio.
func (i *Instance) Process(frame ProcessFrame) (ProcessResult, error) {
	if i == nil || i.core == nil {
		return ProcessResult{}, errors.New("clap plugin is closed")
	}
	result, err := i.core.ProcessFloat(frame.Frames, frame.Inputs, frame.Outputs, i.coreEvents(frame.Events))
	converted := ProcessResult{
		Status:           int32(result.Status),
		Events:           midiEventsFromCore(result.Events),
		ParameterChanges: parameterChangesFromCore(result.Events),
	}
	return converted, err
}

// ProcessDouble runs the plugin for one process cycle with 64-bit audio.
// Blocks larger than the activated maximum frame count are split into several
// plugin calls. The plugin must advertise 64-bit support on every audio port;
// use SupportsDouble to check that before calling it (CL-14). Note dialect
// conversion is the same as in Process (CL-03).
func (i *Instance) ProcessDouble(frame DoubleFrame) (ProcessResult, error) {
	if i == nil || i.core == nil {
		return ProcessResult{}, errors.New("clap plugin is closed")
	}
	result, err := i.core.ProcessDouble(frame.Frames, frame.Inputs, frame.Outputs, i.coreEvents(frame.Events))
	converted := ProcessResult{
		Status:           int32(result.Status),
		Events:           midiEventsFromCore(result.Events),
		ParameterChanges: parameterChangesFromCore(result.Events),
	}
	return converted, err
}

// SupportsDouble reports whether every audio port allows 64-bit samples. A
// plugin without audio ports returns true because there is nothing to format.
// The value is fixed when the instance is opened; call RefreshInfo after a
// port-rescan restart to read it again.
func (i *Instance) SupportsDouble() bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.SupportsDouble()
}

// OnMainThread calls the plugin's on_main_thread callback. It must run on the
// main thread.
func (i *Instance) OnMainThread() {
	if i == nil || i.core == nil {
		return
	}
	i.core.OnMainThread()
}

// TakeRequests returns and clears the host request flags.
func (i *Instance) TakeRequests() Requests {
	if i == nil || i.core == nil {
		return Requests{}
	}
	requests := i.core.TakeRequests()
	out := Requests{
		Restart:          requests.Restart,
		Process:          requests.Process,
		Callback:         requests.Callback,
		ParameterRescan:  requests.ParameterRescan,
		ParameterFlush:   requests.ParameterFlush,
		StateDirty:       requests.StateDirty,
		LatencyChanged:   requests.LatencyChanged,
		TailChanged:      requests.TailChanged,
		AudioPortsRescan: requests.AudioPortsRescan,
		NotePortsRescan:  requests.NotePortsRescan,
	}
	if len(requests.ParameterClear) > 0 {
		out.ParameterClear = append([]core.ParameterClear(nil), requests.ParameterClear...)
	}
	return out
}

// RefreshInfo re-reads ports, latency, tail and editor availability after a
// plugin restart, and replaces Info with the new snapshot. It is a no-op
// while the instance is active; deactivate first and call RefreshInfo before
// reactivating.
func (i *Instance) RefreshInfo() Info {
	if i == nil || i.core == nil {
		return Info{}
	}
	info := i.core.RefreshInfo()
	if info.Format == "" {
		// lib/clap returns the zero Info for a closed instance.
		return Info{}
	}
	converted := infoFromInstance(info, i.core.ParameterCount())
	converted.HasGUI, converted.HasEditor = editorCapabilities(i.core)
	i.Info = &converted
	// A note-port rescan can change which dialects the inputs accept.
	i.noteInput = chooseNoteInputMode(i.core.NoteInputs())
	return converted
}

// RefreshLatencyTail re-reads clap.latency and clap.tail while the plugin is
// active and updates Info. It is used to answer the latency_changed /
// tail_changed host requests without deactivating the plugin.
func (i *Instance) RefreshLatencyTail() (latency, tail uint32) {
	if i == nil || i.core == nil || i.Info == nil {
		return 0, 0
	}
	latency, tail = i.core.RefreshLatencyTail()
	i.Info.LatencySamples = uint32Pointer(latency)
	i.Info.TailSamples = uint32Pointer(tail)
	return latency, tail
}

// FlushParameters delivers queued parameter changes through
// clap_plugin_params.flush without processing audio. CLAP requires this on
// the main thread while the plugin is inactive, or on the audio thread while
// it is active. The returned changes are the parameter values the plugin
// emitted from the flush.
func (i *Instance) FlushParameters() ([]ParameterChange, error) {
	if i == nil || i.core == nil {
		return nil, errors.New("clap plugin is closed")
	}
	events, err := i.core.FlushParameters(nil)
	if err != nil {
		return nil, err
	}
	return parameterChangesFromCore(events), nil
}

// QueueParameter asks the plugin to apply a plain parameter value in the next
// process call. CLAP delivers host automation through process events, so that
// set_value from the main thread is not available in clap.params. The value
// is clamped to the parameter range and stepped parameters are rounded; an
// unknown or read-only parameter is ignored.
func (i *Instance) QueueParameter(id uint32, value float64) {
	if i == nil || i.core == nil {
		return
	}
	i.core.SetParameterValue(id, value)
}

// QueueParameterValue queues a plain parameter value for the next process
// call without consulting the plugin's clap.params callbacks. The caller must
// use the cached descriptor to validate the ID and convert the value. It is
// the audio-thread safe counterpart of QueueParameter.
func (i *Instance) QueueParameterValue(id uint32, value float64) {
	if i == nil || i.core == nil {
		return
	}
	i.core.QueueParameterValue(id, value)
}

// ClearQueuedParameterValue removes audio-queued values for one parameter.
func (i *Instance) ClearQueuedParameterValue(id uint32) {
	if i == nil || i.core == nil {
		return
	}
	i.core.ClearQueuedParameterValue(id)
}

// EnterAudioThread marks the calling OS thread as the plugin's audio thread
// until the returned function is called. It is used by the JACK process
// callback so that start_processing, stop_processing and process all see the
// same thread through clap.thread-check.
func (i *Instance) EnterAudioThread() func() {
	if i == nil || i.core == nil {
		return func() {}
	}
	return i.core.EnterAudioThread()
}

// RunOnAudioThread runs fn on a dedicated OS thread that clap.thread-check
// reports as the audio thread. A host whose own audio thread has already
// stopped calling Process still has to deliver stop_processing for the CLAP
// audio-thread protocol; this helper gives the plugin an audio-thread call
// instead of skipping it or making it from the main thread.
func RunOnAudioThread(fn func()) {
	if fn == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		goruntime.LockOSThread()
		defer goruntime.UnlockOSThread()
		leave := core.EnterAudioThread()
		defer leave()
		fn()
	}()
	<-done
}

// FireTimers runs the plugin timers that are due. It must be called from the
// plugin's main thread. On Linux, clap-juce-extensions dispatches JUCE's
// message queue from on_timer, and DPF/DGL drives its GUI idle loop the same
// way, so skipping this leaves their windows black and unresponsive.
func (i *Instance) FireTimers() {
	if i == nil || i.core == nil {
		return
	}
	i.core.FireTimers()
}
