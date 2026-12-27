package vst3plugin

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/../../lib/vst3/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"crypto/sha256"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/internal/panicguard"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// Link makes sure the package and its C++ shim are linked into a c-shared
// library. The command package calls it from init.
func Link() {
	C.pw_vst3_link()
}

// selfPath returns the path of the loaded wrapper shared library.
func selfPath() (string, bool) {
	buf := make([]byte, 4096)
	if C.pw_vst3_self_path((*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf))) == 0 {
		return "", false
	}
	for index, c := range buf {
		if c == 0 {
			return string(buf[:index]), true
		}
	}
	return string(buf), true
}

// bridgeRegistry owns the Go-side state behind the opaque ids passed to
// shim.cpp. cgo calls can not carry Go pointers, so the C++ component and
// controller only hold uint64 ids.
var bridgeRegistry = struct {
	sync.Mutex
	next  uint64
	items map[uint64]*Bridge
}{
	next:  1,
	items: make(map[uint64]*Bridge),
}

// Bridge is one wrapped plugin instance. A VST3 component and its edit
// controller share a Bridge after the host connects their IConnectionPoints.
type Bridge struct {
	id uint64
	// logger is the wrapper's leveled logger. Legacy tests may inject a
	// standard *log.Logger; both are accepted by logf.
	logger any
	debug  bool
	// templateLogger is owned by the host adopted from the factory template.
	// It is only read and written under mu, while logger itself stays
	// immutable after construction.
	templateLogger *logging.Logger

	mu       sync.Mutex
	resizeMu sync.Mutex
	cfg      config
	host     pluginhost.Hosted
	// hostErr is set when the configured inner plugin could not be loaded.
	// host is then a pass-through placeholder so every export stays safe, but
	// Initialize and SetState must report the failure instead of presenting
	// the placeholder as the requested plugin (V3-05).
	hostErr error
	refs    int
	// closed is set by Close and never cleared. It is atomic because host
	// callbacks and cgo exports may observe it after the bridge registry
	// entry is gone, without taking mu.
	closed           atomic.Bool
	sampleRate       float64
	blockSize        int
	active           bool
	editorOpen       bool
	width            int
	height           int
	lastEvents       []pluginhost.MIDIEvent
	lastParamChanges []pluginhost.ParamChange

	// Cached description values are read by the debug stream snapshot
	// without dispatching to the inner plugin main thread.
	name           string
	inputs         int
	outputs        int
	numPrograms    int
	canReceiveMIDI bool
	canSendMIDI    bool
	latencySamples int
	latencyKnown   bool
	tailSamples    int
	tailKnown      bool
	lastPrecision  string
	timeInfo       bool

	// Stream statistics are updated under mu on the audio path and read by
	// the debug stream snapshot.
	blocks          uint64
	lastFrames      int
	midiInEvents    uint64
	midiOutEvents   uint64
	processFailures uint64
	streamLogs      streamLogState

	errorMu    sync.Mutex
	lastError  string
	errorCount int

	// paramIDs maps the inner parameter index to the ParamID the outer VST3
	// host sees, and paramIndexes is the inverse. The inner plugin's stable
	// ID is used when the format provides one (VST3 / CLAP). VST2 parameters
	// have no ID, so the index is used for the whole parameter list. The map
	// is built on Initialize and after a successful SetState; a live
	// restart/rescan (V3-11 / CL-19) must invalidate it.
	paramIDs      []uint32
	paramIndexes  map[uint32]int
	paramMapValid bool

	pendingResize bool
	resizeWidth   int
	resizeHeight  int

	// The inner plugin raises automation and gesture notifications from
	// both the audio thread and the editor thread. Keep them separate so a
	// process call can not consume (and drop) a beginEdit/endEdit pair that
	// belongs to the controller, and a controller flush can not consume the
	// automation that has to be returned as output parameter changes.
	automationEdits editQueue
	controlEdits    editQueue

	// serviceStop ends the controller-gesture service goroutine. It is
	// created once by newBridge and never replaced.
	serviceStop chan struct{}
}

func newBridge() uint64 {
	logger := newLogger()
	debug := debugEnabled() || (logger != nil && logger.Enabled(logging.LevelDebug))
	b := &Bridge{
		logger:      logger,
		debug:       debug,
		cfg:         loadConfigFor(logger),
		sampleRate:  pluginhost.DefaultSampleRate,
		blockSize:   pluginhost.DefaultBlockSize,
		width:       320,
		height:      240,
		serviceStop: make(chan struct{}),
	}
	bridgeRegistry.Lock()
	id := bridgeRegistry.next
	bridgeRegistry.next++
	b.id = id
	b.refs = 1
	bridgeRegistry.items[id] = b
	bridgeRegistry.Unlock()
	// Start the gesture service only after b.id is published. ServiceIdle
	// reads it without a lock, and the goroutine start creates the
	// happens-before edge for that read.
	go b.serviceLoop()
	return id
}

func lookupBridge(id uint64) *Bridge {
	bridgeRegistry.Lock()
	defer bridgeRegistry.Unlock()
	return bridgeRegistry.items[id]
}

func retainBridge(id uint64) *Bridge {
	bridgeRegistry.Lock()
	defer bridgeRegistry.Unlock()
	b := bridgeRegistry.items[id]
	if b == nil || b.isClosed() {
		return nil
	}
	b.refs++
	return b
}

func releaseBridge(id uint64) {
	bridgeRegistry.Lock()
	b := bridgeRegistry.items[id]
	if b == nil {
		bridgeRegistry.Unlock()
		return
	}
	b.refs--
	if b.refs > 0 {
		bridgeRegistry.Unlock()
		return
	}
	delete(bridgeRegistry.items, id)
	bridgeRegistry.Unlock()
	b.Close()
}

// reportExportPanic writes a recovered panic to the wrapper log. The bridge
// may already be gone (create/release), so this reporter does not look it up.
func reportExportPanic() panicguard.Report {
	return func(message string) {
		logFallbackError(message)
	}
}

// bridgePanicReport captures the bridge logger instead of looking the bridge
// up again: the panic may have happened while a registry or bridge lock was
// held, and the report must still be delivered.
func bridgePanicReport(b *Bridge) panicguard.Report {
	if b == nil {
		return reportExportPanic()
	}
	return func(message string) {
		if b.logger == nil {
			logFallbackError(message)
			return
		}
		// The panic may have left bridge locks held, so write without taking
		// b.mu or entering report's deduplication path.
		b.logf(logging.LevelError, "%s", message)
	}
}

// bridgeValue resolves the bridge and runs fn under panic recovery. A missing
// bridge is not an error: the host may call an export after the component was
// released, and cgo cannot carry a Go error back to the host.
func bridgeValue[T any](id uint64, name string, fn func(*Bridge) T) T {
	b := lookupBridge(id)
	if b == nil {
		var zero T
		return zero
	}
	return panicguard.Value(name, bridgePanicReport(b), func() T {
		if b.isClosed() {
			var zero T
			return zero
		}
		return fn(b)
	})
}

func bridgeVoid(id uint64, name string, fn func(*Bridge)) {
	b := lookupBridge(id)
	if b == nil {
		return
	}
	panicguard.Void(name, bridgePanicReport(b), func() {
		if b.isClosed() {
			return
		}
		fn(b)
	})
}

// isClosed reports whether Close has started shutting the bridge down. The
// host pointer is still only read or written under b.mu; closed is atomic so
// a recovered export or a late host callback can reject itself without
// blocking behind a long-running bridge operation.
func (b *Bridge) isClosed() bool {
	return b.closed.Load()
}

func (b *Bridge) callbacks() pluginhost.Callbacks {
	return pluginhost.Callbacks{
		// The outer VST3 host supplies ProcessContext on every block and
		// setTransportContext forwards it through Hosted.SetTimeInfo. An
		// inner VST2 plugin can therefore answer receiveVstTimeInfo (V2-10).
		TimeInfoAvailable: true,
		Automate: func(index int32, value float32) {
			b.queueAutomationEdit(index, value)
		},
		BeginEdit: func(index int32) {
			b.queueControlEdit(editBeginEdit, index, 0)
		},
		EndEdit: func(index int32) {
			b.queueControlEdit(editEndEdit, index, 0)
		},
		UpdateDisplay: func() {
			b.queueControlEdit(editUpdateDisplay, 0, 0)
		},
		SizeWindow: func(width, height int) {
			b.queueResize(width, height)
		},
	}
}

