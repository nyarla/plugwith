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
	"hash/fnv"
	"log"
	"strconv"
	"strings"
	"unsafe"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/internal/wrapperconfig"
	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/logging"
)

// MIDIEvent is a raw MIDI message at a sample offset inside a process block.
//
// PWN-001 maps these events to and from media=midi UDP packets on the shared
// samplePos timeline; Frame is always the offset from the block start.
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
//
// PWN-001 encodes the network parameterId as index:<Hosted index> for VST2 and
// id:<Hosted stable ID> for VST3/CLAP; index is always the 0-based Hosted index.
type ParamInfo struct {
	// ID is the stable parameter identifier used by VST3 and CLAP. It is 0
	// for VST2 plugins, which identify parameters by index.
	ID    uint32
	Name  string
	Short string
	// Unit is the display unit of the value ("dB", "Hz"). CLAP has no unit
	// in clap_param_info, so an inner CLAP parameter leaves it empty instead
	// of putting its module name here (CL-07).
	Unit string
	// Module is the clap_param_info.module of an inner CLAP parameter. It is
	// a display grouping, not a unit, and is empty for VST2 / VST3. VST2 and
	// VST3 hosts have no place for it, so the wrappers do not expose it.
	Module  string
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

// ProcessHost is the audio-processing subset of Hosted shared by all inner
// formats. It gives the wrappers one minimal interface for transport,
// activation, latency/tail and audio processing without the editor, state and
// parameter-table methods (X-09).
type ProcessHost interface {
	Describe() Description

	Latency() (samples int, ok bool)
	Tail() (samples int, ok bool)

	// SetTimeInfo supplies the transport for the next process calls. VST2
	// uses it directly, VST3 and CLAP convert it to their process context.
	// A nil value clears the transport. It is called from the audio thread
	// and must not block on the main thread.
	SetTimeInfo(info *vst2.TimeInfo)

	// TakeOutputParameterChanges returns and clears the parameter automation
	// emitted by the most recent process call. It is called from the audio
	// thread and must not block on the main thread. The returned slice is
	// only valid until the next process call; callers must consume it before
	// then.
	TakeOutputParameterChanges() []ParamChange

	SupportsDouble() bool
	SetSampleRate(rate float64)
	SetBlockSize(frames int)
	Resume() error
	Suspend()

	ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error)
	ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error)
}

// Hosted is one VST2, VST3 or CLAP plugin loaded inside a wrapper plugin.
//
// Parameter values are normalized to [0, 1]. Process methods receive and
// return flat channel slices in plugin order. Implementations must tolerate
// buffers that are larger than frames.
type Hosted interface {
	ProcessHost

	// SetCallbacks updates the host hooks used by the inner plugin. It is
	// used when the first wrapper instance adopts the host opened while the
	// factory was queried.
	SetCallbacks(Callbacks)

	// NumParams, ParamInfo and ParamValue are also called from the audio
	// thread. Implementations must answer from cached data there; the
	// pluginhost dispatcher builds that cache when the plugin is opened.
	NumParams() int
	ParamInfo(index int) ParamInfo
	ParamValue(index int) float32
	// SetParamValue may be called from the audio thread. The pluginhost
	// dispatcher answers it with a deferred write to the shared main thread;
	// implementations do not need to be audio-thread safe themselves.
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

	// HasEditor reports whether the wrapper can create an X11 view for the
	// inner plugin. It is not a "the format has a controller or GUI" flag:
	// VST2 requires effFlagsHasEditor, VST3 probes createView("editor") with
	// X11EmbedWindowID, and CLAP requires clap.gui with an embedded X11
	// windowing API. The format libraries keep their own controller / GUI
	// extension flags separately (X-26).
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
	TimeInfo func(flags vst2.TimeInfoFlag) *vst2.TimeInfo
	// TimeInfoAvailable reports that the wrapper's outer host supplies time
	// info. The VST2 adapter uses it to decide whether the inner host may
	// answer receiveVstTimeInfo and HostGetTime (V2-10). A nil TimeInfo
	// callback with TimeInfoAvailable true means the values arrive through
	// Hosted.SetTimeInfo instead (the VST3 wrapper).
	TimeInfoAvailable bool
	Automate          func(index int32, value float32)
	BeginEdit         func(index int32)
	EndEdit           func(index int32)
	UpdateDisplay     func()
	NeedIdle          func()
	Idle              func()
	SizeWindow        func(width, height int)
	// ForwardHost handles VST2 audioMaster requests the wrapper wants to
	// pass through to its own host. It is only used by VST2 inner plugins.
	ForwardHost func(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) (int64, bool)
}

