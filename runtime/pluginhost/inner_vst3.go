package pluginhost

import (
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/lib/vst2"
)

const vst3MaxBlock = 8192

// allVST3RestartFlags is every restartComponent flag the adapter knows. Bits
// outside the mask are logged so a new SDK flag is not silently dropped.
const allVST3RestartFlags = vst3host.RestartReloadComponent |
	vst3host.RestartIOChanged |
	vst3host.RestartParamValuesChanged |
	vst3host.RestartLatencyChanged |
	vst3host.RestartParamTitlesChanged |
	vst3host.RestartMIDICCAssignmentChanged |
	vst3host.RestartNoteExpressionChanged |
	vst3host.RestartIOTitlesChanged |
	vst3host.RestartPrefetchableSupportChanged |
	vst3host.RestartRoutingInfoChanged |
	vst3host.RestartKeyswitchChanged |
	vst3host.RestartParamIDMappingChanged

// vst3Hosted adapts format/vst3.Instance to the Hosted interface.
type vst3Hosted struct {
	inst      *vst3host.Instance
	info      vst3host.Info
	callbacks Callbacks
	logger    *log.Logger
	debug     bool

	mu         sync.Mutex
	sampleRate float64
	blockSize  int
	active     bool
	doubleMode bool
	frames     int
	width      int
	height     int
	editorOpen bool
	// embed performs the XEmbed handshake on the outer host's parent window.
	// The wrapper has no X11 event loop of its own, so the main-thread
	// service pumps it from EditorIdle (X-19).
	embed      *x11.Embedder
	lastRunErr string

	paramIndexes map[uint32]int
	parameters   atomic.Pointer[[]vst3host.Parameter]
	// paramsDirty is set when rebuildParametersLocked replaces the list. The
	// wrapper's main-thread service consumes it to refresh its own snapshot
	// without comparing every descriptor on every tick (X-20).
	paramsDirty    bool
	outputChanges  []ParamChange
	midiEventCache []MIDIEvent

	// fatalErr records a failed reactivation. The plugin is inactive from
	// then on and the adapter keeps reporting the error instead of
	// resuming with silence.
	fatalErr error

	// Program list exposed to the wrapper. Hosted has one flat program
	// list, so the first non-empty VST3 program list is used.
	hasProgramList bool
	programListID  int32
	programCount   int
	programNames   []string
}

// openVST3Hosted creates the inner plugin on the shared main thread and wraps
// it so every later main-thread call is dispatched to the same OS thread.
func openVST3Hosted(path, pluginID string, opts OpenOptions) (Hosted, error) {
	main := pluginMainThread()
	var host *vst3Hosted
	var openErr error
	if err := main.run(func() {
		host, openErr = newVST3Hosted(path, pluginID, opts)
	}); err != nil {
		return nil, err
	}
	if openErr != nil {
		return nil, openErr
	}
	return newMainThreadHosted(host, main, opts.Logger), nil
}

// newVST3Hosted opens the plugin. It must run on a pinned OS thread.
func newVST3Hosted(path, pluginID string, opts OpenOptions) (*vst3Hosted, error) {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	openOpts := vst3host.OpenOptions{
		PluginID:         pluginID,
		KeepModuleLoaded: true,
		KeepLoaded:       opts.KeepLoaded,
	}
	if opts.Debug != nil {
		openOpts.Debug = opts.Debug
	}
	inst, err := vst3host.Open(path, openOpts)
	if err != nil {
		return nil, err
	}
	if !inst.SupportsFloat() && !inst.SupportsDouble() {
		_ = inst.Close()
		return nil, fmt.Errorf("plugin does not support float32 or float64 processing")
	}
	a := &vst3Hosted{
		inst:       inst,
		info:       inst.Info,
		callbacks:  opts.Callbacks,
		logger:     logger,
		debug:      opts.Debug != nil,
		sampleRate: 44100,
		blockSize:  512,
		doubleMode: !inst.SupportsFloat() && inst.SupportsDouble(),
	}
	a.width, a.height = 320, 240
	if width, height, ok := inst.ViewSize(); ok {
		a.width, a.height = width, height
	}
	// Cache the parameter descriptors on the main thread. The audio thread
	// uses them for parameter writes and automation mapping without entering
	// the controller (X-31).
	a.rebuildParametersLocked()
	a.buildParamIndexesLocked()
	a.buildProgramCacheLocked()
	return a, nil
}

