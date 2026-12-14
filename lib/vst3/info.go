package vst3

import "path/filepath"

// Info is the runtime information of an opened audio module class.
type Info struct {
	// Path is the absolute, cleaned bundle or module path passed to Open.
	Path string
	// FileName is the base name of Path.
	FileName string
	// ModulePath is the shared library inside the bundle.
	ModulePath string

	// Class is the factory metadata of the selected audio module class.
	Class ClassInfo

	// Inputs and Outputs are the total audio channel counts over all audio
	// buses.
	Inputs  int
	Outputs int
	// MIDIInputChannels and MIDIOutputChannels are the total event bus
	// channel counts. VST3 event outputs are note-event buses, so a value
	// greater than zero means the plugin can send note/MIDI events.
	MIDIInputChannels  int
	MIDIOutputChannels int

	FloatProcessing  bool
	DoubleProcessing bool
	LatencySamples   uint32
	TailSamples      uint32
	// HasEditor reports whether the class has an edit controller. It does
	// not mean that createView succeeds; CreateView checks the actual view.
	HasEditor bool

	// Buses lists all audio and event buses in the order the host receives
	// them from the component.
	Buses []Bus

	// Parameters, ProgramLists and Programs are filled by Module.Probe and
	// Instance.Describe. Instance.Info returns only the cached capability
	// information and leaves them nil so opening an instance does not query
	// every parameter.
	Parameters   []Parameter
	ProgramLists []ProgramList
	Programs     []string
}

// Kind returns the plugin kind derived from the class sub-categories.
func (i Info) Kind() Kind {
	return i.Class.Kind()
}

// IsInstrument reports whether the class advertises the Instrument
// sub-category.
func (i Info) IsInstrument() bool {
	return i.Class.IsInstrument()
}

// FileNameOf returns the base name of path. It is exported for callers that
// want the same naming rule as Info.FileName without opening a module.
func FileNameOf(path string) string {
	return filepath.Base(path)
}
