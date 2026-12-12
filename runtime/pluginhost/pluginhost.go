// Package pluginhost loads and drives one VST2, VST3 or CLAP plugin behind a
// native wrapper plugin. The wrapper packages (runtime/vst2plugin and
// runtime/vst3plugin) provide the format-specific ABI and use Hosted for
// everything behind it.
//
// # Threading
//
// A wrapper is called from whatever OS thread the outer host chooses, so the
// package cannot use the calling goroutine for a plugin's main-thread
// contract. Inner VST3 and CLAP instances are created on a process-wide
// executor goroutine pinned with runtime.LockOSThread. mainThreadHosted
// dispatches every non-audio Hosted call to that thread; ProcessFloat and
// ProcessDouble stay on the host's audio thread. The executor is shared by all
// instances in the process, so probes, template instances and multiple
// wrapper instances observe the same main thread.
package pluginhost

import (
	"fmt"
	"hash/fnv"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

// MIDIEvent is a raw MIDI message at a sample offset inside a process block.
type MIDIEvent struct {
	Frame int32
	Data  []byte
}

// InfiniteTail is the Tail() result for a plugin whose tail is unbounded.
// It is negative so it can be represented on 32-bit platforms, where the
// uint32 VST3 kInfiniteTail / CLAP UINT32_MAX values do not fit in an int.
const InfiniteTail = -1

// ParamChange is one output parameter change emitted by an inner plugin
// during a process block. Index is the Hosted parameter index used by the
// wrappers; ID is the stable VST3/CLAP parameter identifier. Frame is the
// sample offset inside the processed block and Value is normalized to [0, 1].
// Index is -1 when VST3 reports an ID that no longer maps to a parameter.
// CLAP drops an unknown ID because its plain value cannot be normalized
// without the parameter descriptor.
type ParamChange struct {
	Index int
	ID    uint32
	Frame int32
	Value float32
}

// Description is the identity and audio layout of the hosted plugin.
type Description struct {
	Name        string
	Vendor      string
	Product     string
	Version     int32
	VersionText string
	UniqueID    int32
	Category    int32
	// SourcePath and SourceID identify the file and class the description
	// was collected from. They are not shown by the wrappers; they are used
	// to derive stable wrapper class ids.
	SourcePath string
	SourceID   string
	// Inputs and Outputs are the total channel counts exposed to the outer
	// wrapper. Hosted has no bus vocabulary: VST3 auxiliary / sidechain and
	// event buses are flattened into this single layout, so the wrapper
	// cannot pass the per-bus distinction to its host.
	Inputs       int
	Outputs      int
	IsInstrument bool
}

// ParamInfo is the format-independent parameter description used by the
// wrapper formats. Values are normalized to [0, 1].
type ParamInfo struct {
	// ID is the stable parameter identifier used by VST3 and CLAP. It is 0
	// for VST2 plugins, which identify parameters by index.
	ID      uint32
	Name    string
	Short   string
	Unit    string
	Value   float32
	Default float32
	// StepCount is the number of discrete steps, or 0 for a continuous
	// parameter.
	StepCount int32
	// Flags is the raw format-specific flag word.
	Flags int32
	// Switch, IntegerRange and FloatSteps mirror the VST2
	// VstParameterProperties flags.
	Switch       bool
	IntegerRange bool
	MinInteger   int32
	MaxInteger   int32
	FloatSteps   bool
	Step         float32
	LargeStep    float32
	ReadOnly     bool
	Automatable  bool
	// ProgramChange reports whether the parameter selects a program of the
	// inner plugin's program list. VST2 and CLAP do not expose this flag.
	ProgramChange bool
}

// Hosted is one VST2, VST3 or CLAP plugin loaded inside a wrapper plugin.
//
// Parameter values are normalized to [0, 1]. Process methods receive and
// return flat channel slices in plugin order. Implementations must tolerate
// buffers that are larger than frames.
type Hosted interface {
	Describe() Description

	// SetCallbacks updates the host hooks used by the inner plugin. It is
	// used when the first wrapper instance adopts the host opened while the
	// factory was queried.
	SetCallbacks(Callbacks)

	NumParams() int
	ParamInfo(index int) ParamInfo
	ParamValue(index int) float32
	SetParamValue(index int, value float32)
	ParamDisplay(index int) string
	ParamDisplayAt(index int, value float32) string
	ParamLabel(index int) string
	ParamName(index int) string
	CanAutomate(index int) bool

	// Program returns the current program index. It returns 0 when the
	// inner format cannot report one, for example a VST3 program list
	// without a program change parameter. The wrapper formats cannot
	// represent "unknown", so 0 is also what they expose in that case.
	NumPrograms() int
	Program() int
	SetProgram(index int)
	ProgramName(index int) string
	CurrentProgramName() string
	SetCurrentProgramName(name string)

	CanReceiveMIDI() bool
	CanSendMIDI() bool

	// GetChunk returns the format-specific state, or nil when the plugin
	// does not expose state to this host. It is the legacy chunk API used by
	// the VST2 wrapper's effGetChunk. New code should prefer State, which
	// carries complete VST3 and CLAP state.
	GetChunk(isProgram bool) []byte
	SetChunk(data []byte, isProgram bool) error

	// State returns the complete inner plugin state. VST2 packs the bank and
	// program chunks, VST3 packs the component and controller state, and CLAP
	// returns the clap.state stream. The bytes are opaque to the wrapper.
	State() ([]byte, error)
	SetState(data []byte) error
	CanSaveState() bool
	CanRestoreState() bool

	// Latency and Tail report the inner plugin's processing delay and tail in
	// samples. ok is false when the format or plugin does not expose the
	// value. A zero value with ok true means "no latency" or "no tail", and
	// InfiniteTail with ok true means an unbounded tail.
	Latency() (samples int, ok bool)
	Tail() (samples int, ok bool)

	// SetTimeInfo supplies the transport for the next process calls. VST2
	// uses it directly, VST3 and CLAP convert it to their process context.
	// A nil value clears the transport. It is called from the audio thread
	// and must not block on the main thread.
	SetTimeInfo(info *vst2.TimeInfo)

	// TakeOutputParameterChanges returns and clears the parameter automation
	// emitted by the most recent process call. It is called from the audio
	// thread and must not block on the main thread.
	TakeOutputParameterChanges() []ParamChange

	SupportsDouble() bool
	SetSampleRate(rate float64)
	SetBlockSize(frames int)
	Resume() error
	Suspend()

	ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error)
	ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error)

	HasEditor() bool
	EditorRect() (width, height int, ok bool)
	EditorCanResize() bool
	CheckEditorSize(width, height int) (int, int, bool)
	SetEditorSize(width, height int) error
	OpenEditor(parent uintptr) error
	CloseEditor()
	EditorIdle()

	Close() error
}

