package pluginhost

import (
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyarla/plugwith/format/clap"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/lib/vst2"
)

const clapMaxBlock = 8192

// clapAudioStopTimeout bounds how long Suspend waits for the outer host's
// audio thread to run stop_processing. The plugin gets that long to observe
// the stop request in a process callback; afterwards the adapter delivers the
// call from a dedicated audio-thread marked OS thread. It is a variable only
// so tests can widen the handshake window.
var clapAudioStopTimeout = 20 * time.Millisecond

// clapHosted adapts format/clap.Instance to the Hosted interface.
type clapHosted struct {
	inst      *clap.Instance
	callbacks Callbacks
	logger    *log.Logger
	debug     bool

	mu          sync.Mutex
	sampleRate  float64
	blockSize   int
	active      bool
	width       int
	height      int
	editorOpen  bool
	editorShown bool
	// embed performs the XEmbed handshake on the outer host's parent window.
	// The wrapper has no X11 event loop of its own, so the main-thread
	// service pumps it from EditorIdle (X-19).
	embed       *x11.Embedder
	showPending bool
	showRetryAt time.Time
	params      atomic.Pointer[[]clap.ParamInfo]
	paramIDs    map[uint32]int
	// paramsDirty is set when rebuildParamsLocked replaces the list. The
	// wrapper's main-thread service consumes it to refresh its own snapshot
	// without comparing every descriptor on every tick (X-20).
	paramsDirty bool
	// pendingValues/pendingFlags replace the old map so an audio-thread
	// QueueParamValue write never allocates. Both are sized to the cached
	// parameter list and protected by mu.
	pendingValues []float32
	pendingFlags  []bool

	// portsDirty records an audio/note port rescan request that arrived
	// while the plugin was active. CLAP allows the host to re-read the port
	// lists, but the wrapper cannot change its outer port layout, so the
	// refresh is deferred until the plugin is deactivated.
	portsDirty bool

	// suspended is set by Suspend before it waits for the audio thread, so
	// a process callback that arrives in between runs stop_processing and
	// returns silence instead of restarting the plugin.
	suspended bool
	stopDone  chan struct{}

	// fatalErr records a failed reactivation. The plugin is inactive from
	// then on and the adapter keeps reporting the error instead of
	// resuming with silence.
	fatalErr error

	outputChanges  []ParamChange
	midiEventCache []MIDIEvent
}

// openCLAPHosted creates the inner plugin on the shared main thread and wraps
// it so every later main-thread call is dispatched to the same OS thread.
func openCLAPHosted(path, pluginID string, opts OpenOptions) (Hosted, error) {
	main := pluginMainThread()
	var host *clapHosted
	var openErr error
	if err := main.run(func() {
		host, openErr = newCLAPHosted(path, pluginID, opts)
	}); err != nil {
		return nil, err
	}
	if openErr != nil {
		return nil, openErr
	}
	return newMainThreadHosted(host, main, opts.Logger), nil
}

// newCLAPHosted opens the plugin. It must run on a pinned OS thread.
func newCLAPHosted(path, pluginID string, opts OpenOptions) (*clapHosted, error) {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	openOpts := clap.OpenOptions{
		PluginID:         pluginID,
		SampleRate:       44100,
		MaxFrames:        clapMaxBlock,
		KeepModuleLoaded: opts.KeepLoaded,
	}
	if opts.Debug != nil {
		openOpts.Debug = opts.Debug
	}
	inst, err := clap.Open(path, openOpts)
	if err != nil {
		return nil, err
	}
	a := &clapHosted{
		inst:       inst,
		callbacks:  opts.Callbacks,
		logger:     logger,
		debug:      opts.Debug != nil,
		sampleRate: 44100,
		blockSize:  512,
		width:      320,
		height:     240,
	}
	if count := inst.ParameterCount(); count > 0 {
		if count > 4096 {
			count = 4096
		}
		params := make([]clap.ParamInfo, 0, count)
		for index := 0; index < count; index++ {
			if info, ok := inst.ParameterInfo(index); ok {
				params = append(params, info)
			}
		}
		a.params.Store(&params)
		a.paramIDs = make(map[uint32]int, len(params))
		for index, info := range params {
			a.paramIDs[info.ID] = index
		}
		a.pendingValues = make([]float32, len(params))
		a.pendingFlags = make([]bool, len(params))
	}
	return a, nil
}

