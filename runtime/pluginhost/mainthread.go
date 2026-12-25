package pluginhost

import (
	"errors"
	"fmt"
	"log"
	"math"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyarla/plugwith/lib/vst2"
)

// errMainThreadStopped is returned when a call is dispatched to a main-thread
// executor that has already been shut down.
var errMainThreadStopped = errors.New("plugin main thread is stopped")

// mainThread owns one OS thread for the lifetime of its executor goroutine.
//
// A wrapper plugin is loaded into a host process that calls its entry points
// from whichever thread it likes. Go may schedule the goroutine behind a cgo
// export on a different OS thread for every call, so a wrapper cannot use the
// calling thread for a plugin's main-thread contract. Instead, every VST3 and
// CLAP lifecycle, parameter, state and editor call is dispatched to this
// goroutine, which pins itself with runtime.LockOSThread. CLAP's thread-check
// records this thread when the host is created, and VST3 plugins see the same
// thread from component creation through termination.
type mainThread struct {
	tasks chan mainThreadTask
	stop  chan struct{}
	done  chan struct{}
	wake  chan struct{}

	deferredMu sync.Mutex
	deferred   []*mainThreadHosted

	// services are the hosts that need a periodic idle on the executor even
	// when the outer host never calls the editor idle. The slice is copied
	// before ticking so a service can be added or removed from its tick.
	serviceMu sync.Mutex
	services  []mainThreadService

	stopOnce sync.Once

	// tid is the OS thread id of the executor goroutine. It is set before
	// startMainThread returns and cleared when the executor stops. A
	// non-zero value lets run execute a nested call inline instead of
	// deadlocking on its own task queue.
	tid atomic.Int64
}

type mainThreadTask struct {
	fn   func()
	done chan error
}

// mainThreadService is the periodic hook run by the executor. It is used by
// inner CLAP and VST3 hosts: both need OnMainThread / timers / host requests
// even when the outer host has not opened the editor and therefore never
// calls EditorIdle (X-20).
//
// serviceTick runs pinned to the plugin main thread and may call the plugin.
type mainThreadService interface {
	serviceTick()
}

// mainThreadServiceInterval is the service tick rate. It matches the 16 ms
// timer the VST3 wrapper uses for an editor, so a plugin that relies on its
// GUI timer keeps running without an editor.
const mainThreadServiceInterval = 16 * time.Millisecond

// startMainThread starts the executor and waits until its OS thread is
// pinned. It cannot fail: the only startup work is locking the goroutine and
// publishing the thread id.
func startMainThread() *mainThread {
	m := &mainThread{
		tasks:    make(chan mainThreadTask),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		wake:     make(chan struct{}, 1),
		deferred: make([]*mainThreadHosted, 0, 16),
	}
	ready := make(chan struct{})
	go func() {
		defer close(m.done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		m.tid.Store(int64(currentThreadID()))
		close(ready)
		ticker := time.NewTicker(mainThreadServiceInterval)
		defer ticker.Stop()
		for {
			select {
			case task := <-m.tasks:
				task.done <- executeMainThreadTask(task.fn)
			case <-m.wake:
				m.runDeferred()
			case <-ticker.C:
				m.runServices()
			case <-m.stop:
				return
			}
		}
	}()
	<-ready
	return m
}

// shutdown stops the executor and waits for its OS thread to be released.
// It is used by tests; the wrappers keep the shared executor until exit.
func (m *mainThread) shutdown() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() { close(m.stop) })
	<-m.done
	m.tid.Store(0)
}

// run executes fn on the executor thread and returns any panic caught while
// it ran. A call made from the executor thread itself runs inline, which keeps
// host callbacks that re-enter the wrapper from deadlocking.
func (m *mainThread) run(fn func()) error {
	if m == nil {
		return executeMainThreadTask(fn)
	}
	if tid := int(m.tid.Load()); tid != 0 && currentThreadID() == tid {
		return executeMainThreadTask(fn)
	}
	task := mainThreadTask{fn: fn, done: make(chan error, 1)}
	select {
	case m.tasks <- task:
	case <-m.done:
		return errMainThreadStopped
	}
	select {
	case err := <-task.done:
		return err
	case <-m.done:
		return errMainThreadStopped
	}
}