func (a *vst3Hosted) SetCallbacks(callbacks Callbacks) {
	a.callbacks = callbacks
}

func (a *vst3Hosted) Describe() Description {
	name := a.info.PluginName
	return Description{
		Name:        name,
		Vendor:      a.info.Vendor,
		Product:     name,
		Version:     VersionNumber(a.info.Version),
		VersionText: a.info.Version,
		// Prefer the VST3 class ID so moving the bundle does not change the
		// wrapper's VST2 unique ID (X-13). The path is only a fallback.
		UniqueID:     FallbackUniqueID(a.info.UniqueID, name, a.info.Path),
		Category:     vst2Category(a.info.Kind),
		Inputs:       a.inst.AudioInputs(),
		Outputs:      a.inst.AudioOutputs(),
		IsInstrument: a.info.Kind.IsInstrument(),
	}
}

func (a *vst3Hosted) NumParams() int {
	if len(a.info.Parameters) > 0 {
		return len(a.info.Parameters)
	}
	if parameters := a.parameters.Load(); parameters != nil {
		return len(*parameters)
	}
	return 0
}

// rebuildParametersLocked re-reads the controller parameter list. It must run
// on the plugin main thread.
func (a *vst3Hosted) rebuildParametersLocked() {
	a.paramsDirty = true
	count := a.inst.ParameterCount()
	if count < 0 {
		count = 0
	}
	if count > 4096 {
		count = 4096
	}
	parameters := make([]vst3host.Parameter, 0, count)
	for index := 0; index < count; index++ {
		if parameter, ok := a.inst.Parameter(index); ok {
			parameters = append(parameters, parameter)
		}
	}
	a.parameters.Store(&parameters)
}

// TakeParamTableDirty reports and clears a parameter-list change made by a
// restartComponent request or a state restore. It implements
// paramTableDirtyReporter for the main-thread service.
func (a *vst3Hosted) TakeParamTableDirty() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	dirty := a.paramsDirty
	a.paramsDirty = false
	return dirty
}

// parameterMeta returns the cached descriptor for a parameter. The wrapper
// caches the list collected when the instance was opened so setParameter and
// getParameter do not have to format display strings on the audio thread.
func (a *vst3Hosted) parameterMeta(index int) (vst3host.Parameter, bool) {
	if index < 0 {
		return vst3host.Parameter{}, false
	}
	if index < len(a.info.Parameters) {
		return a.info.Parameters[index], true
	}
	if parameters := a.parameters.Load(); parameters != nil && index < len(*parameters) {
		return (*parameters)[index], true
	}
	return vst3host.Parameter{}, false
}

func (a *vst3Hosted) ParamInfo(index int) ParamInfo {
	parameter, ok := a.parameterMeta(index)
	if !ok {
		return ParamInfo{}
	}
	p := ParamInfo{
		ID:            parameter.ID,
		Name:          parameter.Name,
		Short:         parameter.ShortName,
		Unit:          parameter.Unit,
		Value:         a.ParamValue(index),
		Default:       float32(parameter.DefaultValue),
		StepCount:     parameter.StepCount,
		Flags:         parameter.Flags,
		Automatable:   parameter.CanAutomate(),
		ReadOnly:      parameter.ReadOnly(),
		ProgramChange: parameter.IsProgramChange(),
	}
	if parameter.StepCount > 0 {
		p.IntegerRange = true
		p.MinInteger = 0
		p.MaxInteger = parameter.StepCount
		p.Switch = parameter.StepCount == 1
	}
	return p
}

func (a *vst3Hosted) ParamValue(index int) float32 {
	parameter, ok := a.parameterMeta(index)
	if !ok {
		return 0
	}
	if value, ok := a.inst.ParameterValue(parameter.ID); ok {
		return float32(value)
	}
	return float32(parameter.Value)
}