// rebuildParamsLocked re-reads the clap.params list after a rescan request.
// The host keeps using parameter indexes, so pending automation for indexes
// that no longer exist is dropped.
func (a *clapHosted) rebuildParamsLocked() {
	a.paramsDirty = true
	if a.inst == nil {
		return
	}
	// Pending automation is keyed by index. Carry it across the rescan by
	// stable ID so a reordered list does not apply a value to a different
	// parameter.
	oldParams := a.paramList()
	oldValues := a.pendingValues
	oldFlags := a.pendingFlags
	pendingByID := make(map[uint32]float32, len(oldValues))
	for index, value := range oldValues {
		if index < len(oldFlags) && oldFlags[index] && index < len(oldParams) {
			pendingByID[oldParams[index].ID] = value
		}
	}
	count := a.inst.ParameterCount()
	if count > 4096 {
		count = 4096
	}
	if count < 0 {
		count = 0
	}
	params := make([]clap.ParamInfo, 0, count)
	for index := 0; index < count; index++ {
		if info, ok := a.inst.ParameterInfo(index); ok {
			params = append(params, info)
		}
	}
	a.params.Store(&params)
	a.paramIDs = make(map[uint32]int, len(params))
	for index, info := range params {
		a.paramIDs[info.ID] = index
	}
	values := make([]float32, len(params))
	flags := make([]bool, len(params))
	for id, value := range pendingByID {
		if index, ok := a.paramIDs[id]; ok {
			values[index] = value
			flags[index] = true
		}
	}
	a.pendingValues = values
	a.pendingFlags = flags
}

func (a *clapHosted) SetCallbacks(callbacks Callbacks) {
	a.callbacks = callbacks
}

func (a *clapHosted) Describe() Description {
	info := a.inst.Info
	return Description{
		Name:        info.PluginName,
		Vendor:      info.Vendor,
		Product:     info.PluginName,
		Version:     VersionNumber(info.Version),
		VersionText: info.Version,
		// Prefer the CLAP ID so moving the .clap file does not change the
		// wrapper's VST2 unique ID (X-13). The path is only a fallback.
		UniqueID:     FallbackUniqueID(info.Details.ID, info.PluginName, info.Path),
		Category:     vst2Category(info.Kind),
		Inputs:       clapChannelCount(a.inst.AudioInputs()),
		Outputs:      clapChannelCount(a.inst.AudioOutputs()),
		IsInstrument: info.Kind.IsInstrument(),
	}
}

func (a *clapHosted) paramList() []clap.ParamInfo {
	if params := a.params.Load(); params != nil {
		return *params
	}
	return nil
}

func (a *clapHosted) NumParams() int { return len(a.paramList()) }

// clearPendingLocked drops all queued host values. a.mu must be held.
func (a *clapHosted) clearPendingLocked() {
	for index := range a.pendingFlags {
		a.pendingFlags[index] = false
	}
}

func (a *clapHosted) paramInfo(index int) (clap.ParamInfo, bool) {
	if index < 0 {
		return clap.ParamInfo{}, false
	}
	if params := a.paramList(); index < len(params) {
		return params[index], true
	}
	return a.inst.ParameterInfo(index)
}

// TakeParamTableDirty reports and clears a parameter-list change made by a
// rescan. It implements paramTableDirtyReporter for the main-thread service.
func (a *clapHosted) TakeParamTableDirty() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	dirty := a.paramsDirty
	a.paramsDirty = false
	return dirty
}

func (a *clapHosted) ParamInfo(index int) ParamInfo {
	info, ok := a.paramInfo(index)
	if !ok {
		return ParamInfo{}
	}
	p := ParamInfo{
		ID:   info.ID,
		Name: info.Name,
		// CLAP has no unit in its parameter descriptor. The module is a
		// grouping label, so it must not be reported as a unit (CL-07).
		Unit:        "",
		Module:      info.Module,
		Value:       a.ParamValue(index),
		Default:     normalizeCLAP(info, info.Default),
		Flags:       int32(info.Flags),
		Automatable: info.Automatable(),
		ReadOnly:    info.ReadOnly(),
	}
	if info.Stepped() {
		p.IntegerRange = true
		p.MinInteger = int32(info.Min)
		p.MaxInteger = int32(info.Max)
		p.Switch = info.Max-info.Min <= 1
		if info.Max > info.Min {
			p.StepCount = int32(info.Max - info.Min)
		}
	}
	return p
}

func (a *clapHosted) ParamValue(index int) float32 {
	info, ok := a.paramInfo(index)
	if !ok {
		return 0
	}
	a.mu.Lock()
	if index < len(a.pendingFlags) && a.pendingFlags[index] {
		value := a.pendingValues[index]
		a.mu.Unlock()
		return value
	}
	a.mu.Unlock()
	value, ok := a.inst.ParameterValue(info.ID)
	if !ok {
		return normalizeCLAP(info, info.Default)
	}
	return normalizeCLAP(info, value)
}

