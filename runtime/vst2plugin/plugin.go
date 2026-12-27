package vst2plugin

/*
#include <stdlib.h>
#include <string.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/nyarla/plugwith/internal/ascii"
	"github.com/nyarla/plugwith/internal/midi"
	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// Plugin is one instance of the VST2 wrapper. It is created by VSTPluginMain
// and owned by the host that loaded the shared library.
type Plugin struct {
	effect *C.AEffect
	master uintptr
	// logger is the wrapper's leveled logger. Legacy tests may inject a
	// standard *log.Logger; both are accepted by logf.
	logger any
	debug  bool

	cfg  config
	host hosted
	// loadErr keeps the reason the configured inner plugin could not be
	// loaded. The pass-through host stays in place so every export remains
	// safe, but state restore must not present the failed load as success
	// (matching the VST3 wrapper's hostErr handling).
	loadErr error

	sampleRate float64
	blockSize  int
	active     bool
	editorOpen bool

	// resumeErr keeps the reason the inner plugin could not be resumed. A
	// failed resume leaves active false; process then writes silence and
	// reports this error once so the host can see why the output is silent
	// (V2-12).
	resumeErr error

	// timeInfoSupported records whether the outer VST2 host returned time
	// info. VST2 has no capability query for hosts, so a single probe is the
	// only honest answer to receiveVstTimeInfo (V2-10). The probe runs on
	// the first dispatch or process call because lib/vst2 registers the outer
	// host callback only after VSTPluginMain returns.
	timeInfoSupported atomic.Bool
	// timeInfoProbeState is 0 before the probe, 1 while probing and 2 after
	// it finished. It lets a reentrant dispatch from the outer host callback
	// skip the probe instead of deadlocking on a one-shot guard.
	timeInfoProbeState atomic.Int32

	// pendingDisplay is set when state changed the name, vendor or product.
	// The host is notified after dispatch releases p.mu so a synchronous
	// callback can not deadlock on the wrapper (V2-07).
	pendingDisplay atomic.Bool

	name     string
	vendor   string
	product  string
	version  int32
	uniqueID int32
	category int32
	inputs   int
	outputs  int
	// numParams is the cached inner parameter count. The host may query
	// parameters from its audio thread, so the process and dispatch paths
	// read this field instead of crossing the pluginhost main-thread
	// dispatch (X-31). writeEffect refreshes it on the main thread.
	numParams   int
	paramsKnown bool
	// MIDI capabilities and tail are cached with the AEffect fields so the
	// process path and effGetTailSize do not dispatch to the main thread
	// (X-31).
	canReceiveMIDI bool
	canSendMIDI    bool
	midiKnown      bool
	tailSamples    int
	tailKnown      bool
	tailLoaded     bool
	latencySamples int
	latencyKnown   bool

	// Stream statistics are updated under p.mu on the audio path and read
	// by the debug stream snapshot on the calling host thread.
	blocks          uint64
	lastFrames      int
	lastPrecision   string
	midiInEvents    uint64
	midiOutEvents   uint64
	processFailures uint64
	streamLogs      streamLogState

	pendingEvents []MIDIEvent

	rect unsafe.Pointer

	errorMu    sync.Mutex
	lastError  string
	errorCount int

	mu     sync.Mutex
	closed bool
}

func createPlugin(audioMaster uintptr) unsafe.Pointer {
	logger := newLogger()
	debug := debugEnabled() || (logger != nil && logger.Enabled(logging.LevelDebug))
	effect := C.pw_vst2_alloc()
	if effect == nil {
		if logger != nil {
			logger.Errorf("cannot allocate the VST2 AEffect")
			_ = logger.Close()
		}
		return nil
	}
	effect.magic = C.int32_t(vst2.EffectMagic)
	p := &Plugin{
		effect:     effect,
		master:     audioMaster,
		logger:     logger,
		debug:      debug,
		sampleRate: pluginhost.DefaultSampleRate,
		blockSize:  pluginhost.DefaultBlockSize,
		rect:       C.calloc(1, C.size_t(unsafe.Sizeof(vst2.EditorRectangle{}))),
	}
	if p.rect == nil {
		C.pw_vst2_free(effect)
		if logger != nil {
			logger.Errorf("cannot allocate the VST2 editor rectangle")
			_ = logger.Close()
		}
		return nil
	}

	cfg := loadConfigFor(logger)
	p.cfg = cfg
	// The outer host callback is not registered until VSTPluginMain returns,
	// so time info is probed on the first dispatch or process call instead of
	// during creation (V2-10).
	opts := openOptions{
		sampleRate: p.sampleRate,
		blockSize:  p.blockSize,
	}
	if debug {
		opts.debug = func(line string) { p.logDebugf("plugin: %s", line) }
	}
	plugin, err := openHosted(cfg, opts, p)
	if err != nil {
		p.logErrorf("cannot load %s: %v", cfg.Plugin, err)
		p.loadErr = fmt.Errorf("cannot load %s: %w", cfg.Plugin, err)
		plugin = pluginhost.NewNull("plugwith-vst2 (load failed)")
	}
	p.host = plugin
	p.refreshIdentity()
	p.writeEffect()
	if err == nil {
		if cfg.Plugin == "" {
			p.logInfof("no inner plugin configured; running as pass-through")
		} else {
			p.logInfof("loaded plugin %s: %s (%d in / %d out, %d params)",
				cfg.Plugin, p.name, p.inputs, p.outputs, p.numParams)
		}
	} else {
		p.logWarnf("running as pass-through after load failure")
	}
	p.logStreamState(true)
	registerPlugin(effect, p)
	return unsafe.Pointer(effect)
}

func (p *Plugin) refreshIdentity() {
	desc := p.host.Describe()
	p.name = desc.Name
	p.vendor = desc.Vendor
	p.product = desc.Product
	p.version = desc.Version
	p.uniqueID = desc.UniqueID
	p.category = desc.Category
	p.inputs = desc.Inputs
	p.outputs = desc.Outputs
	if p.inputs < 0 {
		p.inputs = 0
	}
	if p.outputs < 0 {
		p.outputs = 0
	}
	if p.cfg.Name != "" {
		p.name = p.cfg.Name
	}
	if p.cfg.Vendor != "" {
		p.vendor = p.cfg.Vendor
	}
	if p.cfg.Product != "" {
		p.product = p.cfg.Product
	}
	if p.name == "" {
		p.name = "plugwith-vst2"
	}
	if p.product == "" {
		p.product = p.name
	}
	if p.vendor == "" {
		p.vendor = "nyarla"
	}
	if p.uniqueID == 0 {
		p.uniqueID = pluginhost.FallbackUniqueID(p.cfg.PluginID, desc.Name, p.cfg.Plugin)
	}
	if p.version == 0 {
		p.version = 1000
	}
}

func (p *Plugin) writeEffect() {
	if p.effect == nil {
		return
	}
	p.numParams = pluginhost.MaxInt(0, p.host.NumParams())
	p.paramsKnown = true
	p.canReceiveMIDI = p.host.CanReceiveMIDI()
	p.canSendMIDI = p.host.CanSendMIDI()
	p.midiKnown = true
	p.tailSamples, p.tailKnown = p.host.Tail()
	p.tailLoaded = true
	p.effect.numPrograms = C.int32_t(pluginhost.MaxInt(0, p.host.NumPrograms()))
	p.effect.numParams = C.int32_t(p.numParams)
	p.effect.numInputs = C.int32_t(p.inputs)
	p.effect.numOutputs = C.int32_t(p.outputs)
	latency, ok := p.host.Latency()
	p.latencySamples, p.latencyKnown = latency, ok
	p.effect.initialDelay = clampInitialDelay(latency, ok)
	flags := int32(vst2.PluginFloatProcessing | vst2.PluginDoubleProcessing | vst2.PluginProgramChunks)
	if p.host.HasEditor() {
		flags |= int32(vst2.PluginHasEditor)
	}
	if p.host.Describe().IsInstrument {
		flags |= int32(vst2.PluginIsSynth)
	}
	p.effect.flags = C.int32_t(flags)
	p.effect.uniqueID = C.int32_t(p.uniqueID)
	p.effect.version = C.int32_t(p.version)
}

// clampInitialDelay converts Hosted.Latency to the VST2 int32
// AEffect.initialDelay. Inner VST3 / CLAP latency is a uint32, so a value
// above MaxInt32 is clamped instead of wrapping around to a negative delay.
func clampInitialDelay(samples int, ok bool) C.int32_t {
	if !ok || samples < 0 {
		return 0
	}
	const maxInitialDelay = 1<<31 - 1
	if samples > maxInitialDelay {
		samples = maxInitialDelay
	}
	return C.int32_t(samples)
}

func (p *Plugin) report(level logging.Level, format string, args ...any) {
	p.errorMu.Lock()
	defer p.errorMu.Unlock()
	message := fmt.Sprintf(format, args...)
	// Audio callbacks can fail every block. Print a repeated error once,
	// then only in debug mode.
	if message == p.lastError {
		p.errorCount++
		if !p.debug || p.errorCount%1000 != 0 {
			return
		}
	} else {
		p.lastError = message
		p.errorCount = 0
	}
	p.logf(level, "%s", message)
}

func (p *Plugin) reportError(format string, args ...any) {
	p.report(logging.LevelError, format, args...)
}

func (p *Plugin) reportWarn(format string, args ...any) {
	p.report(logging.LevelWarn, format, args...)
}

// midiCapabilitiesLocked returns the cached MIDI capability flags. p.mu must
// be held.
func (p *Plugin) midiCapabilitiesLocked() (receive, send bool) {
	if !p.midiKnown {
		p.canReceiveMIDI = p.host.CanReceiveMIDI()
		p.canSendMIDI = p.host.CanSendMIDI()
		p.midiKnown = true
	}
	return p.canReceiveMIDI, p.canSendMIDI
}

// tailLocked returns the cached tail. An unknown tail is cached as unknown so
// effGetTailSize does not dispatch again. p.mu must be held.
func (p *Plugin) tailLocked() (int, bool) {
	if !p.tailLoaded {
		p.tailSamples, p.tailKnown = p.host.Tail()
		p.tailLoaded = true
	}
	return p.tailSamples, p.tailKnown
}

// paramCountLocked returns the cached parameter count. Tests and wrappers
// that assign a Hosted directly may not have called writeEffect yet, so the
// first read populates the cache. p.mu must be held.
func (p *Plugin) paramCountLocked() int {
	if !p.paramsKnown {
		p.numParams = pluginhost.MaxInt(0, p.host.NumParams())
		p.paramsKnown = true
	}
	return p.numParams
}

func (p *Plugin) dispatch(opcode, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
	if opcode != opClose {
		p.ensureTimeInfoProbe()
	}
	var result int64
	func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		result = p.dispatchLocked(opcode, index, value, ptr, opt)
	}()
	if p.logEnabled(logging.LevelDebug) {
		p.logDebugf("VST2 dispatch: opcode=%d index=%d value=%d opt=%.3f result=%d",
			opcode, index, value, opt, result)
	}
	p.logStreamState(streamLogOpcodeForce(opcode))
	return result
}

func (p *Plugin) dispatchLocked(opcode, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
	if p.closed {
		return 0
	}

	switch opcode {
	case opOpen:
		return 0
	case opClose:
		p.closeLocked()
		return 0
	case opSetProgram:
		// VST2 passes the program number in value; index is not part of
		// the effSetProgram contract. lib/vst2 and pipelined.dev both use
		// the value argument.
		p.host.SetProgram(int(value))
		return 0
	case opGetProgram:
		return int64(p.host.Program())
	case opSetProgramName:
		p.host.SetCurrentProgramName(readCString(ptr, maxProgramLen))
		return 0
	case opGetProgramName:
		writeCString(ptr, maxProgramLen, p.host.CurrentProgramName())
		return 0
	case opGetParamLabel:
		writeCString(ptr, maxParamLen, p.paramString(index, p.host.ParamLabel))
		return 0
	case opGetParamDisplay:
		writeCString(ptr, maxParamLen, p.paramString(index, p.host.ParamDisplay))
		return 0
	case opGetParamName:
		writeCString(ptr, maxParamLen, p.paramString(index, p.host.ParamName))
		return 0
	case opSetSampleRate:
		p.setSampleRateLocked(float64(opt))
		return 0
	case opSetBufferSize:
		p.setBlockSizeLocked(int(value))
		return 0
	case opMainsChanged:
		if value != 0 {
			p.resumeLocked()
		} else {
			p.suspendLocked()
		}
		return 0
	case opEditGetRect:
		return p.editorRect(ptr)
	case opEditOpen:
		return p.openEditor(ptr)
	case opEditClose:
		p.closeEditorLocked()
		return 0
	case opEditIdle:
		p.host.EditorIdle()
		// The inner plugin may have reported a parameter rescan (CL-19).
		// Refresh the AEffect counts so the outer host re-reads them.
		p.writeEffect()
		return 0
	case opGetChunk:
		return p.getChunk(index > 0, ptr)
	case opSetChunk:
		if value < 0 || value > maxStateChunk {
			return 0
		}
		p.setChunk(index > 0, goBytes(ptr, int(value)))
		return 0
	case opProcessEvents:
		p.pendingEvents = parseEvents(ptr)
		return 0
	case opCanBeAutomated:
		if index >= 0 && int(index) < p.paramCountLocked() {
			if p.host.ParamInfo(int(index)).Automatable {
				return 1
			}
		}
		return 0
	case opString2Parameter:
		return 0
	case opGetProgramNameIndexed:
		if index < 0 || int(index) >= p.host.NumPrograms() {
			return 0
		}
		writeCString(ptr, maxProgramLen, p.host.ProgramName(int(index)))
		return 1
	case opGetInputProperties:
		return p.pinProperties(ptr, index, true)
	case opGetOutputProperties:
		return p.pinProperties(ptr, index, false)
	case opGetPlugCategory:
		return int64(p.category)
	case opGetEffectName:
		writeCString(ptr, maxEffectNameLen, p.name)
		return 1
	case opGetVendorString:
		writeCString(ptr, maxVendorLen, p.vendor)
		return 1
	case opGetProductString:
		writeCString(ptr, maxProductLen, p.product)
		return 1
	case opGetVendorVersion:
		return int64(p.version)
	case opVendorSpecific:
		return 0
	case opCanDo:
		return p.canDo(readCString(ptr, 128))
	case opGetTailSize:
		if samples, ok := p.tailLocked(); ok {
			if samples < 0 {
				// VST2 has no infinite-tail value. Report "unknown" rather
				// than letting a negative int leak into the host.
				return 1
			}
			if samples == 0 {
				return 0
			}
			return int64(samples)
		}
		// VST2 uses 1 to mean "unknown", so an inner format that cannot
		// describe its tail must not be reported as "no tail" (0).
		return 1
	case opIdle:
		p.host.EditorIdle()
		p.writeEffect()
		return 0
	case opGetParameterProperties:
		if index < 0 || int(index) >= p.paramCountLocked() {
			return 0
		}
		fillParameterProperties(p.host.ParamInfo(int(index)), ptr)
		return 1
	case opGetVstVersion:
		return 2400
	case opGetNumMidiInputChannels:
		if receive, _ := p.midiCapabilitiesLocked(); receive {
			return 1
		}
		return 0
	case opGetNumMidiOutputChannels:
		if _, send := p.midiCapabilitiesLocked(); send {
			return 1
		}
		return 0
	default:
		return 0
	}
}

func (p *Plugin) paramString(index int32, get func(int) string) string {
	if index < 0 || int(index) >= p.paramCountLocked() {
		return ""
	}
	return get(int(index))
}

func (p *Plugin) pinProperties(ptr unsafe.Pointer, index int32, input bool) int64 {
	if ptr == nil || index < 0 {
		return 0
	}
	count := p.outputs
	label := "Output"
	if input {
		count = p.inputs
		label = "Input"
	}
	if int(index) >= count {
		return 0
	}
	props := (*vst2.PinProperties)(ptr)
	*props = vst2.PinProperties{}
	labelBuffer := unsafe.Slice((*byte)(unsafe.Pointer(&props.Label)), len(props.Label))
	ascii.CopyPrintable(labelBuffer, fmt.Sprintf("%s %d", label, index+1))
	props.Flags = vst2.PinIsActive
	if count >= 2 {
		props.Flags |= vst2.PinIsStereo
	}
	return 1
}

func (p *Plugin) canDo(name string) int64 {
	switch name {
	case "sendVstEvents", "sendVstMidiEvent", "sendVstMidiEventFlagIsRealtime":
		if _, send := p.midiCapabilitiesLocked(); send {
			return 1
		}
	case "receiveVstEvents", "receiveVstMidiEvent":
		if receive, _ := p.midiCapabilitiesLocked(); receive {
			return 1
		}
	case "receiveVstTimeInfo":
		return boolInt(p.timeInfoSupported.Load())
	case "supportsDouble":
		return 1
	case "bypass":
		return -1
	case "shellCategory":
		return -1
	case "noRealTime":
		return 0
	case "1in1out":
		return boolInt(p.inputs == 1 && p.outputs == 1)
	case "1in2out":
		return boolInt(p.inputs == 1 && p.outputs == 2)
	case "2in2out":
		return boolInt(p.inputs == 2 && p.outputs == 2)
	case "4in4out":
		return boolInt(p.inputs == 4 && p.outputs == 4)
	case "8in8out":
		return boolInt(p.inputs == 8 && p.outputs == 8)
	}
	return 0
}

func boolInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

func (p *Plugin) editorRect(ptr unsafe.Pointer) int64 {
	if ptr == nil || p.rect == nil {
		return 0
	}
	width, height, ok := p.host.EditorRect()
	if !ok {
		return 0
	}
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	rect := (*vst2.EditorRectangle)(p.rect)
	*rect = vst2.EditorRectangle{
		Top:    0,
		Left:   0,
		Bottom: int16(height),
		Right:  int16(width),
	}
	*(*unsafe.Pointer)(ptr) = p.rect
	return 1
}

func (p *Plugin) openEditor(ptr unsafe.Pointer) int64 {
	if p.editorOpen {
		return 1
	}
	if err := p.host.OpenEditor(uintptr(ptr)); err != nil {
		p.reportWarn("cannot open editor: %v", err)
		return 0
	}
	p.editorOpen = true
	p.logInfof("editor opened")
	return 1
}

func (p *Plugin) closeEditorLocked() {
	if !p.editorOpen {
		return
	}
	p.host.CloseEditor()
	p.editorOpen = false
	p.logInfof("editor closed")
}

func (p *Plugin) setSampleRateLocked(rate float64) {
	if rate <= 0 {
		return
	}
	old := p.sampleRate
	p.sampleRate = rate
	p.host.SetSampleRate(rate)
	if old != rate {
		p.logInfof("sample rate changed: %g -> %g Hz", old, rate)
	}
}

func (p *Plugin) setBlockSizeLocked(frames int) {
	if frames <= 0 {
		return
	}
	old := p.blockSize
	p.blockSize = frames
	p.host.SetBlockSize(frames)
	if old != frames {
		p.logInfof("buffer size changed: %d -> %d frames", old, frames)
	}
}

func (p *Plugin) resumeLocked() bool {
	if p.active {
		return true
	}
	if err := p.host.Resume(); err != nil {
		p.resumeErr = err
		// VST2 has no return value for effMainsChanged that means "failed".
		// Keep active false so process writes silence, and make the reason
		// explicit in the log (V2-12).
		p.reportError("cannot resume plugin; audio output is silent until the wrapper is reloaded: %v", err)
		return false
	}
	p.active = true
	p.resumeErr = nil
	p.logInfof("plugin activated")
	return true
}

func (p *Plugin) suspendLocked() {
	if !p.active {
		return
	}
	p.host.Suspend()
	p.active = false
	p.logInfof("plugin deactivated")
}

func (p *Plugin) getChunk(isProgram bool, ptr unsafe.Pointer) int64 {
	if ptr == nil {
		return 0
	}
	state := wrapperState{Config: p.cfg}
	if p.host.CanSaveState() {
		if data, err := p.host.State(); err == nil {
			state.InnerChunk = data
		} else {
			p.reportWarn("cannot save inner plugin state: %v", err)
		}
	}
	if state.InnerChunk == nil {
		state.InnerChunk = p.host.GetChunk(isProgram)
	}
	if len(state.InnerChunk) > maxStateChunk {
		p.reportWarn("inner plugin state is too large (%d bytes)", len(state.InnerChunk))
		state.InnerChunk = nil
	}
	count := p.paramCountLocked()
	if count > maxStateParams {
		count = maxStateParams
	}
	state.Params = make([]stateParam, 0, count)
	for index := 0; index < count; index++ {
		info := p.host.ParamInfo(index)
		state.Params = append(state.Params, stateParam{
			ID:    info.ID,
			Index: uint32(index),
			Value: p.host.ParamValue(index),
		})
	}
	data := encodeWrapperState(state)
	memory := C.CBytes(data)
	if memory == nil {
		return 0
	}
	*(*unsafe.Pointer)(ptr) = memory
	return int64(len(data))
}

// stateSelection is the inner plugin selection this wrapper was configured
// with. A state chunk is never allowed to change it (X-14).
func (p *Plugin) stateSelection() pluginhost.PluginSelection {
	return pluginhost.PluginSelection{Path: p.cfg.Plugin, ID: p.cfg.PluginID}
}

// acceptStateSelection reports whether a decoded wrapper state may be applied
// to this wrapper. State chunks live in host project files, so loading the
// plugin named by a state would let an untrusted state dlopen an arbitrary
// shared library. A state recorded for another plugin, or for another class in
// the same module, is rejected as a whole: neither parameters nor the inner
// chunk are applied.
func (p *Plugin) acceptStateSelection(stateCfg config) bool {
	recorded := pluginhost.PluginSelection{Path: stateCfg.Plugin, ID: stateCfg.PluginID}
	if pluginhost.SelectionMatches(recorded, p.stateSelection()) {
		return true
	}
	p.reportWarn("refusing to restore state for a different inner plugin: state = %q (%q), configured = %q (%q)",
		recorded.Path, recorded.ID, p.cfg.Plugin, p.cfg.PluginID)
	return false
}

func (p *Plugin) setChunk(isProgram bool, data []byte) {
	state, err := decodeWrapperState(data)
	if err != nil {
		p.reportWarn("cannot restore wrapper state: %v", err)
		return
	}
	if !p.acceptStateSelection(state.Config) {
		return
	}
	if p.loadErr != nil {
		// The state cannot be restored into a plugin that never loaded.
		// Keep the configuration and the pass-through host untouched so a
		// rejected state is not reported as a successful restore.
		p.reportWarn("cannot restore wrapper state: %v", p.loadErr)
		return
	}
	// Only the display metadata follows the state: it is written back by a
	// later getChunk. The name, vendor and product the host already queried
	// stay as they are, and the plugin selection never changes.
	if state.Config.Name != "" {
		p.cfg.Name = state.Config.Name
	}
	if state.Config.Vendor != "" {
		p.cfg.Vendor = state.Config.Vendor
	}
	if state.Config.Product != "" {
		p.cfg.Product = state.Config.Product
	}
	restoreStateParams(p.host, state.Params)
	restoreOK := true
	if len(state.InnerChunk) > 0 {
		if p.host.CanRestoreState() {
			err := p.host.SetState(state.InnerChunk)
			if err != nil {
				// A state written by an older wrapper contains the raw VST2
				// chunk rather than the complete-state envelope. Only an
				// unrecognised envelope triggers that fallback; a failure to
				// apply a decoded chunk is reported instead of passing the
				// envelope to the plugin as if it were a chunk (V2-08).
				if errors.Is(err, pluginhost.ErrStateFormat) {
					if legacyErr := p.host.SetChunk(state.InnerChunk, isProgram); legacyErr != nil {
						restoreOK = false
						p.reportWarn("cannot restore inner plugin state: %v (legacy: %v)", err, legacyErr)
					}
				} else {
					restoreOK = false
					p.reportWarn("cannot restore inner plugin state: %v", err)
				}
			}
		} else if err := p.host.SetChunk(state.InnerChunk, isProgram); err != nil {
			restoreOK = false
			p.reportWarn("cannot restore inner plugin state: %v", err)
		}
	}
	// Recompute the name / vendor / product from the restored configuration
	// and the inner plugin, then let the host re-query the AEffect fields
	// (V2-07). The notification itself is deferred until dispatch releases
	// p.mu.
	p.refreshIdentity()
	p.writeEffect()
	p.pendingDisplay.Store(true)
	if restoreOK {
		p.logInfof("restored plugin state")
	}
}

func (p *Plugin) setParam(index int32, value float32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || index < 0 || int(index) >= p.paramCountLocked() {
		return
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	p.host.SetParamValue(int(index), value)
}

func (p *Plugin) getParam(index int32) float32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || index < 0 || int(index) >= p.paramCountLocked() {
		return 0
	}
	return p.host.ParamValue(int(index))
}

func (p *Plugin) processFloatPointers(inputs **C.float, outputs **C.float, frames int) {
	p.ensureTimeInfoProbe()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || frames <= 0 {
		return
	}
	out := floatChannels(outputs, p.outputs, frames)
	if !p.active {
		clearFloatChannels(out)
		p.reportInactive()
		return
	}
	p.blocks++
	p.lastFrames = frames
	p.lastPrecision = "float32"
	p.updateTimeInfo()
	in := floatChannels(inputs, p.inputs, frames)
	events := p.pendingEvents
	p.pendingEvents = nil
	p.midiInEvents += uint64(len(events))
	pluginEvents, err := p.host.ProcessFloat(frames, in, out, events)
	if err != nil {
		p.processFailures++
		p.reportWarn("audio process failed: %v", err)
		return
	}
	p.midiOutEvents += uint64(len(pluginEvents))
	p.flushOutputParameterChanges()
	p.sendEvents(pluginEvents)
}

// processFloatRaw is the unsafe.Pointer form used by tests and the C bridge.
func (p *Plugin) processFloatRaw(inputs, outputs unsafe.Pointer, frames int) {
	p.processFloatPointers((**C.float)(inputs), (**C.float)(outputs), frames)
}

// processDoubleRaw is the unsafe.Pointer form used by tests and the C bridge.
func (p *Plugin) processDoubleRaw(inputs, outputs unsafe.Pointer, frames int) {
	p.processDoublePointers((**C.double)(inputs), (**C.double)(outputs), frames)
}

func (p *Plugin) processDoublePointers(inputs **C.double, outputs **C.double, frames int) {
	p.ensureTimeInfoProbe()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || frames <= 0 {
		return
	}
	out := doubleChannels(outputs, p.outputs, frames)
	if !p.active {
		clearDoubleChannels(out)
		p.reportInactive()
		return
	}
	p.blocks++
	p.lastFrames = frames
	p.lastPrecision = "float64"
	p.updateTimeInfo()
	in := doubleChannels(inputs, p.inputs, frames)
	events := p.pendingEvents
	p.pendingEvents = nil
	p.midiInEvents += uint64(len(events))
	pluginEvents, err := p.host.ProcessDouble(frames, in, out, events)
	if err != nil {
		p.processFailures++
		p.reportWarn("audio process failed: %v", err)
		return
	}
	p.midiOutEvents += uint64(len(pluginEvents))
	p.flushOutputParameterChanges()
	p.sendEvents(pluginEvents)
}

func clearFloatChannels(channels [][]float32) {
	for _, channel := range channels {
		clear(channel)
	}
}

func clearDoubleChannels(channels [][]float64) {
	for _, channel := range channels {
		clear(channel)
	}
}

// reportInactive explains why a block was not processed. A failed resume is
// the only way active stays false after an effMainsChanged(1), so the reason
// is included once instead of leaving the host with unexplained silence
// (V2-12).
func (p *Plugin) reportInactive() {
	if p.resumeErr != nil {
		p.reportWarn("plugin is not active; writing silence (resume failed: %v)", p.resumeErr)
		return
	}
	p.reportWarn("plugin is not active; writing silence")
}

func floatChannels(ptrs **C.float, count, frames int) [][]float32 {
	if count <= 0 {
		return nil
	}
	out := make([][]float32, count)
	if ptrs == nil {
		for ch := range out {
			out[ch] = make([]float32, frames)
		}
		return out
	}
	values := unsafe.Slice(ptrs, count)
	for ch := range out {
		if values[ch] == nil {
			out[ch] = make([]float32, frames)
			continue
		}
		out[ch] = unsafe.Slice((*float32)(unsafe.Pointer(values[ch])), frames)
	}
	return out
}

func doubleChannels(ptrs **C.double, count, frames int) [][]float64 {
	if count <= 0 {
		return nil
	}
	out := make([][]float64, count)
	if ptrs == nil {
		for ch := range out {
			out[ch] = make([]float64, frames)
		}
		return out
	}
	values := unsafe.Slice(ptrs, count)
	for ch := range out {
		if values[ch] == nil {
			out[ch] = make([]float64, frames)
			continue
		}
		out[ch] = unsafe.Slice((*float64)(unsafe.Pointer(values[ch])), frames)
	}
	return out
}

// updateTimeInfo forwards the outer VST2 host's transport to the inner
// plugin. VST2 inner plugins also query the host directly through the
// callback, but VST3 and CLAP inner plugins need the snapshot converted to
// their process context.
func (p *Plugin) updateTimeInfo() {
	if p.master == 0 {
		return
	}
	info := p.timeInfo(vst2.TimeInfoFlag(0x7fffffff))
	p.host.SetTimeInfo(info)
}

// flushOutputParameterChanges forwards automation produced by an inner VST3
// or CLAP plugin to the VST2 host. VST2 inner plugins report automation
// through the audioMaster callback instead, so they return no changes here.
func (p *Plugin) flushOutputParameterChanges() {
	for _, change := range p.host.TakeOutputParameterChanges() {
		if change.Index < 0 || change.Index >= p.paramCountLocked() {
			continue
		}
		value := change.Value
		if value < 0 {
			value = 0
		}
		if value > 1 {
			value = 1
		}
		p.automate(int32(change.Index), value)
	}
}

func (p *Plugin) sendEvents(events []MIDIEvent) {
	if len(events) == 0 || p.master == 0 {
		return
	}
	if _, send := p.midiCapabilitiesLocked(); !send {
		return
	}
	vstEvents := make([]vst2.Event, 0, len(events))
	var sysex []vst2.SysExDataPtr
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		delta := event.Frame
		if delta < 0 {
			delta = 0
		}
		if event.Data[0] == 0xF0 {
			data := vst2.SysExData(event.Data)
			sysex = append(sysex, data)
			vstEvents = append(vstEvents, &vst2.SysExMIDIEvent{
				DeltaFrames: delta,
				SysExDump:   data,
			})
			continue
		}
		length := len(event.Data)
		if length > 3 {
			length = 3
		}
		midi := &vst2.MIDIEvent{DeltaFrames: delta}
		copy(midi.Data[:], event.Data[:length])
		vstEvents = append(vstEvents, midi)
	}
	if len(vstEvents) > 0 {
		container := vst2.Events(vstEvents...)
		p.audioMaster(hostProcessEvents, 0, 0, unsafe.Pointer(container), 0)
		container.Free()
	}
	for _, data := range sysex {
		data.Free()
	}
}

func (p *Plugin) audioMaster(op int32, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
	if p.master == 0 || p.effect == nil {
		return 0
	}
	return int64(C.pw_vst2_call_master(
		C.uintptr_t(p.master),
		p.effect,
		C.int32_t(op),
		C.int32_t(index),
		C.intptr_t(value),
		ptr,
		C.float(opt),
	))
}

func (p *Plugin) timeInfo(flags vst2.TimeInfoFlag) *vst2.TimeInfo {
	result := p.audioMaster(hostGetTime, 0, int64(flags), nil, 0)
	if result == 0 {
		return nil
	}
	return (*vst2.TimeInfo)(pointerFromUintptr(uintptr(result)))
}

// probeTimeInfo asks the outer host for its widest time-info mask. VST2
// defines no host capability query, so a non-nil result is the only evidence
// that receiveVstTimeInfo can be answered truthfully (V2-10). The effect and
// master pointers are snapshotted under p.mu but the host callback itself runs
// without p.mu, so a host that re-enters the wrapper from audioMasterGetTime
// cannot deadlock on the wrapper lock.
func (p *Plugin) probeTimeInfo() bool {
	p.mu.Lock()
	if p.closed || p.master == 0 || p.effect == nil {
		p.mu.Unlock()
		return false
	}
	master, effect := p.master, p.effect
	p.mu.Unlock()
	result := C.pw_vst2_call_master(
		C.uintptr_t(master),
		effect,
		C.int32_t(hostGetTime),
		0,
		C.intptr_t(vst2.TimeInfoFlag(0x7fffffff)),
		nil,
		0,
	)
	return result != 0
}

// ensureTimeInfoProbe runs the time-info probe once, on the first call that
// runs after lib/vst2 has registered the outer host callback. A reentrant
// call made while the probe is in progress skips the probe and uses the
// current (not yet confirmed) answer.
func (p *Plugin) ensureTimeInfoProbe() {
	if p.timeInfoProbeState.Load() != 0 {
		return
	}
	if !p.timeInfoProbeState.CompareAndSwap(0, 1) {
		return
	}
	supported := p.probeTimeInfo()
	p.timeInfoSupported.Store(supported)
	if supported && p.host != nil {
		// An inner VST2 plugin was opened before the outer callback was
		// registered, so update its host callbacks with the probe result.
		p.host.SetCallbacks(callbacksFor(p))
	}
	p.timeInfoProbeState.Store(2)
}

func (p *Plugin) automate(index int32, value float32) {
	p.audioMaster(hostAutomate, index, 0, nil, value)
}

func (p *Plugin) beginEdit(index int32) {
	p.audioMaster(hostBeginEdit, index, 0, nil, 0)
}

func (p *Plugin) endEdit(index int32) {
	p.audioMaster(hostEndEdit, index, 0, nil, 0)
}

func (p *Plugin) updateDisplay() {
	p.audioMaster(hostUpdateDisplay, 0, 0, nil, 0)
}

// flushPendingDisplay notifies the outer host after a state restore changed
// the display metadata. dispatchWithRecovery calls it after p.mu is released,
// so a host that synchronously queries the AEffect from its updateDisplay
// callback can not deadlock the wrapper (V2-07).
func (p *Plugin) flushPendingDisplay() {
	if p == nil || !p.pendingDisplay.CompareAndSwap(true, false) {
		return
	}
	p.mu.Lock()
	closed := p.closed || p.effect == nil
	p.mu.Unlock()
	if closed {
		return
	}
	p.updateDisplay()
}

func (p *Plugin) needIdle() {
	p.audioMaster(hostNeedIdle, 0, 0, nil, 0)
}

func (p *Plugin) hostIdle() {
	p.audioMaster(hostIdle, 0, 0, nil, 0)
}

func (p *Plugin) sizeWindow(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	p.audioMaster(hostSizeWindow, int32(width), int64(height), nil, 0)
}

func (p *Plugin) closeLocked() {
	if p.closed {
		return
	}
	p.logInfof("closing plugin")
	p.closed = true
	p.pendingEvents = nil
	if p.editorOpen {
		p.host.CloseEditor()
		p.editorOpen = false
	}
	if p.active {
		p.host.Suspend()
		p.active = false
	}
	if err := p.host.Close(); err != nil {
		p.logWarnf("cannot close inner plugin: %v", err)
	}
	if p.rect != nil {
		C.free(p.rect)
		p.rect = nil
	}
	if p.effect != nil {
		unregisterPlugin(p.effect)
		C.pw_vst2_free(p.effect)
		p.effect = nil
	}
	p.closeLogger()
}

func parseEvents(ptr unsafe.Pointer) []MIDIEvent {
	if ptr == nil {
		return nil
	}
	events := (*vst2.EventsPtr)(ptr)
	count := events.NumEvents()
	if count <= 0 {
		return nil
	}
	if count > 4096 {
		count = 4096
	}
	out := make([]MIDIEvent, 0, count)
	for index := 0; index < count; index++ {
		event, ok := events.Event(index).(*vst2.MIDIEvent)
		if !ok {
			continue
		}
		header := (*vstEventHeader)(unsafe.Pointer(event))
		if header.ByteSize < int32(unsafe.Sizeof(vst2.MIDIEvent{})) {
			continue
		}
		if decoded, ok := decodeMIDIEvent(header.ByteSize, event.DeltaFrames, event.Data[:]); ok {
			out = append(out, decoded)
		}
	}
	return out
}

// decodeMIDIEvent validates the event header size and copies the variable
// MIDI 1.0 message length out of the fixed three-byte VST2 data array. It is
// separated from the unsafe event traversal so malformed event headers can be
// fuzzed directly.
func decodeMIDIEvent(byteSize, delta int32, data []byte) (MIDIEvent, bool) {
	if byteSize < int32(unsafe.Sizeof(vst2.MIDIEvent{})) || len(data) == 0 {
		return MIDIEvent{}, false
	}
	length := midi.MessageLength(data[0])
	if length <= 0 {
		return MIDIEvent{}, false
	}
	if length > len(data) {
		length = len(data)
	}
	payload := make([]byte, length)
	copy(payload, data[:length])
	return MIDIEvent{Frame: delta, Data: payload}, true
}

func writeCString(ptr unsafe.Pointer, max int, value string) {
	if ptr == nil || max <= 0 {
		return
	}
	dst := unsafe.Slice((*byte)(ptr), max)
	ascii.CopyPrintable(dst, value)
}

func readCString(ptr unsafe.Pointer, max int) string {
	if ptr == nil || max <= 0 {
		return ""
	}
	buf := unsafe.Slice((*byte)(ptr), max)
	for index, c := range buf {
		if c == 0 {
			return string(buf[:index])
		}
	}
	return string(buf)
}