// scheduleParamFlush queues a host's pending parameter writes on the
// executor without waiting for it. It is called from the audio thread after
// SetParamValue has already updated the cache, so the queue append and wake
// are the only work done there.
func (m *mainThread) scheduleParamFlush(host *mainThreadHosted) {
	if m == nil {
		host.flushParamWrites()
		return
	}
	m.deferredMu.Lock()
	m.deferred = append(m.deferred, host)
	m.deferredMu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// runDeferred drains one host at a time so flushParamWrites can enqueue new
// work without sharing the deferred slice with the producer.
func (m *mainThread) runDeferred() {
	for {
		m.deferredMu.Lock()
		count := len(m.deferred)
		if count == 0 {
			m.deferredMu.Unlock()
			return
		}
		host := m.deferred[count-1]
		m.deferred = m.deferred[:count-1]
		m.deferredMu.Unlock()
		host.flushParamWrites()
	}
}

// addService registers a host for periodic main-thread idling. It must be
// called before the host is used from other goroutines; newMainThreadHosted
// does that while the host is still private.
func (m *mainThread) addService(service mainThreadService) {
	if m == nil || service == nil {
		return
	}
	m.serviceMu.Lock()
	m.services = append(m.services, service)
	m.serviceMu.Unlock()
}

// removeService stops the periodic idle of a host that is being closed. It is
// safe to call more than once.
func (m *mainThread) removeService(service mainThreadService) {
	if m == nil || service == nil {
		return
	}
	m.serviceMu.Lock()
	for index, registered := range m.services {
		if registered == service {
			m.services = append(m.services[:index], m.services[index+1:]...)
			break
		}
	}
	m.serviceMu.Unlock()
}

// runServices ticks every registered service in registration order. The
// executor runs each tick with panic recovery so one broken plugin cannot
// stop the others or the executor itself.
func (m *mainThread) runServices() {
	services := m.snapshotServices()
	for _, service := range services {
		if err := executeMainThreadTask(service.serviceTick); err != nil {
			if reporter, ok := service.(interface{ reportServiceError(error) }); ok {
				reporter.reportServiceError(err)
			} else {
				log.Printf("plugin main-thread service: %v", err)
			}
		}
	}
}

func (m *mainThread) snapshotServices() []mainThreadService {
	m.serviceMu.Lock()
	defer m.serviceMu.Unlock()
	if len(m.services) == 0 {
		return nil
	}
	return append([]mainThreadService(nil), m.services...)
}

func (m *mainThread) isCurrentThread() bool {
	if m == nil {
		return true
	}
	tid := int(m.tid.Load())
	return tid != 0 && currentThreadID() == tid
}

type mainThreadPanicError struct {
	message string
}

func (e *mainThreadPanicError) Error() string { return e.message }

func executeMainThreadTask(fn func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = &mainThreadPanicError{
				message: fmt.Sprintf("panic on the plugin main thread: %v\n%s", recovered, debug.Stack()),
			}
		}
	}()
	fn()
	return nil
}

func isMainThreadPanic(err error) bool {
	var panicErr *mainThreadPanicError
	return errors.As(err, &panicErr)
}

// sharedMainThread is the single main thread for every inner VST3 and CLAP
// plugin in a wrapper process. One process-level thread matches the host
// model the plugins expect: several plugin instances still see the same
// "main thread". It also keeps the thread alive across factory probes and
// template instances, which are adopted by the first real wrapper instance.
var sharedMainThread = sync.OnceValue(func() *mainThread {
	return startMainThread()
})

func pluginMainThread() *mainThread {
	return sharedMainThread()
}

