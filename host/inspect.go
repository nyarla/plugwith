package host

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"pipelined.dev/audio/vst2"
	"pipelined.dev/signal"
)

const (
	// maxPluginNameLen, maxVendorStrLen and maxProductStrLen are the buffer
	// sizes the VST2 specification requires for these strings.
	maxPluginNameLen  = 32
	maxVendorStrLen   = 64
	maxProductStrLen  = 64
	maxListedParams   = 4096
	maxListedPrograms = 4096
)

// Options controls how a plugin is probed.
type Options struct {
	// SampleRate is reported to the plugin while probing. It defaults to
	// DefaultSampleRate.
	SampleRate signal.Frequency
	// BufferSize is reported to the plugin while probing. It defaults to
	// DefaultBufferSize.
	BufferSize int
	// Debug, when not nil, receives a line for every plugin dispatch and
	// host callback. It is meant for troubleshooting misbehaving plugins.
	Debug func(string)
}

// Parameter describes a single plugin parameter.
type Parameter struct {
	Index     int     `json:"index"`
	Name      string  `json:"name"`
	Value     float32 `json:"value"`
	Display   string  `json:"display"`
	Unit      string  `json:"unit,omitempty"`
	Automated bool    `json:"automated"`
	// HasProperties reports whether the plugin implements
	// PlugGetParameterProperties.
	HasProperties bool `json:"hasProperties"`
	Switch        bool `json:"switch,omitempty"`
	// IntegerRange is set when Min and Max hold integer bounds.
	IntegerRange bool  `json:"integerRange,omitempty"`
	Min          int32 `json:"min,omitempty"`
	Max          int32 `json:"max,omitempty"`
	// FloatSteps is set when Step and LargeStep are valid.
	FloatSteps bool    `json:"floatSteps,omitempty"`
	Step       float32 `json:"step,omitempty"`
	LargeStep  float32 `json:"largeStep,omitempty"`
	ShortLabel string  `json:"shortLabel,omitempty"`
}

// Capability is the answer of a plugin to a PlugCanDo query.
type Capability struct {
	Name string `json:"name"`
	// Answer is 1 for yes, -1 for no and 0 when the plugin does not know.
	Answer int8 `json:"answer"`
}

// Supported reports whether the plugin answered the capability with yes.
func (c Capability) Supported() bool { return c.Answer == int8(vst2.YesCanDo) }

// Info is the information a VST2 plugin exposes to its host.
type Info struct {
	Path     string `json:"path"`
	FileName string `json:"fileName"`

	// HeaderAvailable reports whether the AEffect fields below could be
	// read. It is false on unsupported platforms.
	HeaderAvailable bool `json:"headerAvailable"`

	PluginName       string              `json:"pluginName"`
	ProductName      string              `json:"productName"`
	Vendor           string              `json:"vendor"`
	VendorVersion    int32               `json:"vendorVersion"`
	VSTVersion       int32               `json:"vstVersion"`
	Category         vst2.PluginCategory `json:"category"`
	CategoryName     string              `json:"categoryName"`
	UniqueID         string              `json:"uniqueID,omitempty"`
	UniqueIDValue    int32               `json:"uniqueIDValue,omitempty"`
	Version          int32               `json:"version"`
	Flags            vst2.PluginFlag     `json:"flags"`
	FlagNames        []string            `json:"flagNames"`
	Inputs           int                 `json:"inputs"`
	Outputs          int                 `json:"outputs"`
	NumParams        int                 `json:"numParams"`
	NumPrograms      int                 `json:"numPrograms"`
	CurrentProgram   string              `json:"currentProgram,omitempty"`
	FloatProcessing  bool                `json:"floatProcessing"`
	DoubleProcessing bool                `json:"doubleProcessing"`

	Parameters   []Parameter  `json:"parameters,omitempty"`
	Programs     []string     `json:"programs,omitempty"`
	Capabilities []Capability `json:"capabilities,omitempty"`
}

// canDoStrings are the plugin capabilities queried by Probe. VST2 hosts are
// expected to ask for these strings explicitly; there is no enumeration
// opcode.
var canDoStrings = []vst2.PluginCanDoString{
	vst2.PluginCanSendEvents,
	vst2.PluginCanSendMIDIEvent,
	vst2.PluginCanReceiveEvents,
	vst2.PluginCanReceiveMIDIEvent,
	vst2.PluginCanReceiveTimeInfo,
	vst2.PluginCanOffline,
	vst2.PluginCanMIDIProgramNames,
	vst2.PluginCanBypass,
	"supportsDouble",
	"plugAsChannelInsert",
	"plugAsSend",
	"mixDryWet",
	"noRealTime",
	"multipass",
	"metapass",
	"shellCategory",
	"1in1out",
	"1in2out",
	"2in2out",
	"4in4out",
	"8in8out",
}

// Probe opens the plugin at path, instantiates it and collects the
// information it exposes. The plugin is closed before Probe returns.
func Probe(path string) (*Info, error) {
	return ProbeWith(path, Options{})
}