func (b *Bridge) ensureHostLocked() {
	if b.closed.Load() || b.host != nil {
		return
	}
	if host, templateLogger, loadErr := takeTemplateHost(b.cfg); host != nil {
		b.templateLogger = templateLogger
		host.SetCallbacks(b.callbacks())
		b.host = host
		// The factory already logged the load failure; carry the reason so
		// Initialize / SetState can reject the instance (V3-05).
		b.hostErr = loadErr
		if loadErr != nil {
			b.logErrorf("cannot load %s: %v", b.cfg.Plugin, loadErr)
		}
		if width, height, ok := b.host.EditorRect(); ok {
			b.width, b.height = width, height
		}
		// Build the index-to-ParamID map while the host is being adopted so
		// a later audio-thread parameter query only reads the cache (X-31).
		b.ensureParamMapLocked()
		b.refreshHostMetadataLocked()
		if loadErr != nil {
			b.logWarnf("running as pass-through after load failure")
		} else if b.cfg.Plugin == "" {
			b.logInfof("no inner plugin configured; running as pass-through")
		} else {
			b.logInfof("loaded plugin %s: %s (%d in / %d out, %d params)",
				b.cfg.Plugin, b.name, b.inputs, b.outputs, len(b.paramIDs))
		}
		b.logStreamStateLocked(true)
		return
	}
	opts := pluginhost.OpenOptions{
		SampleRate: b.sampleRate,
		BlockSize:  b.blockSize,
		Callbacks:  b.callbacks(),
		// The wrapper runs until the host unloads it. Keep the inner module
		// mapped after Close (X-22).
		KeepLoaded: true,
	}
	switch logger := b.logger.(type) {
	case *logging.Logger:
		opts.Log = logger
	case *log.Logger:
		opts.Logger = logger
	}
	if b.debug || b.logEnabled(logging.LevelDebug) {
		opts.Debug = func(line string) { b.logDebugf("plugin: %s", line) }
	}
	var err error
	if b.cfg.Plugin == "" {
		b.host = pluginhost.NewNull("plugwith-vst3 (unconfigured)")
	} else {
		var host pluginhost.Hosted
		host, err = pluginhost.Open(b.cfg, opts)
		if err != nil {
			b.logErrorf("cannot load %s: %v", b.cfg.Plugin, err)
			host = pluginhost.NewNull("plugwith-vst3 (load failed)")
			b.hostErr = fmt.Errorf("cannot load %s: %w", b.cfg.Plugin, err)
		}
		b.host = host
	}
	if width, height, ok := b.host.EditorRect(); ok {
		b.width, b.height = width, height
	}
	// Build the index-to-ParamID map while the host is being opened so a
	// later audio-thread parameter query only reads the cache (X-31).
	b.ensureParamMapLocked()
	b.refreshHostMetadataLocked()
	if b.cfg.Plugin == "" {
		b.logInfof("no inner plugin configured; running as pass-through")
	} else if err == nil {
		b.logInfof("loaded plugin %s: %s (%d in / %d out, %d params)",
			b.cfg.Plugin, b.name, b.inputs, b.outputs, len(b.paramIDs))
	} else {
		b.logWarnf("running as pass-through after load failure")
	}
	b.logStreamStateLocked(true)
}

// refreshHostMetadataLocked caches the description values used by the debug
// stream snapshot so the snapshot never has to dispatch to the inner plugin.
// Bridge.mu must be held.
func (b *Bridge) refreshHostMetadataLocked() {
	if b.host == nil {
		b.name = ""
		b.inputs = 0
		b.outputs = 0
		b.numPrograms = 0
		b.canReceiveMIDI = false
		b.canSendMIDI = false
		b.latencySamples, b.latencyKnown = 0, false
		b.tailSamples, b.tailKnown = 0, false
		return
	}
	desc := b.host.Describe()
	b.name = desc.Name
	if b.cfg.Name != "" {
		b.name = b.cfg.Name
	}
	if b.name == "" {
		b.name = "plugwith-vst3"
	}
	b.inputs = desc.Inputs
	if b.inputs < 0 {
		b.inputs = 0
	}
	b.outputs = desc.Outputs
	if b.outputs < 0 {
		b.outputs = 0
	}
	b.numPrograms = b.host.NumPrograms()
	if b.numPrograms < 0 {
		b.numPrograms = 0
	}
	if b.numPrograms > 4096 {
		b.numPrograms = 4096
	}
	b.canReceiveMIDI = b.host.CanReceiveMIDI()
	b.canSendMIDI = b.host.CanSendMIDI()
	b.latencySamples, b.latencyKnown = b.host.Latency()
	b.tailSamples, b.tailKnown = b.host.Tail()
}

// queueAutomationEdit records a value change. Automations always take the
// audio path so they reach the host as output parameter changes even when no
// editor (and therefore no controller flush timer) is active.
//
// The closed check happens before the queue lock. A callback that passed the
// check just before Close may therefore append one event after Close reset the
// queue, but the export and take paths reject closed bridges, so the event is
// never observed.
func (b *Bridge) queueAutomationEdit(param int32, value float32) {
	if b.closed.Load() {
		return
	}
	_, firstDrop := b.automationEdits.push(editEvent{kind: editAutomate, param: param, value: value})
	if firstDrop {
		b.logWarnf("parameter automation queue overflow; dropping new events")
	}
}

// queueControlEdit records a gesture or display notification. These events
// are only consumed by the controller and are never drained by the audio
// thread.
func (b *Bridge) queueControlEdit(kind, param int32, value float32) {
	if b.closed.Load() {
		return
	}
	_, firstDrop := b.controlEdits.push(editEvent{kind: kind, param: param, value: value})
	if firstDrop {
		b.logWarnf("parameter control queue overflow; dropping new events")
	}
}

func (b *Bridge) takeAutomationEdit() (editEvent, bool) {
	return b.automationEdits.pop()
}

func (b *Bridge) takeControlEdit() (editEvent, bool) {
	return b.controlEdits.pop()
}

// queueResize records an editor resize. The same late-callback race as the
// edit queues applies: takeEditorResize rejects a closed bridge before it
// consults pendingResize.
func (b *Bridge) queueResize(width, height int) {
	if width <= 0 || height <= 0 || b.closed.Load() {
		return
	}
	b.resizeMu.Lock()
	defer b.resizeMu.Unlock()
	b.pendingResize = true
	b.resizeWidth = width
	b.resizeHeight = height
}

func (b *Bridge) takeResize() (int, int, bool) {
	b.resizeMu.Lock()
	defer b.resizeMu.Unlock()
	if !b.pendingResize {
		return 0, 0, false
	}
	b.pendingResize = false
	return b.resizeWidth, b.resizeHeight, true
}

// takeEditorResize rejects a queued resize after Close. The pending resize is
// kept outside the host, so the export needs its own closed check instead of
// relying on ensureHostLocked.
func (b *Bridge) takeEditorResize() (int, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return 0, 0, false
	}
	return b.takeResize()
}

func (b *Bridge) Initialize() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return false
	}
	b.ensureHostLocked()
	// Build the parameter ID map on the host's main thread so the audio
	// thread never has to call back into the inner plugin to translate
	// automation (V3-12 / X-31).
	b.ensureParamMapLocked()
	// A pass-through placeholder keeps the exports safe, but it is not the
	// plugin the host asked for. Report the load failure so the host can
	// reject the instance instead of silently running 2-in/2-out silence.
	return b.host != nil && b.hostErr == nil
}

// Close releases the inner plugin and marks the bridge unusable. Close is
// idempotent; after it returns every cgo export rejects without recreating the
// host, which could otherwise happen through a concurrent export that looked
// the bridge up just before the last reference was released.
func (b *Bridge) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Swap(true) {
		return
	}
	b.logInfof("closing plugin")
	if b.serviceStop != nil {
		close(b.serviceStop)
	}
	b.automationEdits.reset()
	b.controlEdits.reset()
	b.lastEvents = nil
	b.lastParamChanges = nil
	b.resizeMu.Lock()
	b.pendingResize = false
	b.resizeMu.Unlock()
	if b.host == nil {
		b.active = false
		b.editorOpen = false
		b.hostErr = nil
		b.closeLogger()
		return
	}
	if b.editorOpen {
		b.host.CloseEditor()
		b.editorOpen = false
	}
	if b.active {
		b.host.Suspend()
		b.active = false
	}
	if err := b.host.Close(); err != nil {
		b.logWarnf("cannot close inner plugin: %v", err)
	}
	b.host = nil
	b.hostErr = nil
	b.closeLogger()
}

func (b *Bridge) SetSampleRate(rate float64) {
	if rate <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return
	}
	b.logDebugf("VST3 host call: set sample rate %.0f", rate)
	old := b.sampleRate
	b.sampleRate = rate
	if b.host != nil {
		b.host.SetSampleRate(rate)
	}
	if old != rate {
		b.logInfof("sample rate changed: %g -> %g Hz", old, rate)
		b.logStreamStateLocked(true)
	}
}