// Default values used by OpenOptions when a field is zero.
const (
	DefaultSampleRate     = 44100
	DefaultBlockSize      = 512
	DefaultMaxBlockFrames = 8192
)

// OpenOptions controls how an inner plugin is opened.
type OpenOptions struct {
	SampleRate float64
	BlockSize  int
	// MaxBlockFrames is the largest block size the inner CLAP or VST3 plugin
	// is activated for. Larger process blocks are split by the adapter.
	// Zero uses DefaultMaxBlockFrames. It does not affect inner VST2 plugins.
	MaxBlockFrames int
	Debug          func(string)
	// Logger is the legacy standard logger used by callers that have not
	// migrated to Log yet.
	Logger *log.Logger
	// Log is the leveled logger used for wrapper output. When non-nil it
	// takes precedence over Logger.
	Log       *logging.Logger
	Callbacks Callbacks
	// RequirePluginID rejects an empty PluginID when a CLAP module exposes
	// more than one usable plugin. Single-plugin modules still open without
	// an ID. VST3 multi-class modules already require an ID.
	RequirePluginID bool
	// KeepLoaded asks the inner format to leave its shared library or module
	// mapped after Close. The meaning is the same for VST2, VST3 and CLAP
	// (X-22). VST2 skips dlclose, CLAP skips clap_entry.deinit and dlclose,
	// and VST3 skips ModuleExit. The VST3 adapter always keeps its module
	// mapped because ModuleExit and dlclose can crash plugins with live
	// helper threads; KeepLoaded is therefore already true for VST3.
	KeepLoaded bool
}

func (o OpenOptions) withDefaults() OpenOptions {
	if o.SampleRate <= 0 {
		o.SampleRate = DefaultSampleRate
	}
	if o.BlockSize <= 0 {
		o.BlockSize = DefaultBlockSize
	}
	if o.MaxBlockFrames <= 0 {
		o.MaxBlockFrames = DefaultMaxBlockFrames
	}
	return o
}

// Config selects the plugin hosted by the wrapper. It is shared with the
// wrapper configuration loader so both wrappers use one definition (X-10).
type Config = wrapperconfig.Config

// Open loads the inner plugin selected by cfg. An empty plugin path returns a
// pass-through plugin so the wrapper stays loadable.
func Open(cfg Config, opts OpenOptions) (Hosted, error) {
	// Normalize once so format detection, the loader and the description all
	// use one canonical path. Wrappers also normalize the configured path
	// before they record it in a state chunk (X-12).
	cfg.Plugin = NormalizePluginPath(cfg.Plugin)
	if strings.TrimSpace(cfg.Plugin) == "" {
		return NewNull(""), nil
	}
	detected, err := format.Detect(cfg.Plugin)
	if err != nil {
		return nil, err
	}
	switch detected.Format {
	case format.CLAP:
		return openCLAPHosted(cfg.Plugin, cfg.PluginID, opts)
	case format.VST3:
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
		desc.UniqueID = FallbackUniqueID(cfg.PluginID, desc.Name, cfg.Plugin)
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

// VersionNumber converts a dotted version string into the integer VST2 uses
// for the vendor version. The first four numeric components are packed into
// one byte each, keeping the component order of the VST2 0x010203 version code:
// major<<24 | minor<<16 | patch<<8 | build. A three component version leaves
// the low byte zero, so 1.2.13 and 1.3.3 no longer collide (X-13). A version
// that is not a plain one to four component decimal number, or whose
// components do not fit the byte ranges, gets a stable FNV-1a hash instead.
func VersionNumber(version string) int32 {
	if value, ok := packedVersion(version); ok {
		return value
	}
	return stableHash(strings.TrimSpace(version))
}

// packedVersion implements the numeric branch of VersionNumber. It reports
// false when the string contains a non-numeric component, has more than four
// components, or has a component outside the byte range.
func packedVersion(version string) (int32, bool) {
	text := strings.TrimSpace(version)
	if text == "" {
		return 0, false
	}
	parts := strings.Split(text, ".")
	if len(parts) > 4 {
		return 0, false
	}
	var fields [4]uint32
	for index, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return 0, false
		}
		n, err := strconv.ParseUint(part, 10, 8)
		if err != nil {
			return 0, false
		}
		fields[index] = uint32(n)
	}
	// Keep the result positive: the major byte shares the sign bit.
	if fields[0] > 127 {
		return 0, false
	}
	return int32(fields[0]<<24 | fields[1]<<16 | fields[2]<<8 | fields[3]), true
}