// ProbeWith is Probe with explicit options.
func ProbeWith(path string, opts Options) (*Info, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := Preflight(abs); err != nil {
		return nil, err
	}
	opts = opts.withDefaults()

	vst, err := vst2.Open(abs)
	if err != nil {
		return nil, err
	}
	defer vst.Close()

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

	plugin := vst.Plugin(h.Callback())
	if plugin == nil {
		return nil, fmt.Errorf("failed to instantiate plugin %s", abs)
	}
	defer plugin.Close()

	plugin.Start()
	plugin.SetSampleRate(opts.SampleRate)
	plugin.SetBufferSize(opts.BufferSize)

	i := &inspector{plugin: plugin, debug: opts.Debug}
	info := &Info{
		Path:             abs,
		FileName:         filepath.Base(abs),
		PluginName:       i.string(vst2.PlugGetPluginName, maxPluginNameLen),
		ProductName:      i.string(vst2.PlugGetProductString, maxProductStrLen),
		Vendor:           i.string(vst2.PlugGetVendorString, maxVendorStrLen),
		VendorVersion:    int32(i.dispatch(vst2.PlugGetVendorVersion, 0, 0, nil, 0)),
		VSTVersion:       int32(i.dispatch(vst2.PlugGetVstVersion, 0, 0, nil, 0)),
		Category:         vst2.PluginCategory(i.dispatch(vst2.PlugGetPlugCategory, 0, 0, nil, 0)),
		NumParams:        plugin.NumParams(),
		NumPrograms:      plugin.NumPrograms(),
		Flags:            plugin.Flags(),
		FloatProcessing:  plugin.CanProcessFloat32(),
		DoubleProcessing: plugin.CanProcessFloat64(),
	}
	info.CategoryName = CategoryName(info.Category)
	info.FlagNames = FlagNames(info.Flags)

	if hdr, ok := effect(plugin); ok {
		info.HeaderAvailable = true
		info.Inputs = int(hdr.NumInputs)
		info.Outputs = int(hdr.NumOutputs)
		info.UniqueID = uniqueIDString(hdr.UniqueID)
		info.UniqueIDValue = hdr.UniqueID
		info.Version = hdr.Version
	}

	info.Parameters = i.parameters(info.NumParams)
	info.Programs = i.programs(info.NumPrograms)
	info.CurrentProgram = plugin.CurrentProgramName()
	info.Capabilities = i.capabilities()

	return info, nil
}

func (o Options) withDefaults() Options {
	if o.SampleRate <= 0 {
		o.SampleRate = DefaultSampleRate
	}
	if o.BufferSize <= 0 {
		o.BufferSize = DefaultBufferSize
	}
	return o
}

type inspector struct {
	plugin *vst2.Plugin
	debug  func(string)
}

func (i *inspector) dispatch(op vst2.PluginOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) uintptr {
	if i.debug != nil {
		i.debug(fmt.Sprintf("plugin dispatch: %s (index=%d value=%d)", op, index, value))
	}
	return i.plugin.Dispatch(op, index, value, ptr, opt)
}

// string dispatches an opcode that fills a NUL terminated ASCII buffer of
// size bytes.
func (i *inspector) string(op vst2.PluginOpcode, size int) string {
	buf := make([]byte, size)
	i.dispatch(op, 0, 0, unsafe.Pointer(&buf[0]), 0)
	return asciiString(buf)
}

func (i *inspector) parameters(n int) []Parameter {
	if n <= 0 {
		return nil
	}
	if n > maxListedParams {
		n = maxListedParams
	}
	params := make([]Parameter, 0, n)
	for idx := 0; idx < n; idx++ {
		p := Parameter{
			Index:     idx,
			Name:      i.plugin.ParamName(idx),
			Value:     i.plugin.ParamValue(idx),
			Display:   i.plugin.ParamValueName(idx),
			Unit:      i.plugin.ParamUnitName(idx),
			Automated: i.dispatch(vst2.PlugCanBeAutomated, int32(idx), 0, nil, 0) != 0,
		}
		if props, ok := i.plugin.ParamProperties(idx); ok {
			p.HasProperties = true
			p.Switch = props.Flags&vst2.ParameterIsSwitch != 0
			p.IntegerRange = props.Flags&vst2.ParameterUsesIntegerMinMax != 0
			p.Min = props.MinInteger
			p.Max = props.MaxInteger
			p.FloatSteps = props.Flags&vst2.ParameterUsesFloatStep != 0
			p.Step = props.StepFloat
			p.LargeStep = props.LargeStepFloat
			p.ShortLabel = props.ShortLabel.String()
		}
		params = append(params, p)
	}
	return params
}

func (i *inspector) programs(n int) []string {
	if n <= 0 {
		return nil
	}
	if n > maxListedPrograms {
		n = maxListedPrograms
	}
	programs := make([]string, 0, n)
	for idx := 0; idx < n; idx++ {
		programs = append(programs, i.plugin.ProgramName(idx))
	}
	return programs
}

func (i *inspector) capabilities() []Capability {
	caps := make([]Capability, 0, len(canDoStrings))
	for _, name := range canDoStrings {
		// PlugCanDo expects a NUL terminated C string.
		cstr := append([]byte(name), 0)
		answer := int8(i.dispatch(vst2.PlugCanDo, 0, 0, unsafe.Pointer(&cstr[0]), 0))
		caps = append(caps, Capability{Name: string(name), Answer: answer})
	}
	return caps
}

// asciiString converts a NUL terminated ASCII buffer to a string.
func asciiString(buf []byte) string {
	if idx := bytes.IndexByte(buf, 0); idx >= 0 {
		buf = buf[:idx]
	}
	return strings.TrimRight(string(buf), " \x00")
}