// clapParameterValue converts a normalized host value to the plain value
// clap.params expects and the normalized value stored in the pending cache.
func clapParameterValue(info clap.ParamInfo, value float32) (plain float64, normalized float32) {
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	plain = denormalizeCLAP(info, value)
	if info.Stepped() {
		plain = float64(int64(plain + 0.5))
	}
	if plain < info.Min {
		plain = info.Min
	}
	if plain > info.Max {
		plain = info.Max
	}
	normalized = value
	if info.Stepped() && info.Max > info.Min {
		normalized = normalizeCLAP(info, plain)
	}
	return plain, normalized
}

func (a *clapHosted) SetParamValue(index int, value float32) {
	info, ok := a.paramInfo(index)
	if !ok || info.ReadOnly() {
		return
	}
	plain, normalized := clapParameterValue(info, value)
	a.mu.Lock()
	if index < len(a.pendingValues) {
		a.pendingValues[index] = normalized
		a.pendingFlags[index] = true
	}
	a.mu.Unlock()
	a.inst.QueueParameter(info.ID, plain)
}

// ParamWritesAreAudioSafe marks QueueParamValue as a queue-only operation
// that never calls into clap.params and never uses mainThreadHosted dispatch.
func (a *clapHosted) ParamWritesAreAudioSafe() {}

// QueueParamValue is the audio-thread parameter write path. It uses only the
// cached parameter snapshot and hands the value to lib/clap's fixed audio
// queue; no clap.params callback or main-thread dispatch is involved.
func (a *clapHosted) QueueParamValue(index int, value float32) {
	info, ok := a.paramInfoCached(index)
	if !ok || info.ReadOnly() {
		return
	}
	plain, normalized := clapParameterValue(info, value)
	a.mu.Lock()
	if index < len(a.pendingValues) {
		a.pendingValues[index] = normalized
		a.pendingFlags[index] = true
	}
	a.mu.Unlock()
	a.inst.QueueParameterValue(info.ID, plain)
}

func (a *clapHosted) paramInfoCached(index int) (clap.ParamInfo, bool) {
	if index < 0 {
		return clap.ParamInfo{}, false
	}
	params := a.paramList()
	if index < len(params) {
		return params[index], true
	}
	return clap.ParamInfo{}, false
}

func (a *clapHosted) ParamDisplay(index int) string {
	return a.ParamDisplayAt(index, a.ParamValue(index))
}

func (a *clapHosted) ParamDisplayAt(index int, value float32) string {
	info, ok := a.paramInfo(index)
	if !ok {
		return ""
	}
	plain := denormalizeCLAP(info, value)
	return a.inst.ParameterText(info.ID, plain)
}

func (a *clapHosted) ParamLabel(index int) string {
	// clap_param_info carries no unit, and value_to_text mixes the unit into
	// the displayed value. Report an empty label instead of the module name
	// so VST2 hosts do not show "Main" next to every value (CL-07).
	return ""
}

func (a *clapHosted) ParamName(index int) string {
	if info, ok := a.paramInfo(index); ok {
		return info.Name
	}
	return ""
}

func (a *clapHosted) CanAutomate(index int) bool {
	if info, ok := a.paramInfo(index); ok {
		return info.Automatable()
	}
	return false
}

func (a *clapHosted) NumPrograms() int             { return 0 }
func (a *clapHosted) Program() int                 { return 0 }
func (a *clapHosted) SetProgram(index int)         {}
func (a *clapHosted) ProgramName(index int) string { return "" }
func (a *clapHosted) CurrentProgramName() string   { return "" }

func (a *clapHosted) SetCurrentProgramName(name string) {}

func (a *clapHosted) CanReceiveMIDI() bool { return len(a.inst.NoteInputs()) > 0 }
func (a *clapHosted) CanSendMIDI() bool    { return len(a.inst.NoteOutputs()) > 0 }

// GetChunk keeps the legacy chunk path working for the wrappers. It returns
// the same clap.state stream as State; CLAP has no bank/program split.
func (a *clapHosted) GetChunk(isProgram bool) []byte {
	data, err := a.State()
	if err != nil {
		if a.debug {
			a.logger.Printf("cannot read CLAP state: %v", err)
		}
		return nil
	}
	return data
}

func (a *clapHosted) SetChunk(data []byte, isProgram bool) error {
	return a.SetState(data)
}

func (a *clapHosted) State() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil {
		return nil, fmt.Errorf("CLAP instance is closed")
	}
	return a.inst.State()
}