// maxCachedParams bounds the parameter table cached by mainThreadHosted. It
// matches the limit the wrappers expose to their outer hosts.
const maxCachedParams = 4096

// paramSnapshot is the immutable parameter table published to the audio
// thread. Values live next to the descriptors so a single atomic load gives a
// reader a consistent index space. Updates to individual values use the
// atomics in place; descriptor changes replace the whole snapshot.
type paramSnapshot struct {
	infos  []ParamInfo
	values []atomic.Uint32
}

func (s *paramSnapshot) value(index int) float32 {
	if s == nil || index < 0 || index >= len(s.values) {
		return 0
	}
	return math.Float32frombits(s.values[index].Load())
}

type audioThreadParamWriter interface {
	ParamWritesAreAudioSafe()
	QueueParamValue(index int, value float32)
}

// paramTableDirtyReporter is implemented by inner adapters that rebuild their
// parameter list outside EditorIdle. The main-thread service uses it to
// refresh the wrapper cache only when the list actually changed, instead of
// comparing every descriptor on every tick.
type paramTableDirtyReporter interface {
	TakeParamTableDirty() bool
}

type paramWrite struct {
	index int
	value float32
}

// mainThreadHosted dispatches every Hosted method that is not audio-thread
// work to the shared main thread. ProcessFloat and ProcessDouble deliberately
// stay on the caller's thread: they are called from the host's audio thread
// and must not wait for the GUI/main thread.
//
// Parameter reads are served from a cache built when the inner plugin is
// opened (X-31). The outer host can query NumParams, ParamInfo, ParamValue,
// ParamName, ParamLabel and CanAutomate from its audio thread without waiting
// for the main-thread executor. Writes, state, editor and lifecycle calls keep
// dispatching.
type mainThreadHosted struct {
	Hosted

	main   *mainThread
	logger logSink

	params atomic.Pointer[paramSnapshot]

	// serviceClosed records that Close removed the host from the main-thread
	// service registry.
	serviceClosed atomic.Bool

	// Parameter writes from a non-main thread are queued and drained by the
	// executor. The ring is fixed and preallocated so SetParamValue does not
	// allocate on the audio thread (X-06). CLAP has a truly queue-only
	// inline path; inner VST2 and VST3 use this deferred ring.
	writeMu        sync.Mutex
	writeRing      []paramWrite
	writeHead      int
	writeCount     int
	flushScheduled atomic.Bool
	audioSafeWrite bool

	mu       sync.Mutex
	lastErr  string
	errCount int
}

func newMainThreadHosted(inner Hosted, main *mainThread, logger *log.Logger) Hosted {
	return newMainThreadHostedWithLogger(inner, main, stdLogSink(logger))
}

func newMainThreadHostedWithLogger(inner Hosted, main *mainThread, logger logSink) Hosted {
	h := &mainThreadHosted{
		Hosted:    inner,
		main:      main,
		logger:    logger,
		writeRing: make([]paramWrite, maxCachedParams),
	}
	if _, ok := inner.(audioThreadParamWriter); ok {
		h.audioSafeWrite = true
	}
	if err := h.main.run(h.rebuildParamsLocked); err != nil {
		h.report("parameter cache", err)
	}
	h.main.addService(h)
	return h
}

// serviceTick is the periodic idle run by the main-thread executor. It gives
// inner CLAP and VST3 plugins their OnMainThread / timer / host-request work
// even when the outer host never opens an editor (X-20).
func (h *mainThreadHosted) serviceTick() {
	if h.serviceClosed.Load() {
		return
	}
	if err := h.main.run(h.serviceTickLocked); err != nil {
		h.report("main-thread service", err)
	}
}

// serviceTickLocked runs on the plugin main thread. EditorIdle handles the
// inner CLAP / VST3 host requests, timers and restart flags.
func (h *mainThreadHosted) serviceTickLocked() {
	h.flushParamWrites()
	h.Hosted.EditorIdle()
	if reporter, ok := h.Hosted.(paramTableDirtyReporter); ok && reporter.TakeParamTableDirty() {
		h.rebuildParamsLocked()
	}
}

