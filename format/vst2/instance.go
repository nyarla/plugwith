package vst2

import (
	"fmt"
	"path/filepath"
	"sync"

	"github.com/nyarla/plugwith/lib/vst2"
)

// Format is the name of the VST2 plugin format.
const Format = "VST2"

// Instance is a loaded VST2 plugin. Unlike Probe, which closes the plugin
// before returning, an Instance keeps the plugin loaded and started so that
// the caller can process audio with it.
//
// An Instance must be closed when it is no longer needed.
type Instance struct {
	// Info is the information collected while the plugin was opened.
	Info *Info

	vst    *vst2.VST
	plugin *vst2.Plugin
	host   *Host

	closeOnce sync.Once
	closeErr  error
}

// Open loads and instantiates the plugin at path. The plugin is started and
// configured with the sample rate and buffer size from opts; it is not put in
// the running state with Resume. Callers that process audio must call Resume
// after their processing setup is complete and Suspend (or Close) when it is
// no longer running.
func Open(path string, opts Options) (*Instance, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := Preflight(abs); err != nil {
		return nil, err
	}
	opts = opts.withDefaults()

	vst, err := vst2.OpenWithOptions(abs, vst2.OpenOptions{KeepLoaded: opts.KeepLoaded})
	if err != nil {
		return nil, err
	}

	h := &Host{
		SampleRate:   opts.SampleRate,
		BufferSize:   opts.BufferSize,
		ProcessLevel: vst2.ProcessLevelUser,
	}
	if opts.Debug != nil {
		h.Debug = func(op vst2.HostOpcode, index int32, value int64, opt float32) {
			opts.Debug(fmt.Sprintf("host callback: %s (index=%d value=%d)", op, index, value))
		}
	}
	if opts.ConfigureHost != nil {
		opts.ConfigureHost(h)
	}

	plugin := vst.Plugin(h.Callback())
	if plugin == nil {
		_ = vst.Close()
		return nil, fmt.Errorf("failed to instantiate plugin %s", abs)
	}

	inst := &Instance{
		vst:    vst,
		plugin: plugin,
		host:   h,
	}
	inst.Info, err = inst.inspect(abs, opts)
	if err != nil {
		_ = inst.Close()
		return nil, err
	}
	return inst, nil
}

// Plugin returns the underlying VST2 plugin. It can be used to dispatch
// opcodes and to process audio. It is nil after Close.
func (i *Instance) Plugin() *vst2.Plugin { return i.plugin }

// Host returns the host implementation used for this plugin. Fields such as
// SendEvents, ReceiveEvents and ProcessEvents may be updated before the plugin
// is resumed.
func (i *Instance) Host() *Host { return i.host }

// Close stops the plugin and releases the library. The library is unloaded
// unless the instance was opened with KeepLoaded. It is safe to call more than
// once.
func (i *Instance) Close() error {
	i.closeOnce.Do(func() {
		if i.plugin != nil {
			i.plugin.Suspend()
			i.plugin.Close()
			i.plugin = nil
		}
		if i.vst != nil {
			i.closeErr = i.vst.Close()
			i.vst = nil
		}
	})
	return i.closeErr
}

func (i *Instance) inspect(abs string, opts Options) (*Info, error) {
	plugin := i.plugin
	plugin.Start()
	plugin.SetSampleRate(opts.SampleRate)
	plugin.SetBufferSize(opts.BufferSize)

	in := &inspector{plugin: plugin, debug: opts.Debug}
	info := &Info{
		Path:             abs,
		FileName:         filepath.Base(abs),
		PluginName:       in.dispatchString(vst2.PlugGetPluginName, maxPluginNameLen),
		ProductName:      in.dispatchString(vst2.PlugGetProductString, maxProductStrLen),
		Vendor:           in.dispatchString(vst2.PlugGetVendorString, maxVendorStrLen),
		VendorVersion:    int32(in.dispatch(vst2.PlugGetVendorVersion, 0, 0, nil, 0)),
		VSTVersion:       int32(in.dispatch(vst2.PlugGetVstVersion, 0, 0, nil, 0)),
		Category:         vst2.PluginCategory(in.dispatch(vst2.PlugGetPlugCategory, 0, 0, nil, 0)),
		NumParams:        plugin.NumParams(),
		NumPrograms:      plugin.NumPrograms(),
		Flags:            plugin.Flags(),
		HasEditor:        plugin.Flags()&vst2.PluginHasEditor != 0,
		FloatProcessing:  plugin.CanProcessFloat32(),
		DoubleProcessing: plugin.CanProcessFloat64(),
	}
	info.CategoryName = CategoryName(info.Category)
	info.Kind = kindOf(info.Category, info.Flags)
	info.FlagNames = FlagNames(info.Flags)

	// lib/vst2 owns the AEffect mirror and validates it against the C
	// layout at startup. EffectHeader returns a safe copy, so the host no
	// longer needs its own unsafe struct or pointer into plugin memory.
	if hdr, ok := plugin.EffectHeader(); ok {
		info.HeaderAvailable = true
		info.Inputs = int(hdr.NumInputs)
		info.Outputs = int(hdr.NumOutputs)
		info.UniqueID = uniqueIDString(hdr.UniqueID)
		info.UniqueIDValue = hdr.UniqueID
		info.Version = hdr.Version
		latencySamples := normalizeLatencySamples(int(hdr.InitialDelay))
		info.LatencySamples = &latencySamples
	}

	// effGetTailSize is a dispatch query, not an AEffect field, so it can be
	// answered even when the platform layout does not expose the header. Keep
	// it outside the EffectHeader block for that reason.
	tailSamples := normalizeTailSamples(plugin.TailSize())
	info.TailSamples = &tailSamples

	info.MIDIInputChannels = midiChannelCount(int64(in.dispatch(vst2.PlugGetNumMidiInputChannels, 0, 0, nil, 0)))
	info.MIDIOutputChannels = midiChannelCount(int64(in.dispatch(vst2.PlugGetNumMidiOutputChannels, 0, 0, nil, 0)))
	info.Parameters = in.collectParameters(info.NumParams)
	info.Programs = in.collectPrograms(info.NumPrograms)
	info.CurrentProgram = plugin.CurrentProgramName()
	info.Capabilities = in.collectCapabilities()

	return info, nil
}

// midiChannelCount sanitizes the answer to the MIDI channel count opcodes.
// VST2 defines the result as the number of used MIDI channels (0 when the
// opcode is unsupported), and some plugins return garbage instead.
func midiChannelCount(n int64) int {
	if n < 0 || n > 16 {
		return 0
	}
	return int(n)
}