func (b *Bridge) SetBlockSize(frames int) {
	if frames <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return
	}
	b.logDebugf("VST3 host call: set block size %d", frames)
	old := b.blockSize
	b.blockSize = frames
	if b.host != nil {
		b.host.SetBlockSize(frames)
	}
	if old != frames {
		b.logInfof("buffer size changed: %d -> %d frames", old, frames)
		b.logStreamStateLocked(true)
	}
}

func (b *Bridge) SetActive(state bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return false
	}
	b.ensureHostLocked()
	if b.host == nil || state == b.active {
		return b.host != nil
	}
	b.logDebugf("VST3 host call: set active %t", state)
	if state {
		if err := b.host.Resume(); err != nil {
			b.reportError("cannot activate plugin: %v", err)
			return false
		}
		b.active = true
		b.logInfof("plugin activated")
	} else {
		b.host.Suspend()
		b.active = false
		b.logInfof("plugin deactivated")
	}
	b.logStreamStateLocked(true)
	return true
}

func (b *Bridge) SetProcessing(state bool) bool {
	// Activation is driven by IComponent::setActive; VST3 hosts normally
	// call setActive(true) before setProcessing(true).
	if b.closed.Load() {
		return false
	}
	b.logDebugf("VST3 host call: set processing %t", state)
	return true
}

func (b *Bridge) AudioInputs() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0
	}
	return b.host.Describe().Inputs
}

func (b *Bridge) AudioOutputs() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0
	}
	return b.host.Describe().Outputs
}

func (b *Bridge) CanReceiveMIDI() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	return b.host != nil && b.host.CanReceiveMIDI()
}

func (b *Bridge) CanSendMIDI() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	return b.host != nil && b.host.CanSendMIDI()
}

// LatencySamples reports the inner plugin latency to the VST3 host. An
// unknown latency is reported as zero, which is what a VST3 host expects from
// a plugin that does not implement latency compensation.
func (b *Bridge) LatencySamples() uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0
	}
	samples, ok := b.host.Latency()
	if !ok || samples <= 0 {
		return 0
	}
	if uint64(samples) > uint64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(samples)
}

// TailSamples reports the inner plugin tail to the VST3 host. An unknown tail
// is reported as Vst::kNoTail (zero) so the host does not apply a finite tail
// that the wrapper cannot justify and so an unconfigured wrapper keeps the
// pre-X-27 behaviour. A finite tail of exactly 0xFFFFFFFF is reported as
// kInfiniteTail, which is the only value VST3 reserves for an endless tail.
func (b *Bridge) TailSamples() uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0
	}
	samples, ok := b.host.Tail()
	if !ok {
		return 0
	}
	if samples < 0 {
		// Hosted.InfiniteTail: VST3 represents this as kInfiniteTail.
		return ^uint32(0)
	}
	if uint64(samples) >= uint64(^uint32(0)) {
		return ^uint32(0)
	}
	return uint32(samples)
}

// maxWrapperParams bounds the parameter table the wrapper exposes to the
// outer host. It matches the limit used by ParamCount and the VST3 shim.
const maxWrapperParams = 4096

// ensureParamMapLocked maps the inner parameter space to the ParamIDs the
// outer VST3 host sees. VST3 and CLAP parameters have a stable ID; VST2
// parameters have none, so a plugin that reports 0 (or duplicates) falls back
// to the index space for every parameter (V3-12).
func (b *Bridge) ensureParamMapLocked() {
	if b.paramMapValid {
		return
	}
	b.buildParamMapLocked(b.clampedParamCountLocked())
}

func (b *Bridge) clampedParamCountLocked() int {
	if b.host == nil {
		return 0
	}
	count := b.host.NumParams()
	if count < 0 {
		count = 0
	}
	if count > maxWrapperParams {
		count = maxWrapperParams
	}
	return count
}

func (b *Bridge) buildParamMapLocked(count int) {
	ids := make([]uint32, count)
	indexes := make(map[uint32]int, count)
	useIDs := true
	for index := 0; index < count; index++ {
		id := b.host.ParamInfo(index).ID
		if id == 0 {
			useIDs = false
			break
		}
		ids[index] = id
	}
	if useIDs {
		for index, id := range ids {
			if _, exists := indexes[id]; exists {
				useIDs = false
				break
			}
			indexes[id] = index
		}
	}
	if !useIDs {
		clear(indexes)
		for index := 0; index < count; index++ {
			ids[index] = uint32(index)
			indexes[uint32(index)] = index
		}
	}
	b.paramIDs = ids
	b.paramIndexes = indexes
	b.paramMapValid = true
}

// paramIDLocked returns the outer ParamID for an inner parameter index. A
// host-less bridge is used by unit tests and mirrors the index space.
func (b *Bridge) paramIDLocked(index int) (uint32, bool) {
	if index < 0 {
		return 0, false
	}
	if b.host == nil {
		return uint32(index), true
	}
	b.ensureParamMapLocked()
	if index < len(b.paramIDs) {
		return b.paramIDs[index], true
	}
	return 0, false
}

func (b *Bridge) paramIndexByIDLocked(paramID uint32) (int, bool) {
	b.ensureParamMapLocked()
	index, ok := b.paramIndexes[paramID]
	return index, ok
}

func (b *Bridge) paramCountLocked() int {
	if b.host == nil {
		return 0
	}
	b.ensureParamMapLocked()
	return len(b.paramIDs)
}

// HostParamInfo is the parameter description the outer VST3 host consumes.
// The returned ParamID is the stable inner ID, not the index (V3-12).
func (b *Bridge) HostParamInfo(index int) (pluginhost.ParamInfo, uint32, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.closed.Load() || b.host == nil || index < 0 || index >= b.paramCountLocked() {
		return pluginhost.ParamInfo{}, 0, false
	}
	paramID, ok := b.paramIDLocked(index)
	if !ok {
		return pluginhost.ParamInfo{}, 0, false
	}
	return b.host.ParamInfo(index), paramID, true
}

func (b *Bridge) HostParamValue(paramID uint32) float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.closed.Load() || b.host == nil {
		return 0
	}
	index, ok := b.paramIndexByIDLocked(paramID)
	if !ok {
		return 0
	}
	return float64(b.host.ParamValue(index))
}

func (b *Bridge) HostSetParamValue(paramID uint32, value float64) {
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.closed.Load() || b.host == nil {
		return
	}
	index, ok := b.paramIndexByIDLocked(paramID)
	if !ok {
		return
	}
	b.logDebugf("VST3 host call: set parameter id=%d index=%d value=%.4f", paramID, index, value)
	b.host.SetParamValue(index, float32(value))
}

func (b *Bridge) HostParamDisplay(paramID uint32, value float64) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.closed.Load() || b.host == nil {
		return ""
	}
	index, ok := b.paramIndexByIDLocked(paramID)
	if !ok {
		return ""
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	return b.host.ParamDisplayAt(index, float32(value))
}

func (b *Bridge) HostCanAutomate(paramID uint32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.closed.Load() || b.host == nil {
		return false
	}
	index, ok := b.paramIndexByIDLocked(paramID)
	if !ok {
		return false
	}
	return b.host.CanAutomate(index)
}

// ParamCount and the parameter methods below address the inner index space
// (for state, programs and tests). The outer VST3 host must use HostParamInfo
// and the other Host* methods so the stable ParamID translation is not
// bypassed (V3-12).
func (b *Bridge) ParamCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	return b.paramCountLocked()
}

func (b *Bridge) ParamInfo(index int) (pluginhost.ParamInfo, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || index < 0 || index >= b.paramCountLocked() {
		return pluginhost.ParamInfo{}, false
	}
	return b.host.ParamInfo(index), true
}

func (b *Bridge) ParamValue(index int) float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || index < 0 || index >= b.paramCountLocked() {
		return 0
	}
	return float64(b.host.ParamValue(index))
}

func (b *Bridge) SetParamValue(index int, value float64) {
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || index < 0 || index >= b.host.NumParams() {
		return
	}
	b.host.SetParamValue(index, float32(value))
}

func (b *Bridge) ParamDisplay(index int, value float64) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || index < 0 || index >= b.host.NumParams() {
		return ""
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	return b.host.ParamDisplayAt(index, float32(value))
}

func (b *Bridge) CanAutomate(index int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || index < 0 || index >= b.host.NumParams() {
		return false
	}
	return b.host.CanAutomate(index)
}

func (b *Bridge) ProgramCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0
	}
	count := b.host.NumPrograms()
	if count < 0 {
		return 0
	}
	if count > 4096 {
		count = 4096
	}
	return count
}

