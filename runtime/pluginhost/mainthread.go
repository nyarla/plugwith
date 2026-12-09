package pluginhost

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"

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

// startMainThread starts the executor and waits until its OS thread is
// pinned. It cannot fail: the only startup work is locking the goroutine and
// publishing the thread id.
func startMainThread() *mainThread {
	m := &mainThread{
		tasks: make(chan mainThreadTask),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	ready := make(chan struct{})
	go func() {
		defer close(m.done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		m.tid.Store(int64(currentThreadID()))
		close(ready)
		for {
			select {
			case task := <-m.tasks:
				task.done <- executeMainThreadTask(task.fn)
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

func executeMainThreadTask(fn func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic on the plugin main thread: %v\n%s", recovered, debug.Stack())
		}
	}()
	fn()
	return nil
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

// mainThreadHosted dispatches every Hosted method that is not audio-thread
// work to the shared main thread. ProcessFloat and ProcessDouble deliberately
// stay on the caller's thread: they are called from the host's audio thread
// and must not wait for the GUI/main thread.
type mainThreadHosted struct {
	Hosted

	main   *mainThread
	logger *log.Logger

	mu       sync.Mutex
	lastErr  string
	errCount int
}

func newMainThreadHosted(inner Hosted, main *mainThread, logger *log.Logger) Hosted {
	if logger == nil {
		logger = log.Default()
	}
	return &mainThreadHosted{Hosted: inner, main: main, logger: logger}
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
	h.logger.Printf("plugin main-thread call failed: %s", message)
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

func (h *mainThreadHosted) NumParams() (count int) {
	h.run("parameter count", func() { count = h.Hosted.NumParams() })
	return count
}

func (h *mainThreadHosted) ParamInfo(index int) (info ParamInfo) {
	h.run("parameter info", func() { info = h.Hosted.ParamInfo(index) })
	return info
}

func (h *mainThreadHosted) ParamValue(index int) (value float32) {
	h.run("parameter value", func() { value = h.Hosted.ParamValue(index) })
	return value
}

func (h *mainThreadHosted) SetParamValue(index int, value float32) {
	h.run("set parameter", func() { h.Hosted.SetParamValue(index, value) })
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
	h.run("parameter label", func() { label = h.Hosted.ParamLabel(index) })
	return label
}

func (h *mainThreadHosted) ParamName(index int) (name string) {
	h.run("parameter name", func() { name = h.Hosted.ParamName(index) })
	return name
}

func (h *mainThreadHosted) CanAutomate(index int) (ok bool) {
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
	h.run("set program", func() { h.Hosted.SetProgram(index) })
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
	h.run("get state", func() { chunk = h.Hosted.GetChunk(isProgram) })
	return chunk
}

func (h *mainThreadHosted) SetChunk(data []byte, isProgram bool) error {
	return h.runErr("set state", func() error { return h.Hosted.SetChunk(data, isProgram) })
}

func (h *mainThreadHosted) State() ([]byte, error) {
	var data []byte
	var stateErr error
	err := h.main.run(func() { data, stateErr = h.Hosted.State() })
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
	return h.runErr("set complete state", func() error { return h.Hosted.SetState(data) })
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
	return h.runErr("resume", func() error { return h.Hosted.Resume() })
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
	h.run("editor idle", func() { h.Hosted.EditorIdle() })
}

func (h *mainThreadHosted) Close() error {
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