func (a *vst3Hosted) SetParamValue(index int, value float32) {
	parameter, ok := a.parameterMeta(index)
	if !ok || parameter.ReadOnly() {
		return
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	a.inst.SetParameterValue(parameter.ID, float64(value))
}

func (a *vst3Hosted) ParamDisplay(index int) string {
	parameter, ok := a.parameterMeta(index)
	if !ok {
		return ""
	}
	return a.inst.ParameterString(parameter.ID, float64(a.ParamValue(index)))
}

func (a *vst3Hosted) ParamLabel(index int) string {
	if parameter, ok := a.parameterMeta(index); ok {
		return parameter.Unit
	}
	return ""
}

func (a *vst3Hosted) ParamName(index int) string {
	if parameter, ok := a.parameterMeta(index); ok {
		return parameter.Name
	}
	return ""
}

func (a *vst3Hosted) CanAutomate(index int) bool {
	if parameter, ok := a.parameterMeta(index); ok {
		return parameter.CanAutomate()
	}
	return false
}

// buildProgramCacheLocked caches the program list exposed to the wrapper.
// Hosted has a single flat program list while VST3 can expose several, so the
// first non-empty list wins. The list IDs are not exposed by Hosted; the
// cached programListID is used for every program call.
func (a *vst3Hosted) buildProgramCacheLocked() {
	a.hasProgramList = false
	a.programListID = 0
	a.programCount = 0
	a.programNames = nil
	for _, list := range a.inst.ProgramLists() {
		if list.Count <= 0 {
			continue
		}
		names := a.inst.ProgramNames(list.ID)
		count := list.Count
		// ProgramNames returns one entry per program the bridge could read.
		// Use its length when it is lower than the reported count so a plugin
		// that lies about its program count cannot index past the names.
		if len(names) > 0 && len(names) < count {
			count = len(names)
		}
		if count <= 0 {
			continue
		}
		a.hasProgramList = true
		a.programListID = list.ID
		a.programCount = count
		a.programNames = append([]string(nil), names...)
		return
	}
}

func (a *vst3Hosted) NumPrograms() int {
	if !a.hasProgramList {
		return 0
	}
	return a.programCount
}

func (a *vst3Hosted) Program() int {
	if !a.hasProgramList {
		return 0
	}
	index, ok := a.inst.CurrentProgram(a.programListID)
	if !ok || index < 0 || index >= a.programCount {
		return 0
	}
	return index
}

func (a *vst3Hosted) SetProgram(index int) {
	if !a.hasProgramList {
		return
	}
	a.inst.SetProgram(a.programListID, index)
}

func (a *vst3Hosted) ProgramName(index int) string {
	if !a.hasProgramList || index < 0 || index >= a.programCount || index >= len(a.programNames) {
		return ""
	}
	return a.programNames[index]
}

func (a *vst3Hosted) CurrentProgramName() string {
	return a.ProgramName(a.Program())
}

// SetCurrentProgramName has no VST3 equivalent. Program names are defined by
// the plugin's program list and cannot be renamed by the host.
func (a *vst3Hosted) SetCurrentProgramName(name string) {}

func (a *vst3Hosted) CanReceiveMIDI() bool { return a.inst.HasMIDIInput() }
func (a *vst3Hosted) CanSendMIDI() bool    { return a.inst.HasMIDIOutput() }

// GetChunk keeps the legacy chunk path working for the wrappers. It returns
// the same complete state as State because VST3 has no bank/program split.
func (a *vst3Hosted) GetChunk(isProgram bool) []byte {
	data, err := a.State()
	if err != nil {
		if a.debug {
			a.logger.Printf("cannot read VST3 state: %v", err)
		}
		return nil
	}
	return data
}

func (a *vst3Hosted) SetChunk(data []byte, isProgram bool) error {
	return a.SetState(data)
}

func (a *vst3Hosted) State() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, err := a.inst.State()
	if err != nil {
		return nil, err
	}
	return encodeVST3State(hostedVST3State{
		Component:  state.Component,
		Controller: state.Controller,
	})
}

func (a *vst3Hosted) SetState(data []byte) error {
	state, err := decodeVST3State(data)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStateFormat, err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil {
		return fmt.Errorf("VST3 instance is closed")
	}
	if err := a.inst.SetState(vst3host.State{
		Component:  state.Component,
		Controller: state.Controller,
	}); err != nil {
		return err
	}
	// The restored state replaces any automation that was queued for the
	// next process call. A controller state may also restore a different
	// parameter list.
	a.outputChanges = nil
	a.rebuildParametersLocked()
	a.buildParamIndexesLocked()
	return nil
}

func (a *vst3Hosted) CanSaveState() bool    { return true }
func (a *vst3Hosted) CanRestoreState() bool { return true }