// RefreshParameters rebuilds the parameter cache of a dispatched host. The
// wrappers call it after an operation that may rescan parameters outside an
// EditorIdle, such as restoring state or adopting a template instance.
func RefreshParameters(hosted Hosted) {
	if h, ok := hosted.(*mainThreadHosted); ok {
		h.refreshParams()
	}
}

func (h *mainThreadHosted) refreshParams() {
	if err := h.main.run(h.refreshParamsIfChangedLocked); err != nil {
		h.report("parameter cache", err)
	}
}

// rebuildParamsLocked replaces the snapshot. It must run on the plugin main
// thread because NumParams, ParamInfo and ParamValue may reach the plugin.
func (h *mainThreadHosted) rebuildParamsLocked() {
	count := h.Hosted.NumParams()
	if count < 0 {
		count = 0
	}
	if count > maxCachedParams {
		count = maxCachedParams
	}
	snapshot := &paramSnapshot{
		infos:  make([]ParamInfo, count),
		values: make([]atomic.Uint32, count),
	}
	for index := 0; index < count; index++ {
		snapshot.infos[index] = h.Hosted.ParamInfo(index)
		snapshot.values[index].Store(math.Float32bits(h.Hosted.ParamValue(index)))
	}
	h.params.Store(snapshot)
}

// refreshParamsIfChangedLocked keeps a stable cache when only values changed
// and rebuilds it after a parameter rescan. It must run on the plugin main
// thread.
func (h *mainThreadHosted) refreshParamsIfChangedLocked() {
	snapshot := h.params.Load()
	count := h.Hosted.NumParams()
	if count < 0 {
		count = 0
	}
	if count > maxCachedParams {
		count = maxCachedParams
	}
	if snapshot == nil || len(snapshot.infos) != count {
		h.rebuildParamsLocked()
		return
	}
	for index := 0; index < count; index++ {
		if !sameParamDescriptor(snapshot.infos[index], h.Hosted.ParamInfo(index)) {
			h.rebuildParamsLocked()
			return
		}
	}
	h.refreshParamValuesLocked(snapshot)
}

// refreshParamValuesLocked updates the values of an existing snapshot without
// rebuilding its descriptors. It must run on the plugin main thread.
func (h *mainThreadHosted) refreshParamValuesLocked(snapshot *paramSnapshot) {
	if snapshot == nil {
		return
	}
	for index := range snapshot.values {
		snapshot.values[index].Store(math.Float32bits(h.Hosted.ParamValue(index)))
	}
}

func sameParamDescriptor(a, b ParamInfo) bool {
	a.Value = 0
	b.Value = 0
	return a == b
}

func (h *mainThreadHosted) storeParamValue(index int, value float32) {
	snapshot := h.params.Load()
	if snapshot == nil || index < 0 || index >= len(snapshot.values) {
		return
	}
	snapshot.values[index].Store(math.Float32bits(value))
}

func (h *mainThreadHosted) storeParamChanges(changes []ParamChange) {
	snapshot := h.params.Load()
	if snapshot == nil {
		return
	}
	for _, change := range changes {
		if change.Index < 0 || change.Index >= len(snapshot.values) {
			continue
		}
		snapshot.values[change.Index].Store(math.Float32bits(change.Value))
	}
}

func (h *mainThreadHosted) reportServiceError(err error) {
	h.report("main-thread service", err)
}

func (h *mainThreadHosted) report(op string, err error) {
	if err == nil {
		return
	}
	message := op + ": " + err.Error()
	h.mu.Lock()
	if message == h.lastErr {
		h.errCount++
		if h.errCount%1000 != 0 {
			h.mu.Unlock()
			return
		}
	} else {
		h.lastErr = message
		h.errCount = 0
	}
	h.mu.Unlock()
	if isMainThreadPanic(err) {
		h.logger.Errorf("plugin main-thread call panicked: %s", message)
		return
	}
	h.logger.Warnf("plugin main-thread call failed: %s", message)
}