func (b *Bridge) Program() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0
	}
	return b.host.Program()
}

func (b *Bridge) SetProgram(index int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host != nil {
		b.logDebugf("VST3 host call: set program %d", index)
		b.host.SetProgram(index)
	}
}

func (b *Bridge) ProgramName(index int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || index < 0 || index >= b.host.NumPrograms() {
		return ""
	}
	return b.host.ProgramName(index)
}

func (b *Bridge) CurrentProgramName() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return ""
	}
	return b.host.CurrentProgramName()
}

func (b *Bridge) GetState() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return nil
	}
	b.logDebugf("VST3 host call: get state")
	b.ensureHostLocked()
	state := wrapperState{Config: b.cfg}
	if b.host != nil {
		if b.host.CanSaveState() {
			if data, err := b.host.State(); err == nil {
				state.InnerChunk = data
			} else {
				b.logWarnf("cannot save inner plugin state: %v", err)
			}
		}
		if state.InnerChunk == nil {
			state.InnerChunk = b.host.GetChunk(false)
		}
		if len(state.InnerChunk) > maxStateChunk {
			b.logWarnf("inner plugin state is too large (%d bytes)", len(state.InnerChunk))
			state.InnerChunk = nil
		}
	}
	count := 0
	if b.host != nil {
		count = b.host.NumParams()
	}
	if count > maxStateParams {
		count = maxStateParams
	}
	state.Params = make([]stateParam, 0, count)
	for index := 0; index < count; index++ {
		info := b.host.ParamInfo(index)
		state.Params = append(state.Params, stateParam{
			ID:    info.ID,
			Index: uint32(index),
			Value: b.host.ParamValue(index),
		})
	}
	data := encodeWrapperState(state)
	b.logStreamStateLocked(true)
	return data
}

// stateSelection is the inner plugin selection this bridge was configured
// with. A state chunk is never allowed to change it (X-14).
func (b *Bridge) stateSelection() pluginhost.PluginSelection {
	return pluginhost.PluginSelection{Path: b.cfg.Plugin, ID: b.cfg.PluginID}
}

// acceptStateSelection reports whether a decoded wrapper state may be applied
// to this bridge. The VST3 host passes the state from a project file, so
// trusting the recorded path would let the file choose which shared library
// is loaded. A state recorded for another plugin, or for another class in the
// same module, is rejected as a whole.
func (b *Bridge) acceptStateSelection(stateCfg config) bool {
	recorded := pluginhost.PluginSelection{Path: stateCfg.Plugin, ID: stateCfg.PluginID}
	if pluginhost.SelectionMatches(recorded, b.stateSelection()) {
		return true
	}
	b.logWarnf("refusing to restore state for a different inner plugin: state = %q (%q), configured = %q (%q)",
		recorded.Path, recorded.ID, b.cfg.Plugin, b.cfg.PluginID)
	return false
}

func (b *Bridge) SetState(data []byte) bool {
	b.logDebugf("VST3 host call: set state (%d bytes)", len(data))
	state, err := decodeWrapperState(data)
	if err != nil {
		b.logWarnf("cannot restore wrapper state: %v", err)
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return false
	}
	if !b.acceptStateSelection(state.Config) {
		return false
	}
	b.ensureHostLocked()
	if b.hostErr != nil {
		// The state cannot be restored into a plugin that never loaded. Do
		// not apply the parameter fallback or the display metadata: a
		// rejected state must leave the bridge untouched (V3-05).
		b.logWarnf("cannot restore wrapper state: %v", b.hostErr)
		return false
	}
	// Only the display metadata follows the state: it is written back by a
	// later GetState. The class information the host already queried stays as
	// it is, and the plugin selection never changes.
	if state.Config.Name != "" {
		b.cfg.Name = state.Config.Name
	}
	if state.Config.Vendor != "" {
		b.cfg.Vendor = state.Config.Vendor
	}
	if state.Config.Product != "" {
		b.cfg.Product = state.Config.Product
	}
	if b.cfg.Name != "" {
		b.name = b.cfg.Name
	}
	restoreStateParams(b.host, state.Params)
	if len(state.InnerChunk) > 0 && b.host != nil {
		if b.host.CanRestoreState() {
			err := b.host.SetState(state.InnerChunk)
			if err == nil {
				b.automationEdits.reset()
				b.controlEdits.reset()
				b.lastParamChanges = nil
				b.paramMapValid = false
				b.ensureParamMapLocked()
				b.logInfof("restored plugin state")
				b.logStreamStateLocked(true)
				return true
			}
			// State saved by an older wrapper contains the raw VST2 chunk
			// rather than the complete-state envelope. Fall back to the
			// legacy chunk path so existing projects still load.
			if legacyErr := b.host.SetChunk(state.InnerChunk, false); legacyErr != nil {
				b.logWarnf("cannot restore inner plugin state: %v (legacy: %v)", err, legacyErr)
				return false
			}
		} else if err := b.host.SetChunk(state.InnerChunk, false); err != nil {
			b.logWarnf("cannot restore inner plugin state: %v", err)
			return false
		}
	}
	// Pending edits belong to the state that was just replaced. Clear them
	// only after the restore succeeded: a rejected state must not consume
	// events that are still waiting for the host, and a partial failure must
	// not silently discard them either.
	b.automationEdits.reset()
	b.controlEdits.reset()
	b.lastParamChanges = nil
	b.paramMapValid = false
	b.ensureParamMapLocked()
	b.logInfof("restored plugin state")
	b.logStreamStateLocked(true)
	return true
}

func (b *Bridge) HasEditor() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	return b.host != nil && b.host.HasEditor()
}

func (b *Bridge) OpenEditor(parent uintptr) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil || b.editorOpen {
		return b.host != nil
	}
	b.logDebugf("VST3 host call: open editor")
	if err := b.host.OpenEditor(parent); err != nil {
		b.logWarnf("cannot open editor: %v", err)
		return false
	}
	b.editorOpen = true
	if width, height, ok := b.host.EditorRect(); ok {
		b.width, b.height = width, height
	}
	b.logInfof("editor opened")
	b.logStreamStateLocked(true)
	return true
}

func (b *Bridge) CloseEditor() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.host != nil && b.editorOpen {
		b.logDebugf("VST3 host call: close editor")
		b.host.CloseEditor()
		b.editorOpen = false
		b.logInfof("editor closed")
		b.logStreamStateLocked(true)
	}
}

func (b *Bridge) EditorIdle() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.host != nil {
		b.host.EditorIdle()
	}
}

// serviceLoop delivers controller gestures every 16 ms. It runs separately
// from the view timer so an outer host that never opens an editor still
// receives beginEdit / endEdit (X-20).
func (b *Bridge) serviceLoop() {
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-b.serviceStop:
			return
		case <-ticker.C:
			b.ServiceIdle()
		}
	}
}

// ServiceIdle flushes the queued controller gestures. The outer host may never call the editor idle
// when no editor is open, so without this a beginEdit / endEdit pair from the
// inner plugin would stay queued forever (X-20).
//
// It deliberately takes no b.mu and runs off the plugin main thread: the
// outer host's handler may re-enter the wrapper and take b.mu, while another
// outer thread may hold b.mu and wait for the plugin main thread. The bridge
// id is immutable after newBridge, and the C++ side re-checks that the
// controller still exists.
func (b *Bridge) ServiceIdle() {
	if b.isClosed() {
		return
	}
	C.pw_vst3_flush_control_edits(C.uint64_t(b.id))
}

func (b *Bridge) EditorSize() (int, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0, 0, false
	}
	if width, height, ok := b.host.EditorRect(); ok {
		b.width, b.height = width, height
	}
	return b.width, b.height, b.width > 0 && b.height > 0
}

func (b *Bridge) EditorCanResize() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	return b.host != nil && b.host.EditorCanResize()
}

func (b *Bridge) CheckEditorSize(width, height int) (int, int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return 0, 0, false
	}
	return b.host.CheckEditorSize(width, height)
}

func (b *Bridge) SetEditorSize(width, height int) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return false
	}
	b.logDebugf("VST3 host call: set editor size %dx%d", width, height)
	if err := b.host.SetEditorSize(width, height); err != nil {
		b.logWarnf("cannot resize editor: %v", err)
		return false
	}
	b.width, b.height = width, height
	b.logInfof("editor resized: %dx%d", width, height)
	b.logStreamStateLocked(true)
	return true
}