func (a *vst3Hosted) Latency() (int, bool) {
	if a == nil || a.info.LatencySamples == nil {
		return 0, false
	}
	return samplesToInt(*a.info.LatencySamples), true
}

func (a *vst3Hosted) Tail() (int, bool) {
	if a == nil || a.info.TailSamples == nil {
		return 0, false
	}
	value := *a.info.TailSamples
	if value == ^uint32(0) {
		// Vst::kInfiniteTail. kNoTail is zero, so it is handled by the
		// ordinary finite path below.
		return InfiniteTail, true
	}
	return samplesToInt(value), true
}

func (a *vst3Hosted) SetTimeInfo(info *vst2.TimeInfo) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil {
		return
	}
	if info == nil {
		a.inst.ClearProcessContext()
		return
	}
	a.inst.SetProcessContext(vst3ProcessContextFromTimeInfo(info))
}

func (a *vst3Hosted) TakeOutputParameterChanges() []ParamChange {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.outputChanges) == 0 {
		return nil
	}
	// Hand over the internal slice and clear its length. Callers consume it
	// synchronously after process, before the next block overwrites it, so a
	// per-block copy is unnecessary (X-06).
	out := a.outputChanges
	a.outputChanges = a.outputChanges[:0]
	return out
}

// collectOutputChangesLocked copies the automation from the last process
// call and maps each stable parameter ID to the wrapper's index.
func (a *vst3Hosted) collectOutputChangesLocked() {
	changes := a.inst.OutputParameterChanges()
	if len(changes) == 0 {
		a.outputChanges = a.outputChanges[:0]
		return
	}
	out := a.outputChanges[:0]
	for _, change := range changes {
		value := change.Value
		if value < 0 {
			value = 0
		}
		if value > 1 {
			value = 1
		}
		out = append(out, ParamChange{
			Index: a.paramIndexLocked(change.ID),
			ID:    change.ID,
			Frame: int32(change.SampleOffset),
			Value: float32(value),
		})
	}
	a.outputChanges = out
}

func (a *vst3Hosted) paramIndexLocked(id uint32) int {
	if a.paramIndexes == nil {
		a.buildParamIndexesLocked()
	}
	if index, ok := a.paramIndexes[id]; ok {
		return index
	}
	// A controller may have added parameters since the cache was built.
	a.buildParamIndexesLocked()
	if index, ok := a.paramIndexes[id]; ok {
		return index
	}
	return -1
}

func (a *vst3Hosted) buildParamIndexesLocked() {
	count := a.NumParams()
	indexes := make(map[uint32]int, count)
	for index := 0; index < count; index++ {
		if parameter, ok := a.parameterMeta(index); ok {
			indexes[parameter.ID] = index
		}
	}
	a.paramIndexes = indexes
}

func (a *vst3Hosted) SupportsDouble() bool {
	return a.inst.SupportsDouble() || a.inst.SupportsFloat()
}

func (a *vst3Hosted) SetSampleRate(rate float64) {
	if rate <= 0 {
		return
	}
	a.mu.Lock()
	oldRate, oldBlockSize := a.sampleRate, a.blockSize
	a.sampleRate = rate
	a.reconfigureLocked(oldRate, oldBlockSize)
	a.mu.Unlock()
}

func (a *vst3Hosted) SetBlockSize(frames int) {
	if frames <= 0 {
		return
	}
	a.mu.Lock()
	oldRate, oldBlockSize := a.sampleRate, a.blockSize
	a.blockSize = frames
	a.reconfigureLocked(oldRate, oldBlockSize)
	a.mu.Unlock()
}

func (a *vst3Hosted) Resume() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fatalErr != nil {
		return a.fatalErr
	}
	return a.activateLocked()
}

func (a *vst3Hosted) Suspend() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active {
		a.inst.Deactivate()
		a.active = false
	}
}

// failLocked records a failed reactivation. The error is sticky: Resume keeps
// failing and Process returns the error instead of silence until the wrapper
// is reloaded.
func (a *vst3Hosted) failLocked(err error) {
	if a.fatalErr != nil {
		return
	}
	a.fatalErr = err
	a.logger.Printf("inner VST3 plugin stopped: %v; processing will not resume until the wrapper is reloaded", err)
}