func (h *mainThreadHosted) run(op string, fn func()) {
	h.report(op, h.main.run(fn))
}

func (h *mainThreadHosted) runErr(op string, fn func() error) error {
	var result error
	err := h.main.run(func() { result = fn() })
	if err != nil {
		h.report(op, err)
		return err
	}
	return result
}

func (h *mainThreadHosted) SetCallbacks(callbacks Callbacks) {
	h.run("set callbacks", func() { h.Hosted.SetCallbacks(callbacks) })
}

func (h *mainThreadHosted) Describe() (description Description) {
	h.run("describe", func() { description = h.Hosted.Describe() })
	return description
}

// NumParams returns the cached parameter count. It never dispatches, so the
// outer host may call it from its audio thread (X-31).
func (h *mainThreadHosted) NumParams() (count int) {
	if snapshot := h.params.Load(); snapshot != nil {
		return len(snapshot.infos)
	}
	h.run("parameter count", func() { count = h.Hosted.NumParams() })
	return count
}

// ParamInfo returns the cached descriptor and current cached value. It never
// dispatches to the main thread (X-31).
func (h *mainThreadHosted) ParamInfo(index int) (info ParamInfo) {
	if snapshot := h.params.Load(); snapshot != nil {
		if index < 0 || index >= len(snapshot.infos) {
			return ParamInfo{}
		}
		info = snapshot.infos[index]
		info.Value = snapshot.value(index)
		return info
	}
	h.run("parameter info", func() { info = h.Hosted.ParamInfo(index) })
	return info
}

// ParamValue returns the last cached value. It never dispatches to the main
// thread (X-31).
func (h *mainThreadHosted) ParamValue(index int) (value float32) {
	if snapshot := h.params.Load(); snapshot != nil {
		return snapshot.value(index)
	}
	h.run("parameter value", func() { value = h.Hosted.ParamValue(index) })
	return value
}

func (h *mainThreadHosted) SetParamValue(index int, value float32) {
	if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
		return
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	if snapshot := h.params.Load(); snapshot != nil {
		if index < 0 || index >= len(snapshot.infos) || snapshot.infos[index].ReadOnly {
			return
		}
		h.storeParamValue(index, value)
		// A write from the audio thread must never wait for the main thread.
		// CLAP scans cached descriptors only and appends to lib/clap's fixed
		// audio ring, so it can be written inline. VST2 and VST3 go through
		// the deferred queue and are drained by the executor (X-31).
		if h.main.isCurrentThread() {
			h.applyParamWrite(index, value)
			return
		}
		if h.audioSafeWrite {
			h.applyAudioParamWrite(index, value)
			return
		}
		// VST3 inner plugins update their edit controller, so the write is
		// deferred to the shared main thread. The caller (possibly the audio
		// thread) never waits for that dispatch (X-31).
		h.enqueueParamWrite(index, value)
		h.scheduleParamFlush()
		return
	}
	h.run("set parameter", func() { h.Hosted.SetParamValue(index, value) })
}

// applyAudioParamWrite uses the inner adapter's queue-only parameter path.
// CLAP's implementation only reads its cached descriptor and appends to a
// fixed ring; it does not call clap.params or wait for the main thread.
func (h *mainThreadHosted) applyAudioParamWrite(index int, value float32) {
	writer, ok := h.Hosted.(audioThreadParamWriter)
	if !ok {
		return
	}
	if err := executeMainThreadTask(func() { writer.QueueParamValue(index, value) }); err != nil {
		h.report("queue parameter", err)
	}
}