// Callbacks are the wrapper's host-side hooks used by the inner plugin. A nil
// function is treated as an unsupported host feature.
type Callbacks struct {
	// TimeInfo is used by VST2 inner plugins. The returned pointer must
	// remain valid until the next call.
	TimeInfo      func(flags vst2.TimeInfoFlag) *vst2.TimeInfo
	Automate      func(index int32, value float32)
	BeginEdit     func(index int32)
	EndEdit       func(index int32)
	UpdateDisplay func()
	NeedIdle      func()
	Idle          func()
	SizeWindow    func(width, height int)
	// ForwardHost handles VST2 audioMaster requests the wrapper wants to
	// pass through to its own host. It is only used by VST2 inner plugins.
	ForwardHost func(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) (int64, bool)
}

// OpenOptions controls how an inner plugin is opened.
type OpenOptions struct {
	SampleRate float64
	BlockSize  int
	Debug      func(string)
	Logger     *log.Logger
	Callbacks  Callbacks
}

// Config selects the plugin hosted by the wrapper.
type Config struct {
	Plugin   string
	PluginID string
	Name     string
	Vendor   string
	Product  string
}

// Open loads the inner plugin selected by cfg. An empty plugin path returns a
// pass-through plugin so the wrapper stays loadable.
func Open(cfg Config, opts OpenOptions) (Hosted, error) {
	if strings.TrimSpace(cfg.Plugin) == "" {
		return NewNull(""), nil
	}
	format, err := detectFormat(cfg.Plugin)
	if err != nil {
		return nil, err
	}
	switch format {
	case formatCLAP:
		return openCLAPHosted(cfg.Plugin, cfg.PluginID, opts)
	case formatVST3:
		return openVST3Hosted(cfg.Plugin, cfg.PluginID, opts)
	default:
		return openVST2Hosted(cfg.Plugin, opts)
	}
}

// OpenVST2 opens a VST2 plugin without running format detection.
func OpenVST2(path string, opts OpenOptions) (Hosted, error) {
	return openVST2Hosted(path, opts)
}

// OpenVST3 opens a VST3 plugin without running format detection.
func OpenVST3(path, pluginID string, opts OpenOptions) (Hosted, error) {
	return openVST3Hosted(path, pluginID, opts)
}

// OpenCLAP opens a CLAP plugin without running format detection.
func OpenCLAP(path, pluginID string, opts OpenOptions) (Hosted, error) {
	return openCLAPHosted(path, pluginID, opts)
}