// setTransport forwards the outer VST3 host's process context to the inner
// plugin. A null context clears it, matching the VST3 host contract.
func (b *Bridge) setTransport(transport *C.pw_vst3_transport) {
	if transport == nil {
		b.setTransportContext(nil)
		return
	}
	ctx := vst3host.ProcessContext{
		State:                uint32(transport.state),
		SampleRate:           float64(transport.sample_rate),
		ProjectTimeSamples:   int64(transport.project_time_samples),
		SystemTime:           int64(transport.system_time),
		ProjectTimeMusic:     float64(transport.project_time_music),
		BarPositionMusic:     float64(transport.bar_position_music),
		CycleStartMusic:      float64(transport.cycle_start_music),
		CycleEndMusic:        float64(transport.cycle_end_music),
		Tempo:                float64(transport.tempo),
		TimeSigNumerator:     int32(transport.time_sig_numerator),
		TimeSigDenominator:   int32(transport.time_sig_denominator),
		SMPTEOffsetSubframes: int32(transport.smpte_offset_subframes),
		FrameRateFPS:         int32(transport.frame_rate_fps),
		SamplesToNextClock:   int32(transport.samples_to_next_clock),
	}
	b.setTransportContext(&ctx)
}

func (b *Bridge) setTransportContext(ctx *vst3host.ProcessContext) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ensureHostLocked()
	if b.host == nil {
		return
	}
	if ctx == nil {
		b.timeInfo = false
		b.host.SetTimeInfo(nil)
		return
	}
	b.timeInfo = true
	b.host.SetTimeInfo(pluginhost.TimeInfoFromVST3ProcessContext(*ctx))
}

func (b *Bridge) processFloatLocked(frames int, inputs, outputs [][]float32, events []pluginhost.MIDIEvent) bool {
	b.ensureHostLocked()
	if b.host == nil {
		return false
	}
	if !b.active {
		clearFloatOutputs(frames, outputs)
		b.lastEvents = nil
		b.lastParamChanges = nil
		b.reportWarn("plugin is not active; writing silence")
		return true
	}
	b.blocks++
	b.lastFrames = frames
	b.lastPrecision = "float32"
	b.midiInEvents += uint64(len(events))
	out, err := b.host.ProcessFloat(frames, inputs, outputs, events)
	if err != nil {
		b.processFailures++
		b.reportWarn("audio process failed: %v", err)
		b.lastEvents = nil
		b.lastParamChanges = nil
		b.logStreamStateLocked(false)
		return false
	}
	b.lastEvents = out
	b.midiOutEvents += uint64(len(out))
	b.collectOutputParameterChangesLocked()
	b.logStreamStateLocked(false)
	return true
}

func (b *Bridge) processDoubleLocked(frames int, inputs, outputs [][]float64, events []pluginhost.MIDIEvent) bool {
	b.ensureHostLocked()
	if b.host == nil {
		return false
	}
	if !b.active {
		clearDoubleOutputs(frames, outputs)
		b.lastEvents = nil
		b.lastParamChanges = nil
		b.reportWarn("plugin is not active; writing silence")
		return true
	}
	b.blocks++
	b.lastFrames = frames
	b.lastPrecision = "float64"
	b.midiInEvents += uint64(len(events))
	out, err := b.host.ProcessDouble(frames, inputs, outputs, events)
	if err != nil {
		b.processFailures++
		b.reportWarn("audio process failed: %v", err)
		b.lastEvents = nil
		b.lastParamChanges = nil
		b.logStreamStateLocked(false)
		return false
	}
	b.lastEvents = out
	b.midiOutEvents += uint64(len(out))
	b.collectOutputParameterChangesLocked()
	b.logStreamStateLocked(false)
	return true
}

// collectOutputParameterChangesLocked appends the inner plugin's automation
// to the queue the next process call returns to the VST3 host. Keeping
// unconsumed changes lets a process call with a null outputParameterChanges
// deliver them on the next call instead of dropping them.
func (b *Bridge) collectOutputParameterChangesLocked() {
	changes := b.host.TakeOutputParameterChanges()
	count := b.paramCountLocked()
	out := b.lastParamChanges
	for _, change := range changes {
		if change.Index < 0 || change.Index >= count {
			continue
		}
		if len(out) >= maxPendingEditEvents {
			break
		}
		value := change.Value
		if value < 0 {
			value = 0
		}
		if value > 1 {
			value = 1
		}
		change.Value = value
		out = append(out, change)
	}
	b.lastParamChanges = out
}

func clearFloatOutputs(frames int, outputs [][]float32) {
	for ch := range outputs {
		n := frames
		if n > len(outputs[ch]) {
			n = len(outputs[ch])
		}
		clear(outputs[ch][:n])
	}
}

func clearDoubleOutputs(frames int, outputs [][]float64) {
	for ch := range outputs {
		n := frames
		if n > len(outputs[ch]) {
			n = len(outputs[ch])
		}
		clear(outputs[ch][:n])
	}
}

