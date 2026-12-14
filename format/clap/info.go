package clap

import (
	"errors"
	"runtime"

	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/clap"
)

// Options controls how a CLAP plugin is probed.
type Options struct {
	// Debug, when not nil, receives a line for every CLAP call that is made
	// while probing. It is meant for troubleshooting misbehaving plugins.
	Debug func(string)
	// KeepModuleLoaded leaves the shared library mapped and initialized after
	// the probe. It is the CLAP counterpart of the VST3 option with the same
	// name (CL-16).
	KeepModuleLoaded bool
	// KeepLoaded is the format-independent alias for KeepModuleLoaded. Either
	// field enables the same policy; KeepLoaded is the common name used by
	// VST2, VST3 and CLAP (X-22).
	KeepLoaded bool
}

func (o Options) keepLoaded() bool {
	return o.KeepLoaded || o.KeepModuleLoaded
}

// Details holds the information that is specific to CLAP.
type Details struct {
	// ID is the descriptor id, for example "com.u-he.diva".
	ID string `json:"id"`
	// Description is the free form plugin description.
	Description string `json:"description,omitempty"`
	// URL is the plugin product page.
	URL string `json:"url,omitempty"`
	// ManualURL is the URL of the user manual.
	ManualURL string `json:"manualURL,omitempty"`
	// SupportURL is the URL of the plugin support page.
	SupportURL string `json:"supportURL,omitempty"`
	// Features are the descriptor feature keywords, for example
	// "instrument" or "audio-effect".
	Features []string `json:"features,omitempty"`
	// CLAPVersion is the CLAP version the plugin was built against.
	CLAPVersion string `json:"clapVersion"`
}

// Info is the information a CLAP plugin exposes to its host.
//
// A single .clap library may contain more than one plugin, so Probe returns
// one Info per plugin rather than one Info per file.
type Info struct {
	Path     string `json:"path"`
	FileName string `json:"fileName"`
	Format   string `json:"format"`

	PluginName  string    `json:"pluginName"`
	ProductName string    `json:"productName"`
	Vendor      string    `json:"vendor"`
	Version     string    `json:"version"`
	Kind        host.Kind `json:"kind"`

	// The fields below are only known after the plugin is opened with
	// Open; Probe leaves them nil. A nil pointer means the host does not
	// know the value.
	Inputs  *int `json:"inputs,omitempty"`
	Outputs *int `json:"outputs,omitempty"`
	// MIDIInputChannels and MIDIOutputChannels are the number of CLAP note
	// ports, not MIDI channels: CLAP note ports are not channelized. The
	// names are kept for compatibility with the VST2/VST3 Info shape.
	MIDIInputChannels  *int `json:"midiInputChannels,omitempty"`
	MIDIOutputChannels *int `json:"midiOutputChannels,omitempty"`
	// NumParams is the clap.params count. NumPrograms is always nil because
	// CLAP has no program list concept.
	NumParams   *int `json:"numParams,omitempty"`
	NumPrograms *int `json:"numPrograms,omitempty"`
	// HasGUI reports whether the plugin implements the clap.gui extension.
	// It is true for a plugin whose GUI uses a non-X11 windowing API. Use
	// HasEditor to decide whether this host can actually open an editor.
	HasGUI bool `json:"hasGUI"`
	// HasEditor reports whether an X11 editor can be created: the plugin
	// implements clap.gui and advertises the X11 windowing API (embedded or
	// floating). It is filled by Open; Probe cannot know it without creating
	// an instance. This is the same meaning as vst2.Info.HasEditor and
	// vst3.Info.HasEditor (X-26).
	HasEditor bool `json:"hasEditor"`

	// LatencySamples and TailSamples are filled by Open through the
	// clap.latency and clap.tail extensions. They are nil in a
	// descriptor-only Probe. A plugin without the extension reports zero when
	// it is opened, which is the same meaning as "no latency/tail".
	LatencySamples *uint32 `json:"latencySamples,omitempty"`
	TailSamples    *uint32 `json:"tailSamples,omitempty"`

	// DescriptorOnly reports that the values above came from the factory
	// descriptor and no plugin instance was created. A CLAP Probe cannot
	// know ports, parameters, latency or state without calling init, so
	// callers must not read the nil / false fields as "absent" (CL-09).
	// Open clears it.
	DescriptorOnly bool `json:"descriptorOnly,omitempty"`

	Details Details `json:"details"`
}

