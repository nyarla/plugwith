package clap

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/nyarla/plugwith/host"
)

// maxPlugins bounds the enumeration of a bundled library. It protects the
// host from a factory that reports a nonsensical plugin count.
const maxPlugins = 4096

// Options controls how a CLAP plugin is probed.
type Options struct {
	// Debug, when not nil, receives a line for every CLAP call that is made
	// while probing. It is meant for troubleshooting misbehaving plugins.
	Debug func(string)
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
	Inputs             *int `json:"inputs,omitempty"`
	Outputs            *int `json:"outputs,omitempty"`
	MIDIInputChannels  *int `json:"midiInputChannels,omitempty"`
	MIDIOutputChannels *int `json:"midiOutputChannels,omitempty"`
	NumParams          *int `json:"numParams,omitempty"`
	NumPrograms        *int `json:"numPrograms,omitempty"`
	// HasEditor is filled by Open; Probe cannot know it without creating an
	// instance.
	HasEditor bool `json:"hasEditor"`

	Details Details `json:"details"`
}

// Probe loads the CLAP plugin library at path and returns the plugins it
// provides. The library is unloaded before Probe returns.
func Probe(path string) ([]Info, error) {
	return ProbeWith(path, Options{})
}

// ProbeWith is Probe with explicit options.
func ProbeWith(path string, opts Options) ([]Info, error) {
	if err := Preflight(path); err != nil {
		return nil, err
	}

	// CLAP calls plugins from the main thread. Pinning the probe to one OS
	// thread keeps plugins that assert on the calling thread happy.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	debug := func(format string, args ...any) {
		if opts.Debug != nil {
			opts.Debug(fmt.Sprintf(format, args...))
		}
	}

	e, err := openEntry(path)
	if err != nil {
		return nil, err
	}
	defer e.close()

	debug("clap entry: %s (CLAP %s)", path, e.version())
	if !e.version().Compatible() {
		return nil, fmt.Errorf("incompatible CLAP version %s (need major 1 or later)", e.version())
	}
	if err := e.init(); err != nil {
		return nil, err
	}

	factory, err := e.factory()
	if err != nil {
		return nil, err
	}
	count := factory.pluginCount()
	debug("clap factory: %d plugin(s)", count)
	if count <= 0 {
		return nil, errors.New("plugin factory exposes no plugins")
	}
	if count > maxPlugins {
		return nil, fmt.Errorf("plugin factory reports %d plugins (limit %d)", count, maxPlugins)
	}

	infos := make([]Info, 0, count)
	var errs []error
	for index := 0; index < count; index++ {
		d := factory.descriptor(index)
		if d == nil {
			errs = append(errs, fmt.Errorf("plugin %d: no descriptor", index))
			continue
		}
		info, err := describe(path, d)
		if err != nil {
			errs = append(errs, fmt.Errorf("plugin %d: %w", index, err))
			continue
		}
		debug("clap descriptor: %s (%s)", info.Details.ID, info.PluginName)
		infos = append(infos, info)
	}

	if len(infos) == 0 {
		if err := errors.Join(errs...); err != nil {
			return nil, err
		}
		return nil, errors.New("plugin factory exposes no usable plugins")
	}
	// A bundled library may have some broken entries; the rest is still
	// useful, so return what was collected together with the errors.
	return infos, errors.Join(errs...)
}

func describe(path string, d *descriptor) (Info, error) {
	id, name, vendor, url, manualURL, supportURL, version, description := d.fields()
	if id == "" || name == "" {
		return Info{}, errors.New("descriptor is missing the mandatory id or name")
	}
	features := d.features()
	return Info{
		Path:       path,
		FileName:   filepath.Base(path),
		Format:     Format,
		PluginName: name,
		Vendor:     vendor,
		Version:    version,
		Kind:       kindOf(features),
		Details: Details{
			ID:          id,
			Description: description,
			URL:         url,
			ManualURL:   manualURL,
			SupportURL:  supportURL,
			Features:    features,
			CLAPVersion: d.version().String(),
		},
	}, nil
}
