package clap

import (
	"path/filepath"
	"strconv"
	"strings"
)

// Audio port flags from clap/ext/audio-ports.h.
const (
	AudioPortIsMain                   uint32 = 1 << 0
	AudioPortSupports64Bits           uint32 = 1 << 1
	AudioPortPrefers64Bits            uint32 = 1 << 2
	AudioPortRequiresCommonSampleSize uint32 = 1 << 3
	AudioPortInvalidID                uint32 = ^uint32(0)
)

// Port type names defined by the CLAP audio-ports extension.
const (
	PortMono   = "mono"
	PortStereo = "stereo"
)

// Note dialect flags from clap/ext/note-ports.h.
const (
	NoteDialectCLAP    uint32 = 1 << 0
	NoteDialectMIDI    uint32 = 1 << 1
	NoteDialectMIDIMPE uint32 = 1 << 2
	NoteDialectMIDI2   uint32 = 1 << 3
)

// AudioPort describes one CLAP audio port.
type AudioPort struct {
	// ID is stable for the lifetime of the plugin.
	ID           uint32
	Name         string
	ChannelCount int
	PortType     string
	Flags        uint32
	InPlacePair  uint32
}

// IsMain reports whether this is the main audio port.
func (p AudioPort) IsMain() bool { return p.Flags&AudioPortIsMain != 0 }

// Supports64Bit reports whether the port accepts 64-bit samples.
func (p AudioPort) Supports64Bit() bool { return p.Flags&AudioPortSupports64Bits != 0 }

// Prefers64Bit reports whether the plugin prefers 64-bit samples on this port.
func (p AudioPort) Prefers64Bit() bool { return p.Flags&AudioPortPrefers64Bits != 0 }

// RequiresCommonSampleSize reports whether all ports carrying this flag must
// use the same sample size.
func (p AudioPort) RequiresCommonSampleSize() bool {
	return p.Flags&AudioPortRequiresCommonSampleSize != 0
}

// CanProcessInPlace reports whether the plugin declared an in-place pair.
func (p AudioPort) CanProcessInPlace() bool { return p.InPlacePair != AudioPortInvalidID }

// String returns a compact human-readable description.
func (p AudioPort) String() string {
	name := p.Name
	if name == "" {
		name = "-"
	}
	return name + " (" + p.PortType + ", " + channelSuffix(p.ChannelCount) + ")"
}

// NotePort describes one CLAP note port. CLAP note ports are not channelized;
// Port is the index used by clap_event_note.port_index.
type NotePort struct {
	ID                uint32
	Name              string
	SupportedDialects uint32
	PreferredDialect  uint32
}

// SupportsDialect reports whether the port accepts the given note dialect.
func (p NotePort) SupportsDialect(dialect uint32) bool {
	return p.SupportedDialects&dialect != 0
}

// String returns a compact human-readable description.
func (p NotePort) String() string {
	name := p.Name
	if name == "" {
		name = "-"
	}
	return name + " (dialects " + dialectNames(p.SupportedDialects) + ")"
}

func dialectNames(dialects uint32) string {
	var names []string
	for _, item := range []struct {
		flag uint32
		name string
	}{
		{NoteDialectCLAP, "clap"},
		{NoteDialectMIDI, "midi"},
		{NoteDialectMIDIMPE, "midi-mpe"},
		{NoteDialectMIDI2, "midi2"},
	} {
		if dialects&item.flag != 0 {
			names = append(names, item.name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, "|")
}

func channelSuffix(channels int) string {
	if channels == 1 {
		return "1 channel"
	}
	if channels < 0 {
		channels = 0
	}
	return strconv.Itoa(channels) + " channels"
}

// Info is the descriptor and capability information of one CLAP plugin.
// Module.Plugins returns descriptor-only Info values; Probe and
// Instance.Describe fill the port, latency, tail and parameter fields.
type Info struct {
	// Path is the absolute, cleaned .clap library path passed to Open.
	Path string
	// FileName is the base name of Path.
	FileName string
	// Format is always "CLAP".
	Format string

	// Descriptor fields from clap_plugin_descriptor_t.
	ID          string
	Name        string
	Vendor      string
	URL         string
	ManualURL   string
	SupportURL  string
	Version     string
	Description string
	CLAPVersion Version
	Features    []string
	Kind        Kind

	// Inputs and Outputs are the total audio channel counts over all audio
	// ports. AudioInputs and AudioOutputs list the individual ports.
	Inputs       int
	Outputs      int
	AudioInputs  []AudioPort
	AudioOutputs []AudioPort

	// NoteInputs and NoteOutputs list the clap.note-ports extension entries.
	// MIDIInputChannels and MIDIOutputChannels report the number of note
	// ports, because CLAP note ports have no channel count.
	NoteInputs         []NotePort
	NoteOutputs        []NotePort
	MIDIInputChannels  int
	MIDIOutputChannels int

	FloatProcessing  bool
	DoubleProcessing bool
	LatencySamples   uint32
	TailSamples      uint32
	// HasGUI reports whether the plugin implements clap.gui. It does not
	// mean that a particular windowing API is supported; use
	// Instance.GUISupported for that.
	HasGUI bool
	// HasEditor is kept as an alias of HasGUI for the format adapters that
	// predate the split. It also does not imply X11 support.
	HasEditor bool

	// Parameters is filled by Probe and Instance.Describe.
	Parameters []Parameter
}

// IsInstrument reports whether the descriptor advertises the instrument
// feature.
func (i Info) IsInstrument() bool { return i.Kind.IsInstrument() }

// FileNameOf returns the base name of path. It is exported for callers that
// want the same naming rule as Info.FileName without opening a library.
func FileNameOf(path string) string {
	return filepath.Base(path)
}

func copyInfo(info Info) Info {
	info.Features = append([]string(nil), info.Features...)
	info.AudioInputs = append([]AudioPort(nil), info.AudioInputs...)
	info.AudioOutputs = append([]AudioPort(nil), info.AudioOutputs...)
	info.NoteInputs = append([]NotePort(nil), info.NoteInputs...)
	info.NoteOutputs = append([]NotePort(nil), info.NoteOutputs...)
	info.Parameters = append([]Parameter(nil), info.Parameters...)
	return info
}

func channelCount(ports []AudioPort) int {
	total := 0
	for _, port := range ports {
		if port.ChannelCount > 0 {
			total += port.ChannelCount
		}
	}
	return total
}