func (a *vst3Hosted) reconfigureLocked(oldRate float64, oldBlockSize int) {
	if !a.active {
		return
	}
	a.inst.Deactivate()
	a.active = false
	if err := a.activateLocked(); err != nil {
		reactivateErr := fmt.Errorf("cannot reactivate the VST3 plugin: %w", err)
		newRate, newBlockSize := a.sampleRate, a.blockSize
		changed := oldRate > 0 && oldBlockSize > 0 && (oldRate != newRate || oldBlockSize != newBlockSize)
		if changed {
			// Roll back to the previous setup once. A plugin that rejected
			// the new rate or block size usually still accepts the old one.
			a.sampleRate, a.blockSize = oldRate, oldBlockSize
			if retryErr := a.activateLocked(); retryErr != nil {
				a.sampleRate, a.blockSize = newRate, newBlockSize
				a.failLocked(fmt.Errorf("%v; cannot restore %v Hz / %d frames: %w",
					reactivateErr, oldRate, oldBlockSize, retryErr))
				return
			}
			a.logger.Printf("%v; continuing with %v Hz / %d frames",
				reactivateErr, oldRate, oldBlockSize)
			return
		}
		a.failLocked(reactivateErr)
	}
}

func (a *vst3Hosted) activateLocked() error {
	maxFrames := a.blockSize
	if maxFrames < vst3MaxBlock {
		maxFrames = vst3MaxBlock
	}
	if maxFrames <= 0 {
		maxFrames = vst3MaxBlock
	}
	a.frames = maxFrames
	if err := a.inst.Activate(a.sampleRate, maxFrames, a.doubleMode); err != nil {
		return err
	}
	a.active = true
	return nil
}

func (a *vst3Hosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if frames <= 0 {
		return nil, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.outputChanges = a.outputChanges[:0]
	if !a.active {
		if a.fatalErr != nil {
			return nil, a.fatalErr
		}
		return nil, nil
	}
	if !a.doubleMode {
		out, err := a.inst.ProcessFloat(frames, inputs, outputs, vst3Events(events))
		a.collectOutputChangesLocked()
		return a.midiEvents(out), err
	}

	doubleIn := make([][]float64, len(inputs))
	for ch := range inputs {
		doubleIn[ch] = make([]float64, frames)
		for i := 0; i < frames && i < len(inputs[ch]); i++ {
			doubleIn[ch][i] = float64(inputs[ch][i])
		}
	}
	doubleOut := make([][]float64, len(outputs))
	for ch := range outputs {
		doubleOut[ch] = make([]float64, frames)
	}
	out, err := a.inst.ProcessDouble(frames, doubleIn, doubleOut, vst3Events(events))
	a.collectOutputChangesLocked()
	for ch := range outputs {
		for i := 0; i < frames && i < len(outputs[ch]); i++ {
			outputs[ch][i] = float32(doubleOut[ch][i])
		}
	}
	return a.midiEvents(out), err
}

func (a *vst3Hosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if frames <= 0 {
		return nil, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.outputChanges = a.outputChanges[:0]
	if !a.active {
		if a.fatalErr != nil {
			return nil, a.fatalErr
		}
		return nil, nil
	}
	if a.doubleMode {
		out, err := a.inst.ProcessDouble(frames, inputs, outputs, vst3Events(events))
		a.collectOutputChangesLocked()
		return a.midiEvents(out), err
	}

	floatIn := make([][]float32, len(inputs))
	for ch := range inputs {
		floatIn[ch] = make([]float32, frames)
		for i := 0; i < frames && i < len(inputs[ch]); i++ {
			floatIn[ch][i] = float32(inputs[ch][i])
		}
	}
	floatOut := make([][]float32, len(outputs))
	for ch := range outputs {
		floatOut[ch] = make([]float32, frames)
	}
	out, err := a.inst.ProcessFloat(frames, floatIn, floatOut, vst3Events(events))
	a.collectOutputChangesLocked()
	for ch := range outputs {
		for i := 0; i < frames && i < len(outputs[ch]); i++ {
			outputs[ch][i] = float64(floatOut[ch][i])
		}
	}
	return a.midiEvents(out), err
}

func vst3Events(events []MIDIEvent) []vst3host.MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]vst3host.MIDIEvent, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		frame := event.Frame
		if frame < 0 {
			frame = 0
		}
		out = append(out, vst3host.MIDIEvent{Frame: uint32(frame), Data: event.Data})
	}
	return out
}