// UniqueIDFor returns a stable VST2 unique ID for formats that do not expose
// one. Callers pass the plugin's own identifiers first and the file path last:
// a plugin that reports a stable VST3 class ID or CLAP ID keeps its wrapper
// ID when the library moves (X-13).
//
// The result is never zero, because VST2 treats zero as "no unique ID".
func UniqueIDFor(parts ...string) int32 {
	return stableHash(strings.Join(parts, "\x00"))
}

// FallbackUniqueID derives the wrapper's VST2 unique ID from the plugin's own
// identifiers. stableID is the VST3 class ID, CLAP ID or a similar value; name
// is the display name the format reports. The path is used only when neither
// of those exists, so moving a plugin does not change the host's ID (X-13).
func FallbackUniqueID(stableID, name, path string) int32 {
	parts := make([]string, 0, 2)
	if id := strings.TrimSpace(stableID); id != "" {
		parts = append(parts, id)
	}
	if name != "" {
		parts = append(parts, name)
	}
	if len(parts) == 0 {
		parts = append(parts, path)
	}
	return UniqueIDFor(parts...)
}

// stableHash returns a non-zero FNV-1a value. The FNV offset basis is used
// when the hash folds to zero so the caller cannot accidentally publish a
// zero ID.
func stableHash(value string) int32 {
	return normalizeHash(fnv32(value))
}

// normalizeHash maps a zero hash to the FNV offset basis so callers never
// publish zero as a unique ID or vendor version. It is separate from
// stableHash so the zero case can be tested without finding an FNV preimage.
func normalizeHash(result uint32) int32 {
	if result == 0 {
		result = 0x811c9dc5
	}
	return int32(result)
}

func fnv32(value string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(value))
	return h.Sum32()
}

func vst2Category(kind host.Kind) int32 {
	switch kind {
	case host.KindEffect:
		return int32(vst2.PluginCategoryEffect)
	case host.KindInstrument:
		return int32(vst2.PluginCategorySynth)
	case host.KindAnalysis:
		return int32(vst2.PluginCategoryAnalysis)
	case host.KindMastering:
		return int32(vst2.PluginCategoryMastering)
	case host.KindSpacializer:
		return int32(vst2.PluginCategorySpacializer)
	case host.KindRoomFx:
		return int32(vst2.PluginCategoryRoomFx)
	case host.KindSurroundFx:
		return int32(vst2.PluginCategorySurroundFx)
	case host.KindRestoration:
		return int32(vst2.PluginCategoryRestoration)
	case host.KindOfflineProcess:
		return int32(vst2.PluginCategoryOfflineProcess)
	case host.KindShell:
		return int32(vst2.PluginCategoryShell)
	case host.KindGenerator:
		return int32(vst2.PluginCategoryGenerator)
	default:
		// An unknown kind must not be published as a VST2 effect (X-25).
		return int32(vst2.PluginCategoryUnknown)
	}
}
