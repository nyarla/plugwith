package vst3

import (
	"sync"

	core "github.com/nyarla/plugwith/lib/vst3"
)

// OpenOptions controls how a VST3 plugin instance is opened.
type OpenOptions struct {
	// PluginID selects one audio module class inside a module that exposes
	// more than one. It is the 32 hexadecimal digit UniqueID reported by
	// Probe, and the comparison is case insensitive.
	PluginID string
	// Debug enables the shim's progress logging. The C++ side writes its
	// lines to stderr; this callback also receives the high-level operations
	// performed by lib/vst3.
	Debug func(string)
	// KeepModuleLoaded leaves the shared module mapped after Close. This is
	// useful for hosts that run until the process exits and for plugins that
	// crash while their module is being unloaded.
	KeepModuleLoaded bool
	// KeepLoaded is the format-independent alias for KeepModuleLoaded. It is
	// the common lifecycle option shared with VST2 and CLAP (X-22).
	KeepLoaded bool
}

func (o OpenOptions) keepLoaded() bool {
	return o.KeepModuleLoaded || o.KeepLoaded
}

// Instance is an open VST3 audio module class. It owns the lib/vst3 instance
// and caches the information collected when it was opened.
//
// The mutex serializes calls into lib/vst3 and makes Close safe against a
// concurrent method call, but it does not make a plugin that requires a
// particular thread safe. Creation, activation, processing and editor calls
// must still follow the plugin's threading rules.
type Instance struct {
	// Info is the information collected while the instance was opened. It
	// intentionally has no parameter or program list: use Parameter for
	// controller parameters, and ProgramLists / ProgramNames for programs.
	Info Info

	mu   sync.Mutex
	core *core.Instance
}

// MIDIEvent is a raw MIDI 1.0 message at a sample offset within a block.
// Data is copied. It is an alias of lib/vst3.MIDIEvent so callers can pass
// values between the two packages without conversion.
type MIDIEvent = core.MIDIEvent

// Open loads the VST3 module at path and opens the selected audio module
// class. The class is selected by opts.PluginID; when the module exposes only
// one audio module class, an empty PluginID selects it. Info contains the
// class and bus information needed for processing. Parameter and program
// lists are not collected eagerly: use Parameter, ProgramLists and
// ProgramNames on the opened instance, or Probe when a complete snapshot is
// needed.
func Open(path string, opts OpenOptions) (*Instance, error) {
	module, err := core.Open(path, core.Options{
		Debug:            opts.Debug,
		KeepModuleLoaded: opts.keepLoaded(),
	})
	if err != nil {
		return nil, err
	}
	instance, err := module.Open(opts.PluginID, core.OpenOptions{
		Debug:            opts.Debug,
		KeepModuleLoaded: opts.keepLoaded(),
	})
	// The lib/vst3 instance owns its own reference to the shared module,
	// so the module handle can be released as soon as the instance exists.
	_ = module.Close()
	if err != nil {
		return nil, err
	}
	info := infoFromCore(instance.Info())
	// HasEditor means "an X11 editor view can be created", not merely "an
	// edit controller exists" (V3-01). Probe once on the main thread and
	// cache the result; CreateView clears it if the actual creation fails.
	info.HasEditor = instance.HasEditorView()
	return &Instance{
		Info: info,
		core: instance,
	}, nil
}

// Close deactivates and destroys the instance. It is safe to call more than
// once.
func (i *Instance) Close() error {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil
	}
	err := i.core.Close()
	i.core = nil
	return err
}

// SupportsFloat reports whether the plugin can process 32-bit samples.
func (i *Instance) SupportsFloat() bool {
	return i != nil && i.Info.FloatProcessing
}

// SupportsDouble reports whether the plugin can process 64-bit samples.
func (i *Instance) SupportsDouble() bool {
	return i != nil && i.Info.DoubleProcessing
}

// AudioInputs returns the number of audio input channels over all buses.
func (i *Instance) AudioInputs() int {
	if i == nil {
		return 0
	}
	return i.Info.Inputs
}