func (a *vst3Hosted) midiEvents(events []vst3host.MIDIEvent) []MIDIEvent {
	a.midiEventCache = a.midiEventCache[:0]
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		a.midiEventCache = append(a.midiEventCache, MIDIEvent{Frame: int32(event.Frame), Data: event.Data})
	}
	return a.midiEventCache
}

func (a *vst3Hosted) ParamDisplayAt(index int, value float32) string {
	parameter, ok := a.parameterMeta(index)
	if !ok {
		return ""
	}
	return a.inst.ParameterString(parameter.ID, float64(value))
}

func (a *vst3Hosted) HasEditor() bool { return a.inst.HasEditor() }

func (a *vst3Hosted) EditorCanResize() bool { return a.inst.ViewCanResize() }

func (a *vst3Hosted) CheckEditorSize(width, height int) (int, int, bool) {
	return a.inst.CheckViewSize(width, height)
}

func (a *vst3Hosted) SetEditorSize(width, height int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.editorOpen {
		return nil
	}
	if err := a.inst.OnViewSize(width, height); err != nil {
		return err
	}
	a.width, a.height = width, height
	return nil
}

func (a *vst3Hosted) EditorRect() (width, height int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if currentWidth, currentHeight, valid := a.inst.ViewSize(); valid {
		a.width, a.height = currentWidth, currentHeight
	}
	return a.width, a.height, a.width > 0 && a.height > 0
}

func (a *vst3Hosted) OpenEditor(parent uintptr) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.editorOpen {
		return nil
	}
	if err := a.inst.CreateView(); err != nil {
		return err
	}
	width, height, ok := a.inst.ViewSize()
	if !ok {
		width, height = a.width, a.height
	}
	a.width, a.height = width, height
	if err := a.inst.AttachView(parent); err != nil {
		a.inst.DestroyView()
		return err
	}
	a.editorOpen = true
	a.openEmbedLocked(parent)
	if a.callbacks.SizeWindow != nil {
		a.callbacks.SizeWindow(a.width, a.height)
	}
	return nil
}

func (a *vst3Hosted) CloseEditor() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeEditorLocked()
}

func (a *vst3Hosted) closeEditorLocked() {
	a.closeEmbedLocked()
	if !a.editorOpen {
		return
	}
	a.inst.DetachView()
	a.inst.DestroyView()
	a.editorOpen = false
}

// openEmbedLocked starts the XEmbed handshake for the outer host's parent.
// It is best-effort: an unavailable DISPLAY or a rejected connection must not
// fail the editor open, only leave the plugin window unmapped (X-19).
func (a *vst3Hosted) openEmbedLocked(parent uintptr) {
	a.closeEmbedLocked()
	if parent == 0 {
		return
	}
	embedder, err := x11.OpenEmbedder(parent, "VST3 editor", a.logger, a.debug)
	if err != nil {
		if a.debug {
			a.logger.Printf("cannot start XEmbed for the VST3 editor: %v", err)
		}
		return
	}
	embedder.Embed()
	a.embed = embedder
}

func (a *vst3Hosted) closeEmbedLocked() {
	if a.embed == nil {
		return
	}
	if err := a.embed.Close(); err != nil && a.debug {
		a.logger.Printf("cannot close the VST3 editor X11 connection: %v", err)
	}
	a.embed = nil
}

func (a *vst3Hosted) EditorIdle() {
	a.mu.Lock()
	updateDisplay := false
	defer func() {
		a.mu.Unlock()
		if updateDisplay && a.callbacks.UpdateDisplay != nil {
			a.callbacks.UpdateDisplay()
		}
	}()
	if a.inst == nil {
		return
	}
	if a.handleRestartFlagsLocked() {
		updateDisplay = true
	}
	if !a.editorOpen {
		return
	}
	a.dispatchRunLoopLocked()
	for i := 0; i < 8; i++ {
		width, height, ok := a.inst.TakeViewResize()
		if !ok {
			break
		}
		a.width, a.height = width, height
		if err := a.inst.OnViewSize(width, height); err != nil {
			if a.debug {
				a.logger.Printf("VST3 editor rejected resize: %v", err)
			}
		}
		if a.callbacks.SizeWindow != nil {
			a.callbacks.SizeWindow(width, height)
		}
	}
	if a.embed != nil {
		a.embed.Pump()
	}
}