func (h *mainThreadHosted) applyParamWrite(index int, value float32) {
	var applied float32
	if err := executeMainThreadTask(func() {
		h.Hosted.SetParamValue(index, value)
		applied = h.Hosted.ParamValue(index)
	}); err != nil {
		h.report("set parameter", err)
		return
	}
	// Do not overwrite a newer value that was queued while this write was
	// being applied. The cache is updated immediately in SetParamValue.
	if snapshot := h.params.Load(); snapshot != nil && index >= 0 && index < len(snapshot.values) {
		if snapshot.value(index) == value {
			snapshot.values[index].Store(math.Float32bits(applied))
		}
	}
}

func (h *mainThreadHosted) enqueueParamWrite(index int, value float32) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if len(h.writeRing) == 0 {
		return
	}
	if h.writeCount == len(h.writeRing) {
		// Drop the oldest write; the newest value per parameter is what a
		// passive host would apply anyway.
		h.writeRing[h.writeHead] = paramWrite{index: index, value: value}
		h.writeHead = (h.writeHead + 1) % len(h.writeRing)
		return
	}
	position := (h.writeHead + h.writeCount) % len(h.writeRing)
	h.writeRing[position] = paramWrite{index: index, value: value}
	h.writeCount++
}

func (h *mainThreadHosted) nextParamWrite() (paramWrite, bool) {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	if h.writeCount == 0 {
		return paramWrite{}, false
	}
	write := h.writeRing[h.writeHead]
	h.writeHead = (h.writeHead + 1) % len(h.writeRing)
	h.writeCount--
	return write, true
}

func (h *mainThreadHosted) hasPendingParamWrites() bool {
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	return h.writeCount != 0
}

func (h *mainThreadHosted) clearParamWrites() {
	h.writeMu.Lock()
	h.writeHead = 0
	h.writeCount = 0
	h.writeMu.Unlock()
	h.flushScheduled.Store(false)
}

func (h *mainThreadHosted) scheduleParamFlush() {
	if h.main == nil {
		h.flushParamWrites()
		return
	}
	if !h.flushScheduled.CompareAndSwap(false, true) {
		return
	}
	h.main.scheduleParamFlush(h)
}

func (h *mainThreadHosted) flushParamWrites() {
	h.drainParamWrites(h.applyParamWrite)
}

func (h *mainThreadHosted) drainParamWrites(apply func(int, float32)) {
	for {
		write, ok := h.nextParamWrite()
		if !ok {
			break
		}
		apply(write.index, write.value)
	}
	h.flushScheduled.Store(false)
	if h.hasPendingParamWrites() {
		h.scheduleParamFlush()
	}
}

func (h *mainThreadHosted) ParamDisplay(index int) (text string) {
	h.run("parameter display", func() { text = h.Hosted.ParamDisplay(index) })
	return text
}

func (h *mainThreadHosted) ParamDisplayAt(index int, value float32) (text string) {
	h.run("parameter display at value", func() { text = h.Hosted.ParamDisplayAt(index, value) })
	return text
}

func (h *mainThreadHosted) ParamLabel(index int) (label string) {
	if snapshot := h.params.Load(); snapshot != nil {
		if index < 0 || index >= len(snapshot.infos) {
			return ""
		}
		return snapshot.infos[index].Unit
	}
	h.run("parameter label", func() { label = h.Hosted.ParamLabel(index) })
	return label
}

func (h *mainThreadHosted) ParamName(index int) (name string) {
	if snapshot := h.params.Load(); snapshot != nil {
		if index < 0 || index >= len(snapshot.infos) {
			return ""
		}
		return snapshot.infos[index].Name
	}
	h.run("parameter name", func() { name = h.Hosted.ParamName(index) })
	return name
}

func (h *mainThreadHosted) CanAutomate(index int) (ok bool) {
	if snapshot := h.params.Load(); snapshot != nil {
		if index < 0 || index >= len(snapshot.infos) {
			return false
		}
		return snapshot.infos[index].Automatable
	}
	h.run("parameter automation", func() { ok = h.Hosted.CanAutomate(index) })
	return ok
}

