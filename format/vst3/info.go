package vst3

import (
	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/vst3"
)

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

// ProgramList describes one program list of the edit controller. Programs is
// filled by Probe; Instance.ProgramLists returns the list metadata and leaves
// ProgramNames / ProgramName to fetch the names on demand.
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

	// Buses lists the component's audio and event buses in processing
	// order. Inputs / Outputs and the MIDI channel counts are the totals
	// over these buses; Buses preserves the per-bus layout (main / aux,
	// sidechain and event buses). It is empty when the component has no
	// buses.
	Buses []Bus `json:"buses,omitempty"`

	// NumParams and NumPrograms are nil when the plugin has no edit
	// controller (or no program list) and the value is not known.
	NumParams   *int `json:"numParams,omitempty"`
	NumPrograms *int `json:"numPrograms,omitempty"`

	FloatProcessing  bool    `json:"floatProcessing"`
	DoubleProcessing bool    `json:"doubleProcessing"`
	LatencySamples   *uint32 `json:"latencySamples,omitempty"`
	TailSamples      *uint32 `json:"tailSamples,omitempty"`
	// HasEditor is always false for Probe, which must not create editor
	// views. Open sets it only when createView("editor") returns a view that
	// supports X11 embedding. An edit controller that cannot produce an X11
	// view reports false (V3-01).
	HasEditor bool `json:"hasEditor"`

	Parameters   []Parameter   `json:"parameters,omitempty"`
	Programs     []string      `json:"programs,omitempty"`
	ProgramLists []ProgramList `json:"programLists,omitempty"`

	Details Details `json:"details"`
}

// infoFromCore converts the capability information lib/vst3 collected for an
// instance. Parameters, programs and their counts are deliberately left empty:
// Open does not query every parameter, matching the behaviour of the previous
// native shim.
func infoFromCore(info core.Info) Info {
	class := info.Class
	return Info{
		Path:               info.Path,
		FileName:           info.FileName,
		Format:             Format,
		PluginName:         class.Name,
		Vendor:             class.Vendor,
		Version:            class.Version,
		Kind:               kindOf(class.SubCategories()),
		UniqueID:           class.UniqueID,
		Inputs:             info.Inputs,
		Outputs:            info.Outputs,
		MIDIInputChannels:  info.MIDIInputChannels,
		MIDIOutputChannels: info.MIDIOutputChannels,
		Buses:              busesFromCore(info.Buses),
		FloatProcessing:    info.FloatProcessing,
		DoubleProcessing:   info.DoubleProcessing,
		LatencySamples:     uint32Pointer(info.LatencySamples),
		TailSamples:        uint32Pointer(info.TailSamples),
		HasEditor:          info.HasEditor,
		Details: Details{
			SDKVersion:     class.SDKVersion,
			Category:       class.Category,
			SubCategories:  class.SubCategories(),
			ClassFlags:     class.ClassFlags,
			ClassFlagNames: class.ClassFlagNames(),
			ModulePath:     info.ModulePath,
		},
	}
}

// probeInfoFromCore builds the Info returned by Probe. Probe never creates an
// editor view, so HasEditor is always false even when the class has an edit
// controller. The controller presence is still used to decide whether the
// parameter count is known.
func probeInfoFromCore(info core.Info, params []Parameter, lists []ProgramList, programs []string) Info {
	out := infoFromCore(info)
	out.HasEditor = false
	if info.HasEditor {
		count := len(params)
		out.NumParams = &count
	}
	if len(lists) > 0 {
		count := len(programs)
		out.NumPrograms = &count
	}
	out.Parameters = params
	out.ProgramLists = lists
	out.Programs = programs
	return out
}

// programListsFromCore converts the lib/vst3 program lists and flattens the
// program names the same way Probe always reported them.
func programListsFromCore(lists []core.ProgramList) ([]ProgramList, []string) {
	if len(lists) == 0 {
		return nil, nil
	}
	out := make([]ProgramList, 0, len(lists))
	var programs []string
	for _, list := range lists {
		names := append([]string(nil), list.Programs...)
		out = append(out, ProgramList{
			ID:       list.ID,
			Name:     list.Name,
			Count:    list.ProgramCount,
			Programs: names,
		})
		programs = append(programs, names...)
	}
	return out, programs
}

// uint32Pointer returns a pointer to a copy of value. It is used for the
// optional latency and tail fields of Info.
func uint32Pointer(value uint32) *uint32 {
	return &value
}