type hostedFormat int

const (
	formatVST2 hostedFormat = iota
	formatVST3
	formatCLAP
)

// detectFormat mirrors runtime/jack: extensions are authoritative, and other
// files are checked for the VST2, CLAP and VST3 entry points in that order.
func detectFormat(path string) (hostedFormat, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".clap" {
		if err := clap.Preflight(path); err != nil {
			return 0, fmt.Errorf("CLAP plugin: %w", err)
		}
		return formatCLAP, nil
	}
	if ext == ".vst3" {
		if err := vst3host.Preflight(path); err != nil {
			return 0, fmt.Errorf("VST3 plugin: %w", err)
		}
		return formatVST3, nil
	}
	vst2Err := vst2host.Preflight(path)
	if vst2Err == nil {
		return formatVST2, nil
	}
	clapErr := clap.Preflight(path)
	if clapErr == nil {
		return formatCLAP, nil
	}
	vst3Err := vst3host.Preflight(path)
	if vst3Err == nil {
		return formatVST3, nil
	}
	return 0, fmt.Errorf("not a VST2, VST3 or CLAP plugin: %v; %v; %v", vst2Err, clapErr, vst3Err)
}

// ProbeDescription reads the identity of the selected inner plugin without
// keeping an instance loaded. It is used by the wrapper factories, which must
// report a class name before the host creates an instance.
func ProbeDescription(cfg Config, opts OpenOptions) (Description, error) {
	if strings.TrimSpace(cfg.Plugin) == "" {
		return NewNull("").Describe(), nil
	}
	format, err := detectFormat(cfg.Plugin)
	if err != nil {
		return Description{}, err
	}
	var desc Description
	switch format {
	case formatCLAP:
		infos, probeErr := clap.ProbeWith(cfg.Plugin, clap.Options{Debug: opts.Debug})
		if len(infos) == 0 {
			if probeErr != nil {
				return Description{}, probeErr
			}
			return Description{}, fmt.Errorf("CLAP plugin exposes no plugins")
		}
		info, selectErr := selectCLAPInfo(infos, cfg.PluginID)
		if selectErr != nil {
			return Description{}, selectErr
		}
		desc = Description{
			Name:         info.PluginName,
			Vendor:       info.Vendor,
			Product:      info.PluginName,
			Version:      VersionNumber(info.Version),
			VersionText:  info.Version,
			UniqueID:     UniqueIDFor(info.Path, info.Details.ID),
			IsInstrument: info.Kind.IsInstrument(),
		}
		desc.Category = vst2Category(info.Kind)
		if probeErr != nil && desc.Name == "" {
			return Description{}, probeErr
		}
	case formatVST3:
		infos, probeErr := vst3host.ProbeWith(cfg.Plugin, vst3host.Options{
			Debug: opts.Debug,
			// The wrapper is loaded inside the real host process. Some
			// VST3 plugins crash while their controller/component is being
			// terminated, so keep the probe objects alive until exit. The
			// module is kept loaded for the same reason.
			KeepModuleLoaded: true,
			KeepProbeAlive:   true,
		})
		if len(infos) == 0 {
			if probeErr != nil {
				return Description{}, probeErr
			}
			return Description{}, fmt.Errorf("VST3 module exposes no audio module classes")
		}
		info, selectErr := selectVST3Info(infos, cfg.PluginID)
		if selectErr != nil {
			return Description{}, selectErr
		}
		desc = Description{
			Name:         info.PluginName,
			Vendor:       info.Vendor,
			Product:      info.PluginName,
			Version:      VersionNumber(info.Version),
			VersionText:  info.Version,
			UniqueID:     UniqueIDFor(info.Path, info.UniqueID),
			Category:     vst2Category(info.Kind),
			Inputs:       info.Inputs,
			Outputs:      info.Outputs,
			IsInstrument: info.Kind.IsInstrument(),
		}
		if probeErr != nil && desc.Name == "" {
			return Description{}, probeErr
		}
	case formatVST2:
		info, probeErr := vst2host.ProbeWith(cfg.Plugin, vst2host.Options{
			Debug: opts.Debug,
		})
		if probeErr != nil {
			return Description{}, probeErr
		}
		desc = Description{
			Name:         info.PluginName,
			Vendor:       info.Vendor,
			Product:      info.ProductName,
			Version:      info.VendorVersion,
			VersionText:  strconv.Itoa(int(info.VendorVersion)),
			UniqueID:     info.UniqueIDValue,
			Category:     int32(info.Category),
			Inputs:       info.Inputs,
			Outputs:      info.Outputs,
			IsInstrument: info.Kind.IsInstrument(),
		}
	}
	desc.SourcePath = cfg.Plugin
	desc.SourceID = cfg.PluginID
	return ApplyConfig(desc, cfg), nil
}

