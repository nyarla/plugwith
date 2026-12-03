package vst3

import "github.com/nyarla/plugwith/host"

// Parameter describes a single VST3 parameter.
type Parameter struct {
	Index     int    `json:"index"`
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	ShortName string `json:"shortName,omitempty"`
	Unit      string `json:"unit,omitempty"`
	// Value is the normalized value in [0, 1]. Plain is the same value in
	// the unit the plugin uses and Display is what the plugin shows in its
	// editor.
	Value        float64  `json:"value"`
	Plain        float64  `json:"plain"`
	Display      string   `json:"display"`
	StepCount    int32    `json:"stepCount"`
	DefaultValue float64  `json:"defaultValue"`
	Flags        int32    `json:"flags"`
	FlagNames    []string `json:"flagNames,omitempty"`
}

// ProgramList describes one program list of the edit controller.
type ProgramList struct {
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	Count    int      `json:"count"`
	Programs []string `json:"programs,omitempty"`
}

// Details holds the information that is specific to VST3.
type Details struct {
	// SDKVersion is the VST3 SDK version the plugin was built with.
	SDKVersion string `json:"sdkVersion,omitempty"`
	// Category is the factory class category. Audio module classes report
	// "Audio Module Class".
	Category string `json:"category,omitempty"`
	// SubCategories are the sub-category keywords from the class info, for
	// example "Fx" and "Analyzer".
	SubCategories []string `json:"subCategories,omitempty"`
	// ClassFlags is the raw class flags value.
	ClassFlags uint32 `json:"classFlags,omitempty"`
	// ClassFlagNames are the names of the set class flags.
	ClassFlagNames []string `json:"classFlagNames,omitempty"`
	// ModulePath is the shared library inside the .vst3 bundle. It is the
	// same as Path when the bundle was passed as a directory.
	ModulePath string `json:"modulePath,omitempty"`
}

// Info is the information a VST3 plugin exposes to its host.
type Info struct {
	Path     string `json:"path"`
	FileName string `json:"fileName"`
	Format   string `json:"format"`

	PluginName string    `json:"pluginName"`
	Vendor     string    `json:"vendor"`
	Version    string    `json:"version"`
	Kind       host.Kind `json:"kind"`
	UniqueID   string    `json:"uniqueID,omitempty"`

	Inputs             int `json:"inputs"`
	Outputs            int `json:"outputs"`
	MIDIInputChannels  int `json:"midiInputChannels"`
	MIDIOutputChannels int `json:"midiOutputChannels"`

	// NumParams and NumPrograms are nil when the plugin has no edit
	// controller (or no program list) and the value is not known.
	NumParams   *int `json:"numParams,omitempty"`
	NumPrograms *int `json:"numPrograms,omitempty"`

	FloatProcessing  bool    `json:"floatProcessing"`
	DoubleProcessing bool    `json:"doubleProcessing"`
	LatencySamples   *uint32 `json:"latencySamples,omitempty"`
	TailSamples      *uint32 `json:"tailSamples,omitempty"`
	// HasEditor is always false for Probe, which must not create editor
	// views. Open sets it when the selected class has an edit controller.
	HasEditor bool `json:"hasEditor"`

	Parameters   []Parameter   `json:"parameters,omitempty"`
	Programs     []string      `json:"programs,omitempty"`
	ProgramLists []ProgramList `json:"programLists,omitempty"`

	Details Details `json:"details"`
}

var classFlagNamesTable = []struct {
	flag uint32
	name string
}{
	{1 << 0, "distributable"},
	{1 << 1, "simpleModeSupported"},
}

func classFlagNames(flags uint32) []string {
	var names []string
	for _, entry := range classFlagNamesTable {
		if flags&entry.flag != 0 {
			names = append(names, entry.name)
		}
	}
	return names
}

var parameterFlagNamesTable = []struct {
	flag int32
	name string
}{
	{1 << 0, "canAutomate"},
	{1 << 1, "readOnly"},
	{1 << 2, "wrapAround"},
	{1 << 3, "list"},
	{1 << 4, "hidden"},
	{1 << 15, "programChange"},
	{1 << 16, "bypass"},
}

func parameterFlagNames(flags int32) []string {
	var names []string
	for _, entry := range parameterFlagNamesTable {
		if flags&entry.flag != 0 {
			names = append(names, entry.name)
		}
	}
	return names
}

// CanAutomate reports whether the parameter can be automated.
func (p Parameter) CanAutomate() bool { return p.Flags&(1<<0) != 0 }

// ReadOnly reports whether the parameter can only be changed by the plugin.
func (p Parameter) ReadOnly() bool { return p.Flags&(1<<1) != 0 }

// IsList reports whether the parameter should be displayed as a list.
func (p Parameter) IsList() bool { return p.Flags&(1<<3) != 0 }

// IsHidden reports whether the parameter is hidden from the host.
func (p Parameter) IsHidden() bool { return p.Flags&(1<<4) != 0 }

// IsBypass reports whether the parameter is the plugin bypass switch.
func (p Parameter) IsBypass() bool { return p.Flags&(1<<16) != 0 }