func cFloatChannels(ptrs **C.float, count, frames int) [][]float32 {
	if count <= 0 || frames <= 0 {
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

func cDoubleChannels(ptrs **C.double, count, frames int) [][]float64 {
	if count <= 0 || frames <= 0 {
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

func makeMIDIEvents(events []pluginhost.MIDIEvent) []C.pw_vst3_midi_event {
	if len(events) == 0 {
		return nil
	}
	out := make([]C.pw_vst3_midi_event, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		var cEvent C.pw_vst3_midi_event
		cEvent.frame = C.uint32_t(event.Frame)
		size := len(event.Data)
		if size > int(C.PW_VST3_EVENT_DATA_SIZE) {
			size = int(C.PW_VST3_EVENT_DATA_SIZE)
		}
		cEvent.size = C.uint32_t(size)
		dst := unsafe.Slice((*byte)(unsafe.Pointer(&cEvent.data[0])), size)
		copy(dst, event.Data[:size])
		out = append(out, cEvent)
	}
	return out
}

func midiEventsFromC(events *C.pw_vst3_midi_event, count int) []pluginhost.MIDIEvent {
	if events == nil || count <= 0 {
		return nil
	}
	if count > 4096 {
		count = 4096
	}
	values := unsafe.Slice(events, count)
	out := make([]pluginhost.MIDIEvent, 0, count)
	for _, event := range values {
		size := int(event.size)
		if size <= 0 {
			continue
		}
		if size > int(C.PW_VST3_EVENT_DATA_SIZE) {
			size = int(C.PW_VST3_EVENT_DATA_SIZE)
		}
		data := C.GoBytes(unsafe.Pointer(&event.data[0]), C.int(size))
		out = append(out, pluginhost.MIDIEvent{Frame: int32(event.frame), Data: data})
	}
	return out
}

//export goVST3CreateBridge
func goVST3CreateBridge() C.uint64_t {
	return panicguard.Value("goVST3CreateBridge", reportExportPanic(), func() C.uint64_t {
		return C.uint64_t(newBridge())
	})
}

//export goVST3RetainBridge
func goVST3RetainBridge(id C.uint64_t) C.int {
	b := lookupBridge(uint64(id))
	if b == nil {
		return 0
	}
	return panicguard.Value("goVST3RetainBridge", bridgePanicReport(b), func() C.int {
		if retainBridge(uint64(id)) == nil {
			return 0
		}
		return 1
	})
}

//export goVST3ReleaseBridge
func goVST3ReleaseBridge(id C.uint64_t) {
	b := lookupBridge(uint64(id))
	panicguard.Void("goVST3ReleaseBridge", bridgePanicReport(b), func() {
		releaseBridge(uint64(id))
	})
}

//export goVST3DebugLog
func goVST3DebugLog(id C.uint64_t, message *C.char) {
	if message == nil {
		return
	}
	b := lookupBridge(uint64(id))
	if b == nil {
		return
	}
	panicguard.Void("goVST3DebugLog", bridgePanicReport(b), func() {
		b.logShimDebug(C.GoString(message))
	})
}

//export goVST3Description
func goVST3Description(out *C.pw_vst3_description) C.int {
	return panicguard.Value("goVST3Description", reportExportPanic(), func() C.int {
		if out == nil {
			return 0
		}
		desc := globalDescription()
		if desc.Name == "" {
			desc.Name = "plugwith-vst3"
		}
		if desc.Vendor == "" {
			desc.Vendor = "nyarla"
		}
		if desc.Product == "" {
			desc.Product = desc.Name
		}
		// desc.Version is a byte-packed VST2 vendor version, not a decimal
		// version, so it must not be decoded here. An empty VersionText is
		// left empty; the shim substitutes "1.0.0" for a class that has no
		// version string.
		version := desc.VersionText
		copyCCharArray(&out.name[0], len(out.name), desc.Name)
		copyCCharArray(&out.vendor[0], len(out.vendor), desc.Vendor)
		copyCCharArray(&out.product[0], len(out.product), desc.Product)
		copyCCharArray(&out.version[0], len(out.version), version)
		out.is_instrument = 0
		if desc.IsInstrument {
			out.is_instrument = 1
		}
		out.inputs = C.int32_t(desc.Inputs)
		out.outputs = C.int32_t(desc.Outputs)
		out.midi_input = 0
		out.midi_output = 0
		out.has_editor = 0
		processor, controller := pluginUIDs(desc)
		for i := 0; i < 16; i++ {
			out.processor_id[i] = C.uint8_t(processor[i])
			out.controller_id[i] = C.uint8_t(controller[i])
		}
		return 1
	})
}

// pluginUIDs derives stable VST3 class ids from the wrapper configuration.
// Copies of the wrapper with different sidecar files therefore expose
// different classes, which is required when a host indexes plugins by UID.
//
// The identity prefers the inner plugin's own class / CLAP ID and only uses
// the source path when the format exposes no stable ID. Moving or renaming a
// plugin file therefore keeps the class IDs the host stored in its project
// (X-13).
func pluginUIDs(desc pluginhost.Description) ([16]byte, [16]byte) {
	identity := pluginIdentity(desc)
	processor := classID("processor", identity)
	controller := classID("controller", identity)

	// A VST3 class ID must not be all zero, and the component and controller
	// must not share one ID. SHA-256 truncation makes either case extremely
	// unlikely, but a broken description could still produce a duplicate;
	// rehash with a counter until the two IDs are distinct and non-zero.
	for salt := 1; (isZeroUID(processor) || processor == controller) && salt < 256; salt++ {
		processor = classID("processor", identity+saltSuffix(salt))
	}
	for salt := 1; (isZeroUID(controller) || processor == controller) && salt < 256; salt++ {
		controller = classID("controller", identity+saltSuffix(salt))
	}
	return processor, controller
}

func classID(role, identity string) [16]byte {
	sum := sha256.Sum256([]byte(role + "\x00" + identity))
	var id [16]byte
	copy(id[:], sum[:16])
	return id
}

func saltSuffix(salt int) string {
	return "\x00salt=" + fmt.Sprint(salt)
}

func isZeroUID(id [16]byte) bool {
	for _, value := range id {
		if value != 0 {
			return false
		}
	}
	return true
}

// pluginIdentity is the stable part of the wrapper class ID. SourceID and
// UniqueID identify the inner plugin; the file path is only appended when the
// inner format reports neither.
func pluginIdentity(desc pluginhost.Description) string {
	parts := make([]string, 0, 7)
	if id := strings.TrimSpace(desc.SourceID); id != "" {
		parts = append(parts, "id="+strings.ToLower(id))
	}
	if desc.UniqueID != 0 {
		parts = append(parts, "uid="+fmt.Sprint(desc.UniqueID))
	}
	parts = append(parts,
		"name="+desc.Name,
		"vendor="+desc.Vendor,
		"product="+desc.Product,
		"version="+desc.VersionText,
	)
	if strings.TrimSpace(desc.SourceID) == "" && desc.UniqueID == 0 {
		parts = append(parts, "path="+desc.SourcePath)
	}
	return strings.Join(parts, "\x00")
}

//export goVST3Initialize
func goVST3Initialize(id C.uint64_t) C.int {
	return bridgeValue(uint64(id), "goVST3Initialize", func(b *Bridge) C.int {
		if !b.Initialize() {
			return 0
		}
		return 1
	})
}

//export goVST3SetSampleRate
func goVST3SetSampleRate(id C.uint64_t, rate C.double) {
	bridgeVoid(uint64(id), "goVST3SetSampleRate", func(b *Bridge) {
		b.SetSampleRate(float64(rate))
	})
}

//export goVST3SetBlockSize
func goVST3SetBlockSize(id C.uint64_t, frames C.int32_t) {
	bridgeVoid(uint64(id), "goVST3SetBlockSize", func(b *Bridge) {
		b.SetBlockSize(int(frames))
	})
}

//export goVST3SetActive
func goVST3SetActive(id C.uint64_t, state C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3SetActive", func(b *Bridge) C.int {
		if !b.SetActive(state != 0) {
			return 0
		}
		return 1
	})
}

//export goVST3SetProcessing
func goVST3SetProcessing(id C.uint64_t, state C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3SetProcessing", func(b *Bridge) C.int {
		if !b.SetProcessing(state != 0) {
			return 0
		}
		return 1
	})
}

//export goVST3AudioInputs
func goVST3AudioInputs(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3AudioInputs", func(b *Bridge) C.int32_t {
		return C.int32_t(b.AudioInputs())
	})
}

//export goVST3AudioOutputs
func goVST3AudioOutputs(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3AudioOutputs", func(b *Bridge) C.int32_t {
		return C.int32_t(b.AudioOutputs())
	})
}

//export goVST3CanReceiveMIDI
func goVST3CanReceiveMIDI(id C.uint64_t) C.int {
	return bridgeValue(uint64(id), "goVST3CanReceiveMIDI", func(b *Bridge) C.int {
		if b.CanReceiveMIDI() {
			return 1
		}
		return 0
	})
}

//export goVST3CanSendMIDI
func goVST3CanSendMIDI(id C.uint64_t) C.int {
	return bridgeValue(uint64(id), "goVST3CanSendMIDI", func(b *Bridge) C.int {
		if b.CanSendMIDI() {
			return 1
		}
		return 0
	})
}

//export goVST3LatencySamples
func goVST3LatencySamples(id C.uint64_t) C.uint32_t {
	return bridgeValue(uint64(id), "goVST3LatencySamples", func(b *Bridge) C.uint32_t {
		return C.uint32_t(b.LatencySamples())
	})
}

//export goVST3TailSamples
func goVST3TailSamples(id C.uint64_t) C.uint32_t {
	return bridgeValue(uint64(id), "goVST3TailSamples", func(b *Bridge) C.uint32_t {
		return C.uint32_t(b.TailSamples())
	})
}

//export goVST3ParamCount
func goVST3ParamCount(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3ParamCount", func(b *Bridge) C.int32_t {
		return C.int32_t(b.ParamCount())
	})
}

//export goVST3ParamInfo
func goVST3ParamInfo(id C.uint64_t, index C.int32_t, out *C.pw_vst3_param_info) C.int {
	return bridgeValue(uint64(id), "goVST3ParamInfo", func(b *Bridge) C.int {
		if out == nil {
			return 0
		}
		info, paramID, ok := b.HostParamInfo(int(index))
		if !ok {
			return 0
		}
		*out = C.pw_vst3_param_info{}
		out.id = C.uint32_t(paramID)
		out.step_count = C.int32_t(info.StepCount)
		out.default_normalized = C.double(info.Default)
		out.automatable = 0
		if info.Automatable {
			out.automatable = 1
		}
		out.read_only = 0
		if info.ReadOnly {
			out.read_only = 1
		}
		out.switch_param = 0
		if info.Switch || info.StepCount > 0 {
			out.switch_param = 1
		}
		flags := C.int32_t(0)
		if info.Automatable && !info.ReadOnly {
			flags |= 1 << 0 // ParameterInfo::kCanAutomate
		}
		if info.ReadOnly {
			flags |= 1 << 1 // ParameterInfo::kIsReadOnly
		}
		if info.StepCount > 0 {
			flags |= 1 << 3 // ParameterInfo::kIsList
		}
		if info.ProgramChange {
			flags |= 1 << 15 // ParameterInfo::kIsProgramChange
		}
		out.flags = flags
		copyCCharArray(&out.name[0], len(out.name), info.Name)
		copyCCharArray(&out.short_name[0], len(out.short_name), firstNonEmpty(info.Short, info.Name))
		copyCCharArray(&out.unit[0], len(out.unit), info.Unit)
		return 1
	})
}

//export goVST3ParamValue
func goVST3ParamValue(id C.uint64_t, paramID C.uint32_t) C.double {
	return bridgeValue(uint64(id), "goVST3ParamValue", func(b *Bridge) C.double {
		return C.double(b.HostParamValue(uint32(paramID)))
	})
}

//export goVST3SetParamValue
func goVST3SetParamValue(id C.uint64_t, paramID C.uint32_t, value C.double) {
	bridgeVoid(uint64(id), "goVST3SetParamValue", func(b *Bridge) {
		b.HostSetParamValue(uint32(paramID), float64(value))
	})
}

//export goVST3ParamDisplay
func goVST3ParamDisplay(id C.uint64_t, paramID C.uint32_t, value C.double, out *C.char, capacity C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3ParamDisplay", func(b *Bridge) C.int {
		if out == nil || capacity <= 0 {
			return 0
		}
		text := b.HostParamDisplay(uint32(paramID), float64(value))
		copyCString(unsafe.Slice((*byte)(unsafe.Pointer(out)), int(capacity)), text)
		return 1
	})
}