func (h *mainThreadHosted) NumPrograms() (count int) {
	h.run("program count", func() { count = h.Hosted.NumPrograms() })
	return count
}

func (h *mainThreadHosted) Program() (program int) {
	h.run("current program", func() { program = h.Hosted.Program() })
	return program
}

func (h *mainThreadHosted) SetProgram(index int) {
	h.run("set program", func() {
		h.flushParamWrites()
		h.Hosted.SetProgram(index)
		h.refreshParamValuesLocked(h.params.Load())
	})
}

func (h *mainThreadHosted) ProgramName(index int) (name string) {
	h.run("program name", func() { name = h.Hosted.ProgramName(index) })
	return name
}

func (h *mainThreadHosted) CurrentProgramName() (name string) {
	h.run("current program name", func() { name = h.Hosted.CurrentProgramName() })
	return name
}

func (h *mainThreadHosted) SetCurrentProgramName(name string) {
	h.run("set current program name", func() { h.Hosted.SetCurrentProgramName(name) })
}

func (h *mainThreadHosted) CanReceiveMIDI() (ok bool) {
	h.run("MIDI input capability", func() { ok = h.Hosted.CanReceiveMIDI() })
	return ok
}

func (h *mainThreadHosted) CanSendMIDI() (ok bool) {
	h.run("MIDI output capability", func() { ok = h.Hosted.CanSendMIDI() })
	return ok
}

func (h *mainThreadHosted) GetChunk(isProgram bool) (chunk []byte) {
	h.run("get state", func() {
		h.flushParamWrites()
		chunk = h.Hosted.GetChunk(isProgram)
	})
	return chunk
}

func (h *mainThreadHosted) SetChunk(data []byte, isProgram bool) error {
	return h.runErr("set state", func() error {
		h.clearParamWrites()
		if err := h.Hosted.SetChunk(data, isProgram); err != nil {
			return err
		}
		h.refreshParamsIfChangedLocked()
		return nil
	})
}

func (h *mainThreadHosted) State() ([]byte, error) {
	var data []byte
	var stateErr error
	err := h.main.run(func() {
		h.flushParamWrites()
		data, stateErr = h.Hosted.State()
	})
	if err != nil {
		h.report("get complete state", err)
		return nil, err
	}
	if stateErr != nil {
		h.report("get complete state", stateErr)
		return nil, stateErr
	}
	return data, nil
}

func (h *mainThreadHosted) SetState(data []byte) error {
	return h.runErr("set complete state", func() error {
		h.clearParamWrites()
		if err := h.Hosted.SetState(data); err != nil {
			return err
		}
		h.refreshParamsIfChangedLocked()
		return nil
	})
}

func (h *mainThreadHosted) CanSaveState() (ok bool) {
	h.run("save state capability", func() { ok = h.Hosted.CanSaveState() })
	return ok
}

func (h *mainThreadHosted) CanRestoreState() (ok bool) {
	h.run("restore state capability", func() { ok = h.Hosted.CanRestoreState() })
	return ok
}

func (h *mainThreadHosted) Latency() (samples int, ok bool) {
	h.run("latency", func() { samples, ok = h.Hosted.Latency() })
	return samples, ok
}

func (h *mainThreadHosted) Tail() (samples int, ok bool) {
	h.run("tail", func() { samples, ok = h.Hosted.Tail() })
	return samples, ok
}

// SetTimeInfo stays on the caller's thread. Transport is supplied from the
// audio thread immediately before processing and must not wait for the main
// thread. The inline call still uses the task panic guard so a broken inner
// plugin cannot unwind into the wrapper's cgo export.
func (h *mainThreadHosted) SetTimeInfo(info *vst2.TimeInfo) {
	if err := executeMainThreadTask(func() { h.Hosted.SetTimeInfo(info) }); err != nil {
		h.report("set time info", err)
	}
}