// Probe loads the CLAP plugin library at path and returns the plugins it
// provides. The library is unloaded before Probe returns unless
// KeepModuleLoaded or KeepLoaded is set.
//
// Probe reads descriptors only and does not create plugin instances. The
// capability fields of Info (channel counts, parameter count and editor
// availability) are therefore nil or false. Use Open to fill them.
func Probe(path string) ([]Info, error) {
	return ProbeWith(path, Options{})
}

// ProbeWith is Probe with explicit options.
func ProbeWith(path string, opts Options) ([]Info, error) {
	// CLAP calls plugins from the main thread. Pinning the probe to one OS
	// thread keeps plugins that assert on the calling thread happy.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	module, err := core.Open(path, core.Options{
		Debug:            opts.Debug,
		KeepModuleLoaded: opts.keepLoaded(),
	})
	if err != nil {
		return nil, err
	}
	defer module.Close()

	plugins := module.Plugins()
	// core.Open rejects a factory with no usable descriptors, but keep the
	// guard so a future lib/clap change cannot turn this into an empty
	// successful probe.
	if len(plugins) == 0 {
		return nil, errors.New("plugin factory exposes no usable plugins")
	}
	infos := make([]Info, 0, len(plugins))
	for _, plugin := range plugins {
		infos = append(infos, infoFromCore(plugin))
	}
	// A bundled library may contain a broken descriptor; the usable plugins
	// are still returned together with the descriptor errors.
	return infos, errors.Join(module.DescriptorErrors()...)
}

// infoFromCore converts descriptor information from lib/clap. Capability
// fields are copied when they are present; descriptor-only values keep nil
// pointers.
func infoFromCore(info core.Info) Info {
	return Info{
		Path:        info.Path,
		FileName:    info.FileName,
		Format:      Format,
		PluginName:  info.Name,
		ProductName: "",
		Vendor:      info.Vendor,
		Version:     info.Version,
		Kind:        hostKindOf(info.Kind),
		Inputs:      nil,
		Outputs:     nil,
		HasGUI:      info.HasGUI,
		HasEditor:   false,
		// Probe never creates an instance: the port counts, parameter
		// count and latency below are unknown rather than zero (CL-09).
		DescriptorOnly: true,
		Details: Details{
			ID:          info.ID,
			Description: info.Description,
			URL:         info.URL,
			ManualURL:   info.ManualURL,
			SupportURL:  info.SupportURL,
			Features:    append([]string(nil), info.Features...),
			CLAPVersion: info.CLAPVersion.String(),
		},
	}
}

// infoFromInstance converts the capability information of an open instance.
// Open fills every field the CLAP API makes known, including the parameter
// count. CLAP has no programs, so NumPrograms remains nil.
func infoFromInstance(info core.Info, numParams int) Info {
	result := infoFromCore(info)
	result.DescriptorOnly = false
	// HasEditor stays false: lib/clap's HasEditor is only the clap.gui alias,
	// and a windowing API can only be checked on the live instance. Open and
	// RefreshInfo set it from editorCapabilities (X-26).
	result.HasEditor = false
	result.Inputs = intPointer(info.Inputs)
	result.Outputs = intPointer(info.Outputs)
	result.MIDIInputChannels = intPointer(info.MIDIInputChannels)
	result.MIDIOutputChannels = intPointer(info.MIDIOutputChannels)
	result.NumParams = intPointer(numParams)
	result.LatencySamples = uint32Pointer(info.LatencySamples)
	result.TailSamples = uint32Pointer(info.TailSamples)
	return result
}

func intPointer(value int) *int { return &value }

func uint32Pointer(value uint32) *uint32 { return &value }