//export goVST3CanAutomate
func goVST3CanAutomate(id C.uint64_t, paramID C.uint32_t) C.int {
	return bridgeValue(uint64(id), "goVST3CanAutomate", func(b *Bridge) C.int {
		if b.HostCanAutomate(uint32(paramID)) {
			return 1
		}
		return 0
	})
}

//export goVST3ProgramCount
func goVST3ProgramCount(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3ProgramCount", func(b *Bridge) C.int32_t {
		return C.int32_t(b.ProgramCount())
	})
}

//export goVST3Program
func goVST3Program(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3Program", func(b *Bridge) C.int32_t {
		return C.int32_t(b.Program())
	})
}

//export goVST3SetProgram
func goVST3SetProgram(id C.uint64_t, index C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3SetProgram", func(b *Bridge) C.int {
		b.SetProgram(int(index))
		return 1
	})
}

//export goVST3ProgramName
func goVST3ProgramName(id C.uint64_t, index C.int32_t, out *C.char, capacity C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3ProgramName", func(b *Bridge) C.int {
		if out == nil || capacity <= 0 {
			return 0
		}
		name := b.ProgramName(int(index))
		if name == "" {
			return 0
		}
		copyCString(unsafe.Slice((*byte)(unsafe.Pointer(out)), int(capacity)), name)
		return 1
	})
}

//export goVST3CurrentProgramName
func goVST3CurrentProgramName(id C.uint64_t, out *C.char, capacity C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3CurrentProgramName", func(b *Bridge) C.int {
		if out == nil || capacity <= 0 {
			return 0
		}
		name := b.CurrentProgramName()
		if name == "" {
			return 0
		}
		copyCString(unsafe.Slice((*byte)(unsafe.Pointer(out)), int(capacity)), name)
		return 1
	})
}

//export goVST3GetState
func goVST3GetState(id C.uint64_t, out **C.char) C.int32_t {
	return bridgeValue(uint64(id), "goVST3GetState", func(b *Bridge) C.int32_t {
		if out == nil {
			return 0
		}
		data := b.GetState()
		if len(data) == 0 {
			return 0
		}
		memory := C.CBytes(data)
		if memory == nil {
			return 0
		}
		*out = (*C.char)(memory)
		return C.int32_t(len(data))
	})
}

//export goVST3SetState
func goVST3SetState(id C.uint64_t, data *C.char, length C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3SetState", func(b *Bridge) C.int {
		if data == nil || length <= 0 {
			return 0
		}
		bytes := C.GoBytes(unsafe.Pointer(data), length)
		if !b.SetState(bytes) {
			return 0
		}
		return 1
	})
}

//export goVST3HasEditor
func goVST3HasEditor(id C.uint64_t) C.int {
	return bridgeValue(uint64(id), "goVST3HasEditor", func(b *Bridge) C.int {
		if b.HasEditor() {
			return 1
		}
		return 0
	})
}

//export goVST3OpenEditor
func goVST3OpenEditor(id C.uint64_t, parent C.uintptr_t) C.int {
	return bridgeValue(uint64(id), "goVST3OpenEditor", func(b *Bridge) C.int {
		if b.OpenEditor(uintptr(parent)) {
			return 1
		}
		return 0
	})
}

//export goVST3CloseEditor
func goVST3CloseEditor(id C.uint64_t) {
	bridgeVoid(uint64(id), "goVST3CloseEditor", func(b *Bridge) {
		b.CloseEditor()
	})
}

//export goVST3EditorIdle
func goVST3EditorIdle(id C.uint64_t) {
	bridgeVoid(uint64(id), "goVST3EditorIdle", func(b *Bridge) {
		b.EditorIdle()
	})
}

//export goVST3EditorSize
func goVST3EditorSize(id C.uint64_t, width, height *C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3EditorSize", func(b *Bridge) C.int {
		if width == nil || height == nil {
			return 0
		}
		w, h, ok := b.EditorSize()
		if !ok {
			return 0
		}
		*width = C.int32_t(w)
		*height = C.int32_t(h)
		return 1
	})
}

//export goVST3EditorCanResize
func goVST3EditorCanResize(id C.uint64_t) C.int {
	return bridgeValue(uint64(id), "goVST3EditorCanResize", func(b *Bridge) C.int {
		if b.EditorCanResize() {
			return 1
		}
		return 0
	})
}

//export goVST3CheckEditorSize
func goVST3CheckEditorSize(id C.uint64_t, width, height *C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3CheckEditorSize", func(b *Bridge) C.int {
		if width == nil || height == nil {
			return 0
		}
		w, h, ok := b.CheckEditorSize(int(*width), int(*height))
		if !ok {
			return 0
		}
		*width = C.int32_t(w)
		*height = C.int32_t(h)
		return 1
	})
}

//export goVST3SetEditorSize
func goVST3SetEditorSize(id C.uint64_t, width, height C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3SetEditorSize", func(b *Bridge) C.int {
		if b.SetEditorSize(int(width), int(height)) {
			return 1
		}
		return 0
	})
}

//export goVST3TakeEditorResize
func goVST3TakeEditorResize(id C.uint64_t, width, height *C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3TakeEditorResize", func(b *Bridge) C.int {
		if width == nil || height == nil {
			return 0
		}
		w, h, ok := b.takeEditorResize()
		if !ok {
			return 0
		}
		*width = C.int32_t(w)
		*height = C.int32_t(h)
		return 1
	})
}

// processFloatWithRecovery is the testable core of goVST3ProcessFloat. It
// takes the bridge lock with defer so a panic in processFloatLocked releases
// the lock before panicguard converts the panic into a zero result.
func processFloatWithRecovery(b *Bridge, frames int, inputs, outputs [][]float32, events []pluginhost.MIDIEvent) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.processFloatLocked(frames, inputs, outputs, events) {
		return 0
	}
	return 1
}

func processDoubleWithRecovery(b *Bridge, frames int, inputs, outputs [][]float64, events []pluginhost.MIDIEvent) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.processDoubleLocked(frames, inputs, outputs, events) {
		return 0
	}
	return 1
}

//export goVST3SetTransport
func goVST3SetTransport(id C.uint64_t, transport *C.pw_vst3_transport) {
	bridgeVoid(uint64(id), "goVST3SetTransport", func(b *Bridge) {
		b.setTransport(transport)
	})
}

//export goVST3ProcessFloat
func goVST3ProcessFloat(id C.uint64_t, frames C.int32_t, inputs **C.float, inputChannels C.int32_t,
	outputs **C.float, outputChannels C.int32_t, events *C.pw_vst3_midi_event, eventCount C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3ProcessFloat", func(b *Bridge) C.int {
		if frames <= 0 {
			return 0
		}
		in := cFloatChannels(inputs, int(inputChannels), int(frames))
		out := cFloatChannels(outputs, int(outputChannels), int(frames))
		midi := midiEventsFromC(events, int(eventCount))
		return C.int(processFloatWithRecovery(b, int(frames), in, out, midi))
	})
}

//export goVST3ProcessDouble
func goVST3ProcessDouble(id C.uint64_t, frames C.int32_t, inputs **C.double, inputChannels C.int32_t,
	outputs **C.double, outputChannels C.int32_t, events *C.pw_vst3_midi_event, eventCount C.int32_t) C.int {
	return bridgeValue(uint64(id), "goVST3ProcessDouble", func(b *Bridge) C.int {
		if frames <= 0 {
			return 0
		}
		in := cDoubleChannels(inputs, int(inputChannels), int(frames))
		out := cDoubleChannels(outputs, int(outputChannels), int(frames))
		midi := midiEventsFromC(events, int(eventCount))
		return C.int(processDoubleWithRecovery(b, int(frames), in, out, midi))
	})
}

//export goVST3OutputEventCount
func goVST3OutputEventCount(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3OutputEventCount", func(b *Bridge) C.int32_t {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed.Load() {
			return 0
		}
		return C.int32_t(len(b.lastEvents))
	})
}

func outputParameterChangeCount(b *Bridge) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return 0
	}
	return len(b.lastParamChanges)
}

func outputParameterChangeAt(b *Bridge, index int) (pluginhost.ParamChange, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return pluginhost.ParamChange{}, false
	}
	return outputParameterChangeAtLocked(b, index)
}

func outputParameterChangeAtLocked(b *Bridge, index int) (pluginhost.ParamChange, bool) {
	if index < 0 || index >= len(b.lastParamChanges) {
		return pluginhost.ParamChange{}, false
	}
	change := b.lastParamChanges[index]
	if change.Index < 0 {
		return pluginhost.ParamChange{}, false
	}
	return change, true
}