// AudioOutputs returns the number of audio output channels over all buses.
func (i *Instance) AudioOutputs() int {
	if i == nil {
		return 0
	}
	return i.Info.Outputs
}

// HasMIDIInput reports whether the component has an event input bus.
func (i *Instance) HasMIDIInput() bool {
	return i != nil && i.Info.MIDIInputChannels > 0
}

// HasMIDIOutput reports whether the component has an event output bus.
func (i *Instance) HasMIDIOutput() bool {
	return i != nil && i.Info.MIDIOutputChannels > 0
}

// IsActive reports whether the instance is currently processing.
func (i *Instance) IsActive() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.core != nil && i.core.IsActive()
}

// Activate prepares the plugin for processing. maxFrames is the largest
// block the caller will pass to ProcessFloat or ProcessDouble. When double is
// true the plugin is set up for 64-bit samples.
//
// An instance can be activated again with a different sample rate, block size
// or precision without an explicit Deactivate; lib/vst3 tears down the
// previous setup first. A failed activation leaves the instance inactive.
func (i *Instance) Activate(sampleRate float64, maxFrames int, double bool) error {
	if i == nil {
		return closedError("activate")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("activate")
	}
	format := core.SampleFloat32
	if double {
		format = core.SampleFloat64
	}
	return i.core.Activate(sampleRate, maxFrames, format)
}

// Deactivate stops processing. The instance can be activated again with a
// different sample rate, block size or precision.
func (i *Instance) Deactivate() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core != nil {
		i.core.Deactivate()
	}
}

// ProcessFloat processes one float32 block. inputs and outputs are flat
// channel lists in VST3 bus order; every channel must contain at least frames
// samples. The returned events belong to this block.
func (i *Instance) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if i == nil {
		return nil, closedError("process")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil, closedError("process")
	}
	return i.core.ProcessFloat(frames, inputs, outputs, events)
}

// ProcessDouble is ProcessFloat for 64-bit sample buffers.
func (i *Instance) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if i == nil {
		return nil, closedError("process")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil, closedError("process")
	}
	return i.core.ProcessDouble(frames, inputs, outputs, events)
}

// TakeRestartFlags returns and clears the flags the plugin passed to
// IComponentHandler::restartComponent.
func (i *Instance) TakeRestartFlags() int32 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0
	}
	return i.core.TakeRestartFlags()
}

// RefreshInfo re-reads the bus layout, latency and tail after an IO or full
// component restart, and replaces Info with the new snapshot. The caller must
// not be processing while this runs; deactivate the instance first.
func (i *Instance) RefreshInfo() Info {
	if i == nil {
		return Info{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return Info{}
	}
	info := infoFromCore(i.core.RefreshInfo())
	info.HasEditor = i.core.HasEditorView()
	if info.Path == "" && info.PluginName == "" {
		// lib/vst3 returns the zero Info for a closed instance.
		return Info{}
	}
	i.Info = info
	return info
}

// RefreshLatencyTail re-reads getLatencySamples and getTailSamples without a
// deactivate / activate cycle and updates Info.
func (i *Instance) RefreshLatencyTail() (latency, tail uint32) {
	if i == nil {
		return 0, 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0, 0
	}
	latency, tail = i.core.RefreshLatencyTail()
	i.Info.LatencySamples = uint32Pointer(latency)
	i.Info.TailSamples = uint32Pointer(tail)
	return latency, tail
}

// RefreshMidiMapping re-queries the controller's IMidiMapping interface after
// a kMidiCCAssignmentChanged restart request.
func (i *Instance) RefreshMidiMapping() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return
	}
	i.core.RefreshMidiMapping()
}

// closedError reports a call on a nil or already closed Instance. It uses the
// lib/vst3 error type so callers can test it with errors.Is(err,
// libvst3.ErrClosed) after importing github.com/nyarla/plugwith/lib/vst3.
func closedError(op string) error {
	return &core.Error{Op: op, Message: "closed", Kind: core.ErrClosed}
}