func selectVST3Info(infos []vst3host.Info, pluginID string) (*vst3host.Info, error) {
	if pluginID == "" {
		if len(infos) == 1 {
			return &infos[0], nil
		}
		ids := make([]string, 0, len(infos))
		for i := range infos {
			ids = append(ids, infos[i].UniqueID)
		}
		return nil, fmt.Errorf("VST3 module exposes multiple audio module classes; use plugin-id (%s)",
			strings.Join(ids, ", "))
	}
	for i := range infos {
		if strings.EqualFold(infos[i].UniqueID, pluginID) {
			return &infos[i], nil
		}
	}
	return nil, fmt.Errorf("VST3 class %q not found", pluginID)
}

func selectCLAPInfo(infos []clap.Info, pluginID string) (*clap.Info, error) {
	if pluginID == "" {
		if len(infos) == 1 {
			return &infos[0], nil
		}
		ids := make([]string, 0, len(infos))
		for i := range infos {
			ids = append(ids, infos[i].Details.ID)
		}
		return nil, fmt.Errorf("CLAP library exposes multiple plugins; use plugin-id (%s)",
			strings.Join(ids, ", "))
	}
	for i := range infos {
		if strings.EqualFold(infos[i].Details.ID, pluginID) {
			return &infos[i], nil
		}
	}
	return nil, fmt.Errorf("CLAP plugin %q not found", pluginID)
}

// ApplyConfig applies the wrapper's name/vendor/product overrides.
func ApplyConfig(desc Description, cfg Config) Description {
	if cfg.Name != "" {
		desc.Name = cfg.Name
	}
	if cfg.Vendor != "" {
		desc.Vendor = cfg.Vendor
	}
	if cfg.Product != "" {
		desc.Product = cfg.Product
	}
	if desc.Name == "" {
		desc.Name = "plugwith"
	}
	if desc.Product == "" {
		desc.Product = desc.Name
	}
	if desc.Vendor == "" {
		desc.Vendor = "nyarla"
	}
	if desc.UniqueID == 0 {
		desc.UniqueID = UniqueIDFor(cfg.Plugin, cfg.PluginID, desc.Name)
	}
	if desc.Version == 0 {
		desc.Version = 1000
	}
	if desc.Inputs < 0 {
		desc.Inputs = 0
	}
	if desc.Outputs < 0 {
		desc.Outputs = 0
	}
	return desc
}

// MaxInt returns the larger of a and b.
func MaxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// CopyASCII writes s as a NUL terminated ASCII string to a fixed buffer.
func CopyASCII(dst []byte, s string) {
	if len(dst) == 0 {
		return
	}
	w := 0
	for i := 0; i < len(s) && w < len(dst)-1; i++ {
		c := s[i]
		if c < 32 || c > 126 {
			c = '_'
		}
		dst[w] = c
		w++
	}
	dst[w] = 0
}

// VersionNumber converts a dotted version string into the integer VST2 uses
// for the vendor version. Non-numeric versions get a stable non-zero value.
func VersionNumber(version string) int32 {
	parts := strings.Split(version, ".")
	var value int32
	for i := 0; i < len(parts) && i < 4; i++ {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil || n < 0 {
			continue
		}
		switch i {
		case 0:
			value += int32(n) * 1000
		case 1:
			value += int32(n) * 10
		case 2:
			value += int32(n)
		case 3:
			value += int32(n)
		}
	}
	if value == 0 {
		value = int32(fnv32(version))
	}
	return value
}

// UniqueIDFor returns a stable VST2 unique ID for formats that do not expose
// one. The value is derived from the plugin identity, so two wrappers for the
// same plugin report the same ID and different plugins do not collide.
func UniqueIDFor(parts ...string) int32 {
	return int32(fnv32(strings.Join(parts, "\x00")))
}

func fnv32(value string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(value))
	return h.Sum32()
}

func vst2Category(kind host.Kind) int32 {
	switch kind {
	case host.KindInstrument:
		return 2 // VST2 kPlugCategSynth
	case host.KindAnalysis:
		return 3
	case host.KindMastering:
		return 4
	case host.KindSpacializer:
		return 5
	case host.KindRoomFx:
		return 6
	case host.KindSurroundFx:
		return 7
	case host.KindRestoration:
		return 8
	case host.KindOfflineProcess:
		return 9
	case host.KindShell:
		return 10
	case host.KindGenerator:
		return 11
	default:
		return 1
	}
}