// outputParameterIDAtLocked returns the outer ParamID for a queued output
// parameter change. The change carries the inner index and, when the inner
// format has one, the stable ID (V3-12).
func outputParameterIDAtLocked(b *Bridge, index int) (uint32, bool) {
	_, paramID, ok := outputParameterChangeIDAtLocked(b, index)
	return paramID, ok
}

func outputParameterChangeIDAtLocked(b *Bridge, index int) (pluginhost.ParamChange, uint32, bool) {
	change, ok := outputParameterChangeAtLocked(b, index)
	if !ok {
		return pluginhost.ParamChange{}, 0, false
	}
	paramID, ok := b.paramIDLocked(change.Index)
	if !ok {
		return pluginhost.ParamChange{}, 0, false
	}
	return change, paramID, true
}

func clearOutputParameterChanges(b *Bridge) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return
	}
	b.lastParamChanges = nil
}

//export goVST3OutputParameterChangeCount
func goVST3OutputParameterChangeCount(id C.uint64_t) C.int32_t {
	return bridgeValue(uint64(id), "goVST3OutputParameterChangeCount", func(b *Bridge) C.int32_t {
		return C.int32_t(outputParameterChangeCount(b))
	})
}

//export goVST3OutputParameterChange
func goVST3OutputParameterChange(id C.uint64_t, index C.int32_t, param *C.uint32_t, frame *C.int32_t, value *C.float) C.int {
	return bridgeValue(uint64(id), "goVST3OutputParameterChange", func(b *Bridge) C.int {
		if param == nil || frame == nil || value == nil {
			return 0
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed.Load() {
			return 0
		}
		change, paramID, ok := outputParameterChangeIDAtLocked(b, int(index))
		if !ok {
			return 0
		}
		*param = C.uint32_t(paramID)
		*frame = C.int32_t(change.Frame)
		*value = C.float(change.Value)
		return 1
	})
}

//export goVST3ClearOutputParameterChanges
func goVST3ClearOutputParameterChanges(id C.uint64_t) {
	bridgeVoid(uint64(id), "goVST3ClearOutputParameterChanges", func(b *Bridge) {
		clearOutputParameterChanges(b)
	})
}

//export goVST3OutputEvent
func goVST3OutputEvent(id C.uint64_t, index C.int32_t, frame *C.uint32_t, buffer *C.uint8_t,
	capacity C.uint32_t, size *C.uint32_t) C.int {
	return bridgeValue(uint64(id), "goVST3OutputEvent", func(b *Bridge) C.int {
		if frame == nil || buffer == nil || size == nil {
			return 0
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed.Load() || index < 0 || int(index) >= len(b.lastEvents) {
			return 0
		}
		event := b.lastEvents[index]
		n := len(event.Data)
		if n > int(capacity) {
			n = int(capacity)
		}
		if n <= 0 {
			return 0
		}
		dst := unsafe.Slice((*byte)(unsafe.Pointer(buffer)), n)
		copy(dst, event.Data[:n])
		*frame = C.uint32_t(event.Frame)
		*size = C.uint32_t(n)
		return 1
	})
}

// takeAutomateEvent is the testable core of goVST3TakeAutomateEvent. It
// returns the oldest automation edit with the ParamID the outer host knows.
// Events for an index that no longer exists are skipped (V3-12).
func takeAutomateEvent(b *Bridge) (param uint32, value float32, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return 0, 0, false
	}
	for {
		event, ok := b.takeAutomationEdit()
		if !ok {
			return 0, 0, false
		}
		paramID, ok := b.paramIDLocked(int(event.param))
		if !ok {
			continue
		}
		return paramID, event.value, true
	}
}

// takeControlEvent is the testable core of goVST3TakeControlEvent. It returns
// the oldest controller notification with the outer ParamID. The update
// display notification has no parameter and is always delivered.
func takeControlEvent(b *Bridge) (kind int32, param uint32, value float32, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed.Load() {
		return 0, 0, 0, false
	}
	for {
		event, ok := b.takeControlEdit()
		if !ok {
			return 0, 0, 0, false
		}
		if event.kind == editUpdateDisplay {
			// The inner plugin changed its parameter list, titles or
			// values. Rebuild the index <-> ParamID map before the shim
			// forwards restartComponent to the outer host, so a synchronous
			// getParameterInfo sees the new table.
			b.paramMapValid = false
			return event.kind, 0, event.value, true
		}
		paramID, ok := b.paramIDLocked(int(event.param))
		if !ok {
			continue
		}
		return event.kind, paramID, event.value, true
	}
}

//export goVST3TakeAutomateEvent
func goVST3TakeAutomateEvent(id C.uint64_t, param *C.uint32_t, value *C.float) C.int {
	return bridgeValue(uint64(id), "goVST3TakeAutomateEvent", func(b *Bridge) C.int {
		if param == nil || value == nil {
			return 0
		}
		eventParam, eventValue, ok := takeAutomateEvent(b)
		if !ok {
			return 0
		}
		*param = C.uint32_t(eventParam)
		*value = C.float(eventValue)
		return 1
	})
}

//export goVST3TakeControlEvent
func goVST3TakeControlEvent(id C.uint64_t, kind *C.int32_t, param *C.uint32_t, value *C.float) C.int {
	return bridgeValue(uint64(id), "goVST3TakeControlEvent", func(b *Bridge) C.int {
		if kind == nil || param == nil || value == nil {
			return 0
		}
		eventKind, eventParam, eventValue, ok := takeControlEvent(b)
		if !ok {
			return 0
		}
		*kind = C.int32_t(eventKind)
		*param = C.uint32_t(eventParam)
		*value = C.float(eventValue)
		return 1
	})
}

// templateState owns the inner plugin instance opened while the host queries
// the factory. The first component/controller adopts that instance instead of
// loading the plugin a second time. The instance is intentionally not probed
// via format.Probe: factory queries happen inside the real host process, and
// creating/terminating a short-lived probe instance can crash or hang plugins
// that are not safe to initialize twice.
var templateState struct {
	once   sync.Once
	mu     sync.Mutex
	host   pluginhost.Hosted
	logger *logging.Logger
	// err is the failure that produced the pass-through placeholder in host.
	// The first component / controller that adopts the host must not report a
	// successful initialization (V3-05).
	err  error
	cfg  config
	desc pluginhost.Description
}

func globalDescription() pluginhost.Description {
	templateState.once.Do(func() {
		logger := newLogger()
		cfg := loadConfigFor(logger)
		opts := pluginhost.OpenOptions{
			SampleRate: pluginhost.DefaultSampleRate,
			BlockSize:  pluginhost.DefaultBlockSize,
			Log:        logger,
			KeepLoaded: true,
		}
		if debugEnabled() || (logger != nil && logger.Enabled(logging.LevelDebug)) {
			opts.Debug = func(line string) { logger.Debugf("plugin: %s", line) }
		}
		host, err := pluginhost.Open(cfg, opts)
		if err != nil {
			logger.Errorf("cannot inspect %s: %v", cfg.Plugin, err)
			host = pluginhost.NewNull("plugwith-vst3 (load failed)")
		}
		desc := host.Describe()
		desc.SourcePath = cfg.Plugin
		desc.SourceID = cfg.PluginID
		desc = pluginhost.ApplyConfig(desc, cfg)
		templateState.mu.Lock()
		templateState.host = host
		templateState.logger = logger
		templateState.err = err
		templateState.cfg = cfg
		templateState.desc = desc
		templateState.mu.Unlock()
	})
	return templateState.desc
}

func takeTemplateHost(cfg config) (pluginhost.Hosted, *logging.Logger, error) {
	globalDescription()
	templateState.mu.Lock()
	defer templateState.mu.Unlock()
	if templateState.host == nil {
		return nil, nil, nil
	}
	if templateState.cfg.Plugin != cfg.Plugin || templateState.cfg.PluginID != cfg.PluginID {
		return nil, nil, nil
	}
	host := templateState.host
	logger := templateState.logger
	err := templateState.err
	templateState.host = nil
	templateState.logger = nil
	templateState.err = nil
	return host, logger, err
}

func copyCCharArray(dst *C.char, capacity int, value string) {
	if dst == nil || capacity <= 0 {
		return
	}
	copyCString(unsafe.Slice((*byte)(unsafe.Pointer(dst)), capacity), value)
}

func copyCString(dst []byte, value string) {
	if len(dst) == 0 {
		return
	}
	n := len(value)
	if n > len(dst)-1 {
		n = len(dst) - 1
	}
	copy(dst[:n], value[:n])
	dst[n] = 0
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