// TakeOutputParameterChanges stays on the caller's thread for the same reason
// as SetTimeInfo: it drains automation produced by the process call that just
// returned.
func (h *mainThreadHosted) TakeOutputParameterChanges() (changes []ParamChange) {
	if err := executeMainThreadTask(func() {
		changes = h.Hosted.TakeOutputParameterChanges()
		h.storeParamChanges(changes)
	}); err != nil {
		h.report("take output parameter changes", err)
		return nil
	}
	return changes
}

func (h *mainThreadHosted) SupportsDouble() (ok bool) {
	h.run("sample format capability", func() { ok = h.Hosted.SupportsDouble() })
	return ok
}

func (h *mainThreadHosted) SetSampleRate(rate float64) {
	h.run("set sample rate", func() { h.Hosted.SetSampleRate(rate) })
}

func (h *mainThreadHosted) SetBlockSize(frames int) {
	h.run("set block size", func() { h.Hosted.SetBlockSize(frames) })
}

func (h *mainThreadHosted) Resume() error {
	return h.runErr("resume", func() error {
		h.flushParamWrites()
		if err := h.Hosted.Resume(); err != nil {
			return err
		}
		h.refreshParamValuesLocked(h.params.Load())
		return nil
	})
}

func (h *mainThreadHosted) Suspend() {
	h.run("suspend", func() { h.Hosted.Suspend() })
}

func (h *mainThreadHosted) HasEditor() (ok bool) {
	h.run("editor capability", func() { ok = h.Hosted.HasEditor() })
	return ok
}

func (h *mainThreadHosted) EditorRect() (width, height int, ok bool) {
	h.run("editor rectangle", func() { width, height, ok = h.Hosted.EditorRect() })
	return width, height, ok
}

func (h *mainThreadHosted) EditorCanResize() (ok bool) {
	h.run("editor resize capability", func() { ok = h.Hosted.EditorCanResize() })
	return ok
}

func (h *mainThreadHosted) CheckEditorSize(width, height int) (checkedWidth, checkedHeight int, ok bool) {
	h.run("check editor size", func() {
		checkedWidth, checkedHeight, ok = h.Hosted.CheckEditorSize(width, height)
	})
	return checkedWidth, checkedHeight, ok
}

func (h *mainThreadHosted) SetEditorSize(width, height int) error {
	return h.runErr("set editor size", func() error { return h.Hosted.SetEditorSize(width, height) })
}

func (h *mainThreadHosted) OpenEditor(parent uintptr) error {
	return h.runErr("open editor", func() error { return h.Hosted.OpenEditor(parent) })
}

func (h *mainThreadHosted) CloseEditor() {
	h.run("close editor", func() { h.Hosted.CloseEditor() })
}

func (h *mainThreadHosted) EditorIdle() {
	h.run("editor idle", func() {
		h.flushParamWrites()
		h.Hosted.EditorIdle()
		// Editor idle is where the inner CLAP and VST3 adapters apply
		// parameter rescans and restartComponent flags. Keep the cached
		// table in step without adding a separate dispatch.
		h.refreshParamsIfChangedLocked()
	})
}

func (h *mainThreadHosted) Close() error {
	if h.serviceClosed.CompareAndSwap(false, true) {
		h.main.removeService(h)
	}
	h.clearParamWrites()
	var closeErr error
	err := h.main.run(func() { closeErr = h.Hosted.Close() })
	if err != nil {
		h.report("close", err)
		return err
	}
	return closeErr
}

// ProcessFloat runs on the host's audio thread. It is intentionally not
// dispatched to the main thread.
func (h *mainThreadHosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	return h.Hosted.ProcessFloat(frames, inputs, outputs, events)
}

// ProcessDouble runs on the host's audio thread. It is intentionally not
// dispatched to the main thread.
func (h *mainThreadHosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	return h.Hosted.ProcessDouble(frames, inputs, outputs, events)
}