func (a *clapHosted) SetState(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil {
		return fmt.Errorf("CLAP instance is closed")
	}
	if err := a.inst.SetState(data); err != nil {
		return err
	}
	// The restored state replaces queued host automation and output
	// parameter changes from before the restore.
	a.clearPendingLocked()
	a.outputChanges = nil
	return nil
}

func (a *clapHosted) CanSaveState() bool    { return a != nil && a.inst != nil && a.inst.HasState() }
func (a *clapHosted) CanRestoreState() bool { return a.CanSaveState() }

func (a *clapHosted) Latency() (int, bool) {
	if a == nil || a.inst == nil || a.inst.Info == nil || a.inst.Info.LatencySamples == nil {
		return 0, false
	}
	return samplesToInt(*a.inst.Info.LatencySamples), true
}

func (a *clapHosted) Tail() (int, bool) {
	if a == nil || a.inst == nil || a.inst.Info == nil || a.inst.Info.TailSamples == nil {
		return 0, false
	}
	value := *a.inst.Info.TailSamples
	if value == ^uint32(0) {
		return InfiniteTail, true
	}
	return samplesToInt(value), true
}

func (a *clapHosted) SetTimeInfo(info *vst2.TimeInfo) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil {
		return
	}
	a.inst.SetProcessContext(clapContextFromTimeInfo(info))
}

func (a *clapHosted) TakeOutputParameterChanges() []ParamChange {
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

// collectOutputChangesLocked maps the CLAP parameter IDs from the last process
// call to wrapper indexes and normalized values.
func (a *clapHosted) collectOutputChangesLocked(changes []clap.ParameterChange) {
	if len(changes) == 0 {
		a.outputChanges = a.outputChanges[:0]
		return
	}
	out := a.outputChanges[:0]
	for _, change := range changes {
		index, ok := a.paramIDs[change.ID]
		if !ok {
			continue
		}
		info, ok := a.paramInfo(index)
		if !ok {
			continue
		}
		out = append(out, ParamChange{
			Index: index,
			ID:    change.ID,
			Frame: int32(change.Frame),
			Value: normalizeCLAP(info, change.Value),
		})
	}
	a.outputChanges = out
}

func (a *clapHosted) SupportsDouble() bool { return true }

func (a *clapHosted) SetSampleRate(rate float64) {
	if rate <= 0 {
		return
	}
	a.mu.Lock()
	oldRate, oldBlockSize := a.sampleRate, a.blockSize
	a.sampleRate = rate
	a.reconfigureLocked(oldRate, oldBlockSize)
	a.mu.Unlock()
}

func (a *clapHosted) SetBlockSize(frames int) {
	if frames <= 0 {
		return
	}
	a.mu.Lock()
	oldRate, oldBlockSize := a.sampleRate, a.blockSize
	a.blockSize = frames
	a.reconfigureLocked(oldRate, oldBlockSize)
	a.mu.Unlock()
}

func (a *clapHosted) Resume() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fatalErr != nil {
		return a.fatalErr
	}
	return a.activateLocked()
}