// handleRestartFlagsLocked applies one IComponentHandler::restartComponent
// request by kind. Parameter-only changes rebuild the main-thread caches; IO,
// routing and full reloads also deactivate, re-read the buses and activate
// again. It reports whether the outer host should refresh its parameter
// display.
func (a *vst3Hosted) handleRestartFlagsLocked() bool {
	flags := a.inst.TakeRestartFlags()
	if flags == 0 {
		return false
	}
	if unknown := flags &^ allVST3RestartFlags; unknown != 0 {
		a.logger.Printf("inner VST3 plugin requested an unknown restart flag %#x", unknown)
	}
	if flags&vst3host.RestartMIDICCAssignmentChanged != 0 {
		a.inst.RefreshMidiMapping()
	}
	latencyOnly := flags&vst3host.RestartLatencyChanged != 0 &&
		flags&(vst3host.RestartIOChanged|vst3host.RestartReloadComponent|vst3host.RestartRoutingInfoChanged) == 0
	if latencyOnly {
		latency, tail := a.inst.RefreshLatencyTail()
		a.info.LatencySamples = &latency
		a.info.TailSamples = &tail
	}
	infoRefresh := flags&(vst3host.RestartReloadComponent|vst3host.RestartIOChanged|
		vst3host.RestartIOTitlesChanged|vst3host.RestartPrefetchableSupportChanged|
		vst3host.RestartRoutingInfoChanged) != 0
	paramsChanged := flags&(vst3host.RestartReloadComponent|vst3host.RestartParamValuesChanged|
		vst3host.RestartParamTitlesChanged|vst3host.RestartNoteExpressionChanged|
		vst3host.RestartKeyswitchChanged|vst3host.RestartParamIDMappingChanged) != 0
	if infoRefresh {
		resume := a.active
		if resume || a.inst.IsActive() {
			a.inst.Deactivate()
			a.active = false
		}
		info := a.inst.RefreshInfo()
		if info.Path != "" || info.PluginName != "" {
			a.info = info
		}
		if resume {
			if err := a.activateLocked(); err != nil {
				a.failLocked(fmt.Errorf("cannot reactivate the VST3 plugin after a restart: %w", err))
			}
		}
		if flags&vst3host.RestartIOChanged != 0 || flags&vst3host.RestartRoutingInfoChanged != 0 {
			a.logger.Printf("inner VST3 plugin changed its audio routing; the outer bus layout is fixed until the wrapper is reloaded")
		}
	}
	if paramsChanged || infoRefresh {
		a.rebuildParametersLocked()
		a.buildParamIndexesLocked()
		a.buildProgramCacheLocked()
	}
	return paramsChanged || infoRefresh
}

func (a *vst3Hosted) dispatchRunLoopLocked() {
	fds := a.inst.RunLoopFDs()
	if len(fds) > 0 {
		var set syscall.FdSet
		bitsPerWord := int(unsafe.Sizeof(set.Bits[0]) * 8)
		maxFD := -1
		unique := make(map[int]bool, len(fds))
		for _, fd := range fds {
			if fd < 0 || fd >= len(set.Bits)*bitsPerWord || unique[fd] {
				continue
			}
			unique[fd] = true
			set.Bits[fd/bitsPerWord] |= 1 << (uint(fd) % uint(bitsPerWord))
			if fd > maxFD {
				maxFD = fd
			}
		}
		if maxFD >= 0 {
			timeout := syscall.Timeval{}
			n, err := syscall.Select(maxFD+1, &set, nil, nil, &timeout)
			if err != nil && err != syscall.EINTR {
				if err.Error() != a.lastRunErr {
					a.lastRunErr = err.Error()
					a.logger.Printf("VST3 IRunLoop select failed: %v", err)
				}
			} else if n > 0 {
				a.lastRunErr = ""
				for fd := range unique {
					if set.Bits[fd/bitsPerWord]&(1<<(uint(fd)%uint(bitsPerWord))) != 0 {
						a.inst.DispatchRunLoopFD(fd)
					}
				}
			} else {
				a.lastRunErr = ""
			}
		}
	}
	a.inst.PumpRunLoopTimers()
}

func (a *vst3Hosted) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeEditorLocked()
	if a.active {
		a.inst.Deactivate()
		a.active = false
	}
	if err := a.inst.Close(); err != nil {
		return fmt.Errorf("closing VST3 plugin: %w", err)
	}
	return nil
}
