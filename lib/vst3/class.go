package vst3

import "strings"

// CategoryAudioModuleClass is the factory category of a VST3 audio module
// class. Only classes in this category can be opened as an Instance.
const CategoryAudioModuleClass = "Audio Module Class"

// CategoryComponentControllerClass is the factory category of a separate
// edit controller class.
const CategoryComponentControllerClass = "Component Controller Class"

// Factory class flags.
const (
	ClassFlagDistributable uint32 = 1 << 0
	ClassFlagSimpleMode    uint32 = 1 << 1
)

// FactoryInfo is the information returned by IPluginFactory::getFactoryInfo.
type FactoryInfo struct {
	Vendor string
	URL    string
	Email  string
	Flags  uint32
}

// ClassInfo is the static information of one class exported by a module.
// It comes from IPluginFactory2::getClassInfo2, with IPluginFactory::
// getClassInfo used as a fallback. Creating a component instance is not
// required to obtain it.
type ClassInfo struct {
	UniqueID    string
	Name        string
	Vendor      string
	Version     string
	SDKVersion  string
	Category    string
	SubCategory string
	ClassFlags  uint32
	Cardinality int32
}

// IsAudioModule reports whether the class is a VST3 audio module class.
func (c ClassInfo) IsAudioModule() bool {
	return c.Category == CategoryAudioModuleClass
}

// SubCategories splits the pipe-separated sub-category field.
func (c ClassInfo) SubCategories() []string {
	if c.SubCategory == "" {
		return nil
	}
	parts := strings.Split(c.SubCategory, "|")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// HasSubCategory reports whether the class lists name as a sub-category.
// The comparison is case sensitive because the VST3 SDK defines exact
// keywords such as "Fx" and "Instrument".
func (c ClassInfo) HasSubCategory(name string) bool {
	for _, sub := range c.SubCategories() {
		if sub == name {
			return true
		}
	}
	return false
}

// ClassFlagNames returns the names of the set class flags.
func (c ClassInfo) ClassFlagNames() []string {
	var names []string
	if c.ClassFlags&ClassFlagDistributable != 0 {
		names = append(names, "distributable")
	}
	if c.ClassFlags&ClassFlagSimpleMode != 0 {
		names = append(names, "simpleModeSupported")
	}
	return names
}

// Kind classifies a class from its VST3 sub-category keywords. The first
// matching rule wins, mirroring the VST3 documentation where a class often
// lists a category and a sub-category together.
type Kind string

const (
	KindUnknown        Kind = "unknown"
	KindInstrument     Kind = "instrument"
	KindEffect         Kind = "effect"
	KindAnalysis       Kind = "analysis"
	KindMastering      Kind = "mastering"
	KindSurroundFx     Kind = "surround-fx"
	KindSpatializer    Kind = "spatializer"
	KindRestoration    Kind = "restoration"
	KindOfflineProcess Kind = "offline-process"
	KindGenerator      Kind = "generator"
)

// Kind returns the plugin kind derived from the sub-category keywords.
func (c ClassInfo) Kind() Kind {
	switch {
	case c.HasSubCategory("Instrument"):
		return KindInstrument
	case c.HasSubCategory("Analyzer"):
		return KindAnalysis
	case c.HasSubCategory("Mastering"):
		return KindMastering
	case c.HasSubCategory("Surround"):
		return KindSurroundFx
	case c.HasSubCategory("Spatial"):
		return KindSpatializer
	case c.HasSubCategory("Restoration"):
		return KindRestoration
	case c.HasSubCategory("OnlyOfflineProcess"):
		return KindOfflineProcess
	case c.HasSubCategory("Generator"):
		return KindGenerator
	case c.HasSubCategory("Fx"):
		return KindEffect
	default:
		return KindUnknown
	}
}

// IsInstrument reports whether the class advertises the Instrument
// sub-category.
func (c ClassInfo) IsInstrument() bool {
	return c.HasSubCategory("Instrument")
}