func (a *clapHosted) Suspend() {
	a.mu.Lock()
	if a.inst == nil || !a.active {
		a.mu.Unlock()
		return
	}
	// Give the outer host's audio thread the first chance to deliver
	// stop_processing. CLAP requires that call on the audio thread, and the
	// audio callback can only observe the request while a.mu is released.
	wait := a.requestAudioStopLocked()
	a.mu.Unlock()
	if wait {
		a.waitAudioStop(clapAudioStopTimeout)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopProcessingLocked()
	a.inst.Deactivate()
	a.refreshAfterDeactivateLocked()
	a.active = false
	a.suspended = false
	a.stopDone = nil
}

// requestAudioStopLocked asks the next process callback to run
// stop_processing. It reports whether the main thread should wait for it.
func (a *clapHosted) requestAudioStopLocked() bool {
	a.suspended = true
	if a.inst == nil || !a.inst.IsProcessing() {
		return false
	}
	if a.stopDone == nil {
		a.stopDone = make(chan struct{})
	}
	return true
}

// finishAudioStopLocked runs stop_processing on the audio thread and wakes the
// main thread waiting in Suspend.
func (a *clapHosted) finishAudioStopLocked() {
	if a.inst != nil {
		a.inst.StopProcessing()
	}
	if a.stopDone != nil {
		close(a.stopDone)
		a.stopDone = nil
	}
}

// waitAudioStop waits for a process callback to finish the stop request. The
// timeout keeps a host that already stopped its audio thread from hanging.
func (a *clapHosted) waitAudioStop(timeout time.Duration) {
	a.mu.Lock()
	done := a.stopDone
	a.mu.Unlock()
	if done == nil {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// stopProcessingLocked delivers stop_processing before a main-thread
// deactivation. When the audio thread is already gone, the call is made on a
// dedicated OS thread that clap.thread-check reports as the audio thread, so
// the plugin does not miss the callback.
func (a *clapHosted) stopProcessingLocked() {
	if a.inst == nil || !a.inst.IsProcessing() {
		return
	}
	clap.RunOnAudioThread(a.inst.StopProcessing)
}

// failLocked records a failed reactivation. The error is sticky: Resume keeps
// failing and Process returns the error instead of silence until the wrapper
// is reloaded.
func (a *clapHosted) failLocked(err error) {
	if a.fatalErr != nil {
		return
	}
	a.fatalErr = err
	a.logger.Printf("inner CLAP plugin stopped: %v; processing will not resume until the wrapper is reloaded", err)
}

func (a *clapHosted) reconfigureLocked(oldRate float64, oldBlockSize int) {
	if !a.active {
		return
	}
	a.stopProcessingLocked()
	a.inst.Deactivate()
	a.refreshAfterDeactivateLocked()
	a.active = false
	if err := a.activateLocked(); err != nil {
		reactivateErr := fmt.Errorf("cannot reactivate the CLAP plugin: %w", err)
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

// refreshAfterDeactivateLocked applies a deferred audio/note port rescan. The
// CLAP port lists can be re-read at any time, but the wrapper cannot change
// its outer port layout, so the new values are only adopted while inactive.
func (a *clapHosted) refreshAfterDeactivateLocked() {
	if !a.portsDirty {
		return
	}
	a.portsDirty = false
	a.inst.RefreshInfo()
}

func (a *clapHosted) activateLocked() error {
	maxFrames := a.blockSize
	if maxFrames < clapMaxBlock {
		maxFrames = clapMaxBlock
	}
	if err := a.inst.Activate(a.sampleRate, 1, uint32(maxFrames)); err != nil {
		return err
	}
	a.active = true
	return nil
}

func (a *clapHosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if frames <= 0 {
		return nil, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.outputChanges = a.outputChanges[:0]
	if a.suspended {
		// This is the handshake path: the process callback is already on the
		// plugin's audio thread, but EnterAudioThread normally happens below.
		// Mark the thread first so clap.thread-check still reports
		// stop_processing as an audio-thread call.
		leave := a.inst.EnterAudioThread()
		a.finishAudioStopLocked()
		leave()
		return nil, nil
	}
	if !a.active {
		if a.fatalErr != nil {
			return nil, a.fatalErr
		}
		return nil, nil
	}
	leave := a.inst.EnterAudioThread()
	result, err := a.inst.Process(clap.ProcessFrame{
		Frames:  frames,
		Inputs:  inputs,
		Outputs: outputs,
		Events:  clapEvents(events),
	})
	leave()
	if err == nil {
		a.clearPendingLocked()
		a.collectOutputChangesLocked(result.ParameterChanges)
	}
	return a.midiEventsFromCLAP(result.Events), err
}

func (a *clapHosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if frames <= 0 {
		return nil, nil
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
	out, err := a.ProcessFloat(frames, floatIn, floatOut, events)
	for ch := range outputs {
		for i := 0; i < frames && i < len(outputs[ch]); i++ {
			outputs[ch][i] = float64(floatOut[ch][i])
		}
	}
	return out, err
}

func clapEvents(events []MIDIEvent) []clap.MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]clap.MIDIEvent, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		frame := event.Frame
		if frame < 0 {
			frame = 0
		}
		out = append(out, clap.MIDIEvent{Frame: uint32(frame), Data: event.Data})
	}
	return out
}

func (a *clapHosted) midiEventsFromCLAP(events []clap.MIDIEvent) []MIDIEvent {
	a.midiEventCache = a.midiEventCache[:0]
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		a.midiEventCache = append(a.midiEventCache, MIDIEvent{Frame: int32(event.Frame), Data: event.Data})
	}
	return a.midiEventCache
}

func (a *clapHosted) HasEditor() bool {
	// The wrapper embeds the editor into the outer host's X11 window, so a
	// floating-only GUI cannot be exposed. This is "an X11 embedded view can
	// be created", not "the plugin has clap.gui" (X-26).
	return a.inst.HasGUI() && a.inst.GUISupported(clap.GUIApiX11, false)
}

// showEditorLocked shows an already-created editor. A failed show is retried
// once from EditorIdle after the outer host had a chance to map the parent.
func (a *clapHosted) showEditorLocked() {
	if !a.editorOpen || a.editorShown {
		return
	}
	if err := a.inst.ShowGUI(); err != nil {
		if a.debug {
			a.logger.Printf("CLAP editor show() failed; keeping the GUI for the host fallback: %v", err)
		}
		a.showPending = true
		a.showRetryAt = time.Now().Add(50 * time.Millisecond)
		return
	}
	a.editorShown = true
	a.showPending = false
}

func (a *clapHosted) hideEditorLocked() {
	a.showPending = false
	if !a.editorOpen || !a.editorShown {
		return
	}
	if err := a.inst.HideGUI(); err != nil && a.debug {
		a.logger.Printf("cannot hide CLAP editor: %v", err)
	}
	a.editorShown = false
}

func (a *clapHosted) retryShowLocked() {
	if !a.showPending || time.Now().Before(a.showRetryAt) {
		return
	}
	a.showPending = false
	if err := a.inst.ShowGUI(); err != nil {
		if a.debug {
			a.logger.Printf("CLAP editor retry show failed: %v", err)
		}
		return
	}
	a.editorShown = true
}

// finishEditorLocked releases a GUI the plugin closed through host_gui.closed.
// CLAP requires the host to acknowledge was_destroyed=true with destroy(); the
// plugin has already destroyed its window, so hide() must not run. When the
// plugin only closed or lost the window, hide it first and then release it so
// that a later OpenEditor can create a fresh GUI.
func (a *clapHosted) finishEditorLocked(pluginDestroyed bool) {
	a.showPending = false
	a.closeEmbedLocked()
	if !a.editorOpen {
		return
	}
	if !pluginDestroyed && a.editorShown {
		if err := a.inst.HideGUI(); err != nil && a.debug {
			a.logger.Printf("cannot hide closed CLAP editor: %v", err)
		}
	}
	a.inst.DestroyGUI()
	a.editorOpen = false
	a.editorShown = false
	// hide() may have queued a request_hide/closed notification for the GUI
	// that was just released. Do not replay it against the next OpenEditor.
	a.inst.TakeGUIRequests()
}

func (a *clapHosted) closeEditorLocked() {
	a.closeEmbedLocked()
	if !a.editorOpen {
		// Also drop stale requests left by a GUI that was already released.
		a.inst.TakeGUIRequests()
		return
	}
	a.hideEditorLocked()
	a.inst.DestroyGUI()
	a.editorOpen = false
	a.editorShown = false
	a.inst.TakeGUIRequests()
}

func (a *clapHosted) openEmbedLocked(parent uintptr) {
	a.closeEmbedLocked()
	if parent == 0 {
		return
	}
	embedder, err := x11.OpenEmbedder(parent, "CLAP editor", a.logger, a.debug)
	if err != nil {
		// Embedding is an addition to the outer host's own handling; an
		// unavailable DISPLAY must not fail the editor open.
		if a.debug {
			a.logger.Printf("cannot start XEmbed for the CLAP editor: %v", err)
		}
		return
	}
	embedder.Embed()
	a.embed = embedder
}

func (a *clapHosted) closeEmbedLocked() {
	if a.embed == nil {
		return
	}
	if err := a.embed.Close(); err != nil && a.debug {
		a.logger.Printf("cannot close the CLAP editor X11 connection: %v", err)
	}
	a.embed = nil
}

func (a *clapHosted) EditorCanResize() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	// clap_plugin_gui.can_resize() is only valid after create(). Hosts query
	// the wrapper view's canResize before attaching, so report false until
	// the inner GUI exists. Calling the plugin earlier makes CLAP hosts
	// print a host-misbehaving warning.
	if !a.editorOpen {
		return false
	}
	return a.inst.CanResizeGUI()
}

func (a *clapHosted) CheckEditorSize(width, height int) (int, int, bool) {
	if width <= 0 || height <= 0 {
		return 0, 0, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.editorOpen {
		// clap_plugin_gui.adjust_size() is only valid after create(). The
		// outer host may query the wrapper view before attaching it, so
		// answer from the cached size instead of touching the plugin.
		return a.width, a.height, a.width > 0 && a.height > 0
	}
	return a.inst.AdjustGUISize(width, height)
}

func (a *clapHosted) SetEditorSize(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid CLAP editor size %dx%d", width, height)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.editorOpen {
		return nil
	}
	if err := a.inst.SetGUISize(width, height); err != nil {
		return err
	}
	a.width, a.height = width, height
	return nil
}

func (a *clapHosted) EditorRect() (width, height int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.editorOpen {
		if w, h, ok := a.inst.GUISize(); ok {
			a.width, a.height = w, h
		}
	}
	return a.width, a.height, a.width > 0 && a.height > 0
}

func (a *clapHosted) OpenEditor(parent uintptr) error {
	var (
		sizeWindow func(width, height int)
		width      int
		height     int
	)
	a.mu.Lock()
	// The outer host may synchronously re-enter the wrapper from
	// SizeWindow (for example by querying the editor size). Release a.mu
	// before the callback so that re-entry cannot deadlock on this mutex.
	defer func() {
		a.mu.Unlock()
		if sizeWindow != nil {
			sizeWindow(width, height)
		}
	}()
	if a.editorOpen {
		// The outer host may ask again after the plugin hid the window.
		a.showEditorLocked()
		return nil
	}
	if a.inst.GUIIsCreated() {
		// A previous close left a GUI behind (for example after a failed
		// SetGUIParent). Recreate it instead of reporting "already
		// created" to the outer host.
		a.inst.DestroyGUI()
	}
	// A plugin thread may have queued hide/show/closed for the previous GUI
	// after CloseEditor cleared its queue. Drop those before creating a new
	// GUI so the next EditorIdle cannot apply them to the wrong window.
	a.inst.TakeGUIRequests()
	if err := a.inst.CreateGUI(clap.GUIApiX11, false); err != nil {
		return err
	}
	if err := a.inst.SetGUIParent(clap.GUIApiX11, parent); err != nil {
		a.inst.DestroyGUI()
		return err
	}
	a.openEmbedLocked(parent)
	if w, h, ok := a.inst.GUISize(); ok {
		a.width, a.height = w, h
	}
	a.editorOpen = true
	a.editorShown = false
	// Older clap-juce-extensions builds (notably the one used by Odin2)
	// leave clap_plugin_gui.show() at the helper default, which returns
	// false even though set_parent already created the X11 child. Keep the
	// GUI alive and retry show() from EditorIdle after the host has had a
	// chance to map the parent. This is the same fallback used by the JACK
	// client's GUI path.
	a.showEditorLocked()
	sizeWindow = a.callbacks.SizeWindow
	width, height = a.width, a.height
	return nil
}

func (a *clapHosted) CloseEditor() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeEditorLocked()
}

func (a *clapHosted) EditorIdle() {
	var (
		sizeWindow    func(width, height int)
		resizeWidth   int
		resizeHeight  int
		updateDisplay bool
	)
	a.mu.Lock()
	// SizeWindow and UpdateDisplay are outer host callbacks and may re-enter
	// the wrapper. Run them after releasing a.mu to keep the plugin state
	// machine and the host callback from deadlocking on this mutex.
	defer func() {
		a.mu.Unlock()
		if updateDisplay && a.callbacks.UpdateDisplay != nil {
			a.callbacks.UpdateDisplay()
		}
		if sizeWindow != nil {
			sizeWindow(resizeWidth, resizeHeight)
		}
	}()
	if a.inst == nil {
		return
	}
	// OnMainThread and the plugin timers do not depend on an editor. The
	// wrapper's periodic service calls this without an editor, so a plugin
	// timer or main-thread callback keeps running (X-20).
	a.inst.OnMainThread()
	a.inst.FireTimers()
	if a.editorOpen {
		requests := a.inst.TakeGUIRequests()
		if requests.Closed {
			// clap_host_gui.closed may arrive for a window the plugin
			// destroyed itself. The request flag says whether destroy()
			// must be called as the acknowledgement.
			a.finishEditorLocked(requests.WasDestroyed)
		} else {
			if requests.Hide {
				a.hideEditorLocked()
			}
			if requests.Show && !a.editorShown {
				a.showEditorLocked()
			}
			if requests.Resize && a.editorOpen {
				width, height := int(requests.Width), int(requests.Height)
				if width > 0 && height > 0 {
					if err := a.inst.SetGUISize(width, height); err != nil {
						if a.debug {
							a.logger.Printf("cannot resize CLAP editor to %dx%d: %v", width, height, err)
						}
					} else {
						a.width, a.height = width, height
						sizeWindow = a.callbacks.SizeWindow
						resizeWidth, resizeHeight = width, height
					}
				}
			}
			a.retryShowLocked()
		}
		if a.embed != nil {
			a.embed.Pump()
		}
	} else {
		// Clear requests that arrived after the editor was closed so a
		// later OpenEditor does not replay them against a fresh GUI.
		a.inst.TakeGUIRequests()
	}
	a.handleHostRequestsLocked(true, &updateDisplay)
}

// handleHostRequestsLocked answers the clap_host requests that arrived since
// the last call. A restart deactivates and reactivates the plugin; activation
// commonly makes the plugin repeat the same requests, so those are drained
// once with allowRestart=false to keep a plugin that always requests a
// restart from restarting on every idle tick.
func (a *clapHosted) handleHostRequestsLocked(allowRestart bool, updateDisplay *bool) {
	if a.inst == nil {
		return
	}
	requests := a.inst.TakeRequests()
	if requests.Callback {
		a.inst.OnMainThread()
	}
	if requests.Process && a.debug {
		a.logger.Printf("CLAP plugin requested processing")
	}
	if requests.StateDirty && a.debug {
		a.logger.Printf("CLAP plugin marked its state dirty")
	}
	if a.applyParameterRequestsLocked(requests) {
		*updateDisplay = true
	}
	if requests.LatencyChanged || requests.TailChanged {
		a.inst.RefreshLatencyTail()
	}
	if requests.AudioPortsRescan != 0 || requests.NotePortsRescan != 0 {
		if a.active {
			// The wrapper has no way to change its outer port layout, so
			// apply the new port list after the next deactivation.
			a.portsDirty = true
		} else {
			a.inst.RefreshInfo()
		}
	}
	// Handle the restart after the other flags in this batch. The plugin may
	// group a rescan or latency change with the restart request, and those
	// changes are valid even if the wrapper cannot activate the plugin here.
	if requests.Restart {
		if allowRestart {
			a.logger.Printf("CLAP plugin requested a restart")
			a.reconfigureLocked(a.sampleRate, a.blockSize)
			// Drain the requests the plugin made from the activate callback.
			// The restart bit is consumed without another restart so a plugin
			// that always requests one does not restart on every idle tick.
			a.handleHostRequestsLocked(false, updateDisplay)
		} else if a.debug {
			a.logger.Printf("consumed a restart request generated by the last activation")
		}
	}
}

// applyParameterRequestsLocked handles clap_host_params rescan, clear and
// flush requests. It reports whether the outer host should refresh the
// parameter display.
func (a *clapHosted) applyParameterRequestsLocked(requests clap.Requests) bool {
	notify := false
	if requests.ParameterRescan != 0 {
		if requests.ParameterRescan&(clap.ParamRescanInfo|clap.ParamRescanAll) != 0 {
			a.rebuildParamsLocked()
		}
		notify = true
	}
	for _, clear := range requests.ParameterClear {
		if clear.Flags&(clap.ParamClearAll|clap.ParamClearAutomations) == 0 {
			// MODULATIONS only removes host-side modulation references; the
			// queued automation values stay valid.
			continue
		}
		a.inst.ClearQueuedParameterValue(clear.ID)
		if index, ok := a.paramIDs[clear.ID]; ok && index < len(a.pendingFlags) {
			a.pendingFlags[index] = false
			a.pendingValues[index] = 0
		}
	}
	if requests.ParameterFlush {
		if a.active {
			// clap_plugin_params.flush must run on the audio thread while
			// the plugin is active. The queued values are delivered by the
			// next process call, which already applies pending automation.
			if a.debug {
				a.logger.Printf("CLAP plugin requested a parameter flush; deferring to the audio thread")
			}
		} else {
			changes, err := a.inst.FlushParameters()
			if err != nil {
				if a.debug {
					a.logger.Printf("cannot flush CLAP parameters: %v", err)
				}
			} else {
				a.clearPendingLocked()
				a.collectOutputChangesLocked(changes)
			}
		}
	}
	return notify
}

func (a *clapHosted) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closeEditorLocked()
	a.showPending = false
	if a.active {
		a.stopProcessingLocked()
		a.inst.Deactivate()
		a.active = false
	}
	if err := a.inst.Close(); err != nil {
		return fmt.Errorf("closing CLAP plugin: %w", err)
	}
	return nil
}

func normalizeCLAP(info clap.ParamInfo, value float64) float32 {
	if info.Max <= info.Min {
		return 0
	}
	normalized := (value - info.Min) / (info.Max - info.Min)
	if normalized < 0 {
		return 0
	}
	if normalized > 1 {
		return 1
	}
	return float32(normalized)
}

func denormalizeCLAP(info clap.ParamInfo, value float32) float64 {
	return info.Min + float64(value)*(info.Max-info.Min)
}

func clapChannelCount(ports []clap.AudioPort) int {
	total := 0
	for _, port := range ports {
		total += port.ChannelCount
	}
	return total
}
