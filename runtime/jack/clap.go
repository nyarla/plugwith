package jack

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nyarla/plugwith/format/clap"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/internal/audiobuf"
	"github.com/nyarla/plugwith/internal/audiostop"
	"github.com/nyarla/plugwith/internal/midi"
	"github.com/nyarla/plugwith/internal/reactivate"
	"github.com/nyarla/plugwith/logging"
	jacklib "github.com/xthexder/go-jack"
)

// defaultMaxBlock is the smallest maximum block size the CLAP plugin is
// activated with. JACK may grow its buffer without a reactivation; larger
// blocks are split by clap.Instance.Process.
const defaultMaxBlock = 8192

// audioStopTimeout bounds how long the main thread waits for the JACK process
// callback to run stop_processing. If JACK has already stopped calling us there
// is no audio thread left to make that call.
const audioStopTimeout = 500 * time.Millisecond

// errCLAPProcess is the stable prefix for process failures queued from the
// realtime callback.
var errCLAPProcess = errors.New("CLAP process failed")

// clapRuntime owns the JACK client and the CLAP plugin instance.
type clapRuntime struct {
	inst   *clap.Instance
	plan   portPlan
	client *jacklib.Client
	logger *logging.Logger

	audioIn  []*jacklib.Port
	audioOut []*jacklib.Port
	midiIn   *jacklib.Port
	midiOut  *jacklib.Port

	portNames []string

	inChannels  int
	outChannels int
	capacity    int
	frames      int

	inFloats   [][]float32
	outFloats  [][]float32
	inDoubles  [][]float64
	outDoubles [][]float64

	// Channel views and the MIDI conversion scratch are allocated when the
	// buffers grow, not for every process block (X-06).
	inFloatViews   [][]float32
	outFloatViews  [][]float32
	inDoubleViews  [][]float64
	outDoubleViews [][]float64
	midiEventCache []clap.MIDIEvent

	// logs carries messages from the process callback to the service loop
	// without locking or allocating on the audio thread (X-06).
	logs rtLog

	// mode selects 32-bit or 64-bit audio for every process call. CLAP
	// supports 64-bit as an optional per-port format; -double selects it when
	// the plugin advertises it (CL-14).
	mode processMode

	midiOutBuffer jacklib.MidiBuffer

	mu sync.Mutex

	done     chan struct{}
	doneOnce sync.Once

	// audioStop is completed by the process callback, because CLAP requires
	// start_processing/stop_processing to run on the audio thread. paused
	// prevents the callback from restarting processing while the main thread
	// deactivates or reactivates the plugin.
	audioStop audiostop.Handshake
	paused    atomic.Bool

	sampleRate  int
	bufferSize  int
	maxFrames   int
	pendingRate atomic.Uint32
	sizeWarning atomic.Bool
	xruns       atomic.Uint64

	lastFrames    int
	blocks        uint64
	midiInEvents  uint64
	midiOutEvents uint64
	streamLogs    streamLogState

	// fatal holds a reactivation failure that stopped the plugin. The run
	// loop reports it and exits instead of processing with an inactive
	// plugin.
	fatal fatalError

	transport    jackTransport
	hasTransport bool
}

func newCLAPRuntime(inst *clap.Instance, plan portPlan, client *jacklib.Client, logger *logging.Logger, mode processMode) *clapRuntime {
	return &clapRuntime{
		inst:        inst,
		plan:        plan,
		client:      client,
		logger:      orDiscardLogger(logger),
		mode:        mode,
		inChannels:  plan.audioIn,
		outChannels: plan.audioOut,
		done:        make(chan struct{}),
	}
}

// chooseCLAPProcessMode selects the audio format for the CLAP runtime. 32-bit
// processing is always available; 64-bit is only used when the plugin
// advertises it on every audio port and the caller asked for it.
func chooseCLAPProcessMode(supportsDouble, wantDouble bool) (processMode, error) {
	if !wantDouble {
		return processModeFloat, nil
	}
	if !supportsDouble {
		return 0, errors.New("CLAP plugin does not support 64-bit audio")
	}
	return processModeDouble, nil
}

// clapGUIError checks the -gui precondition before the plugin is activated or
// JACK is connected. HasGUI is the clap.gui extension; HasEditor additionally
// requires an X11 windowing API (CL-08 / X-26).
func clapGUIError(name string, hasGUI, hasEditor bool) error {
	if hasEditor {
		return nil
	}
	if hasGUI {
		return fmt.Errorf("plugin %s provides a CLAP GUI but no X11 windowing API", name)
	}
	return fmt.Errorf("plugin %s does not provide a CLAP GUI", name)
}

func runCLAPClient(path string, cfg config) error {
	logger := orDiscardLogger(cfg.logger)

	// CLAP wants create/activate/destroy on the "main thread". Pin this
	// goroutine to one OS thread before the plugin is opened; the process
	// callback runs on JACK's own threads.
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()

	ctx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	// Keep the library mapped until the process exits, matching the VST3
	// JACK runtime. CLAP libraries may leave helper threads behind, and a
	// JACK client has no reason to reclaim the mapping before shutdown
	// (X-22).
	opts := clap.OpenOptions{PluginID: cfg.pluginID, KeepModuleLoaded: true}
	if cfg.debugEnabled() {
		opts.Debug = func(line string) { logger.Debugf("plugin: %s", line) }
	}
	inst, err := clap.Open(path, opts)
	if err != nil {
		return err
	}
	defer inst.Close()

	if cfg.gui {
		if err := clapGUIError(host.DisplayName(inst.Info.PluginName, inst.Info.FileName), inst.HasGUI(), inst.HasEditor()); err != nil {
			return err
		}
	}

	plan, err := makeCLAPPortPlan(inst.AudioInputs(), inst.AudioOutputs(), inst.NoteInputs(), inst.NoteOutputs())
	if err != nil {
		return err
	}

	// Validate the requested audio format before touching JACK. An unsupported
	// -double request should fail at startup even when no JACK server exists.
	mode, err := chooseCLAPProcessMode(inst.SupportsDouble(), cfg.double)
	if err != nil {
		return fmt.Errorf("plugin %s: %w", host.DisplayName(inst.Info.PluginName, inst.Info.FileName), err)
	}

	client, err := openJACKClient(clapClientName(cfg.name, inst.Info))
	if err != nil {
		return err
	}

	r := newCLAPRuntime(inst, plan, client, logger, mode)
	started := false
	defer func() {
		r.stop()
		if !started || cfg.saveStatePath == "" {
			return
		}
		saveSessionState(cfg.saveStatePath, clap.Format, func() ([]jackStatePart, error) {
			return clapStateParts(inst)
		}, logger)
	}()

	if cfg.statePath != "" {
		if err := loadSessionState(cfg.statePath, clap.Format, func(parts []jackStatePart) error {
			return applyCLAPState(inst, parts)
		}); err != nil {
			return err
		}
		logger.Infof("loaded plugin state from %s", cfg.statePath)
	}
	if err := r.start(); err != nil {
		return err
	}
	started = true

	var editor *x11.CLAPEditor
	var editorStarted time.Time
	triedFloating := false
	openEditor := func(floating, embedded bool) error {
		if editor != nil {
			editor.Close()
			editor = nil
		}
		e := x11.NewCLAPEditor(inst, logger, cfg.debugEnabled())
		e.SetFloating(floating)
		e.SetEmbedded(embedded)
		if err := e.Start(); err != nil {
			return err
		}
		editor = e
		editorStarted = time.Now()
		return nil
	}
	if cfg.gui {
		if cfg.guiFloating && cfg.guiEmbedded {
			return errors.New("-gui-floating and -gui-embedded cannot be used together")
		}
		if cfg.guiFloating && !inst.GUISupported(clap.GUIApiX11, true) {
			return fmt.Errorf("plugin %s does not support a floating X11 GUI", host.DisplayName(inst.Info.PluginName, inst.Info.FileName))
		}
		floating := cfg.guiFloating
		if !floating && !cfg.guiEmbedded && isWaylandSession() && inst.GUISupported(clap.GUIApiX11, true) {
			// Embedded X11 windows are unreliable under Xwayland: the host
			// window can stay black even though set_parent/show succeeded.
			logger.Info("Wayland session detected; using a floating CLAP GUI")
			floating = true
		}
		if err := openEditor(floating, cfg.guiEmbedded); err != nil {
			// Plugins differ in which CLAP GUI mode their toolkit actually
			// supports. Try the other advertised mode once before giving up.
			if !cfg.guiFloating && !cfg.guiEmbedded {
				alternateFloating := !floating
				if inst.GUISupported(clap.GUIApiX11, alternateFloating) {
					mode := "embedded"
					if alternateFloating {
						mode = "floating"
					}
					logger.Warnf("CLAP GUI failed to open: %v; retrying as %s", err, mode)
					if retryErr := openEditor(alternateFloating, !alternateFloating); retryErr != nil {
						return retryErr
					}
				} else {
					return err
				}
			} else {
				return err
			}
		}
		// Close the GUI before the plugin is deactivated and destroyed.
		defer func() {
			if editor != nil {
				editor.Close()
			}
		}()
	}

	printSessionInfo(
		host.DisplayName(inst.Info.PluginName, inst.Info.FileName),
		inst.Info.Kind,
		inst.Info.Vendor,
		clap.Format,
		client.GetName(),
		r.portNames,
		inst.Info.LatencySamples,
		inst.Info.TailSamples,
		editor != nil,
	)
	logger.Info("active; press Ctrl-C to quit")

	// Service host requests, deferred sample rate changes and the plugin GUI
	// on the main thread, which is the thread the plugin was created on.
	return runClientLoop(clientLoop{
		ctx:     ctx,
		logger:  logger,
		done:    r.done,
		fatal:   r.fatal.load,
		service: r.service,
		tick: func() (bool, error) {
			if editor == nil {
				return false, nil
			}
			if !editor.Pump() {
				// Xwayland sometimes rejects the embedded window setup
				// immediately. Retry once with a floating window before
				// giving up on the GUI.
				if !triedFloating &&
					!editor.Floating() &&
					time.Since(editorStarted) < 2*time.Second &&
					inst.GUISupported(clap.GUIApiX11, true) {
					triedFloating = true
					logger.Warn("embedded CLAP GUI closed immediately; retrying as a floating window")
					if err := openEditor(true, false); err != nil {
						return false, err
					}
					return false, nil
				}
				return true, nil
			}
			if !triedFloating &&
				!editor.Floating() &&
				time.Since(editorStarted) > time.Second &&
				editor.EmbeddingFailed() &&
				inst.GUISupported(clap.GUIApiX11, true) {
				triedFloating = true
				logger.Warn("embedded CLAP GUI has no visible child window; retrying as a floating window")
				if err := openEditor(true, false); err != nil {
					return false, err
				}
			}
			return false, nil
		},
	})
}

func (r *clapRuntime) start() error {
	sampleRate, bufferSize := jackClientTiming(r.client)
	// CLAP needs the maximum block size at activation time. Leave room for
	// JACK growing the buffer without a deactivate/reactivate cycle; larger
	// blocks are split by Instance.Process.
	r.maxFrames = bufferSize
	if r.maxFrames < defaultMaxBlock {
		r.maxFrames = defaultMaxBlock
	}
	r.sampleRate = sampleRate
	r.bufferSize = bufferSize

	r.mu.Lock()
	r.ensureBuffersLocked(bufferSize)
	r.mu.Unlock()

	if err := r.registerPorts(); err != nil {
		return err
	}
	r.logger.Infof("JACK ports registered: %s", strings.Join(r.portNames, ", "))
	applyLatency(r.audioOut, r.inst.Info.LatencySamples)
	if err := r.inst.Activate(float64(sampleRate), 1, uint32(r.maxFrames)); err != nil {
		return err
	}

	if err := configureJACKClientWithLogger(r.client, r.logger, &r.xruns, r.process, r.bufferSizeChanged, r.sampleRateChanged, func() { r.signalDone() }); err != nil {
		return err
	}
	r.logStreamState(true)
	return nil
}

func (r *clapRuntime) stop() {
	if r.client != nil {
		r.paused.Store(true)
		r.stopProcessing(audioStopTimeout)
		r.client.Close()
		r.client = nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inst.Deactivate()
}

// stopProcessing delivers stop_processing before a main-thread deactivation.
// The JACK process callback gets timeout to run it on the audio thread; when no
// callback arrives (the client is being shut down or JACK already stopped
// calling us), it is delivered from a dedicated OS thread marked as the CLAP
// audio thread so the plugin never misses the callback.
func (r *clapRuntime) stopProcessing(timeout time.Duration) {
	r.mu.Lock()
	processing := r.inst.IsProcessing()
	r.mu.Unlock()
	if !processing {
		return
	}
	if r.stopAudioProcessing(timeout) {
		return
	}
	r.clearAudioStop()
	r.logger.Warn("JACK did not run stop_processing on the audio thread; delivering it from a host audio thread")
	r.mu.Lock()
	clap.RunOnAudioThread(r.inst.StopProcessing)
	r.mu.Unlock()
}

// stopAudioProcessing asks the JACK process callback to call stop_processing.
// It returns false when no process callback arrived before the timeout.
func (r *clapRuntime) stopAudioProcessing(timeout time.Duration) bool {
	r.paused.Store(true)
	r.audioStop.Begin()
	return r.audioStop.Wait(timeout)
}

// clearAudioStop drops a stop request without resuming processing, so the
// process callback stays silent until the main thread finishes deactivating.
func (r *clapRuntime) clearAudioStop() {
	r.audioStop.Cancel()
}

// fail records an unrecoverable processing failure and wakes the run loop.
// Processing stays paused so the process callback returns silence until the
// client is closed.
func (r *clapRuntime) fail(err error) {
	r.paused.Store(true)
	r.fatal.set(err)
	r.signalDone()
}

func (r *clapRuntime) signalDone() {
	r.doneOnce.Do(func() { close(r.done) })
}

func (r *clapRuntime) registerPorts() error {
	ports, err := registerRuntimePorts(r.client, r.plan)
	if err != nil {
		return err
	}
	r.audioIn = ports.audioIn
	r.audioOut = ports.audioOut
	r.midiIn = ports.midiIn
	r.midiOut = ports.midiOut
	r.portNames = ports.portNames
	return nil
}

// process is the JACK realtime callback. Plugin calls and buffer changes are
// serialized by the mutex.
func (r *clapRuntime) process(nframes uint32) int {
	// start_processing and stop_processing are called from this callback too,
	// so mark the whole callback as the plugin's audio thread.
	leaveAudioThread := r.inst.EnterAudioThread()
	defer leaveAudioThread()

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.paused.Load() {
		// Do not leave the previous block in the output ports while the
		// plugin is stopped or failed; JACK keeps whatever the callback wrote.
		for _, port := range r.audioOut {
			clear(port.GetBuffer(nframes))
		}
		if r.audioStop.TakeRequest() {
			r.inst.StopProcessing()
			r.audioStop.Complete()
		}
		return 0
	}

	frames := int(nframes)
	if frames <= 0 {
		return 0
	}
	r.ensureBuffersLocked(frames)
	r.frames = frames
	r.lastFrames = frames
	r.blocks++
	r.updateTransport()

	r.midiOutBuffer = nil
	if r.midiOut != nil {
		r.midiOutBuffer = r.midiOut.MidiClearBuffer(nframes)
	}

	var events []clap.MIDIEvent
	if r.midiIn != nil {
		events = r.clapMIDIEvents(r.midiIn.GetMidiEvents(nframes), frames)
		r.midiInEvents += uint64(len(events))
	}

	for ch, port := range r.audioIn {
		src := port.GetBuffer(nframes)
		switch r.mode {
		case processModeDouble:
			dst := r.inDoubles[ch][:frames]
			for i := range dst {
				if i < len(src) {
					dst[i] = float64(src[i])
				} else {
					dst[i] = 0
				}
			}
		default:
			dst := r.inFloats[ch][:frames]
			for i := range dst {
				if i < len(src) {
					dst[i] = float32(src[i])
				} else {
					dst[i] = 0
				}
			}
		}
	}

	var result clap.ProcessResult
	var err error
	if r.mode == processModeDouble {
		result, err = r.inst.ProcessDouble(clap.DoubleFrame{
			Frames:  frames,
			Inputs:  r.clapDoubleInputs(frames),
			Outputs: r.clapDoubleOutputs(frames),
			Events:  events,
		})
	} else {
		result, err = r.inst.Process(clap.ProcessFrame{
			Frames:  frames,
			Inputs:  r.clapInputs(frames),
			Outputs: r.clapOutputs(frames),
			Events:  events,
		})
	}
	if err != nil {
		if r.sizeWarning.CompareAndSwap(false, true) {
			r.logs.logProcessFailure(errCLAPProcess, err)
		}
	} else {
		r.sizeWarning.Store(false)
	}

	for ch, port := range r.audioOut {
		dst := port.GetBuffer(nframes)
		switch r.mode {
		case processModeDouble:
			src := r.outDoubles[ch][:frames]
			for i := range dst {
				if i < len(src) {
					dst[i] = jacklib.AudioSample(src[i])
				} else {
					dst[i] = 0
				}
			}
		default:
			src := r.outFloats[ch][:frames]
			for i := range dst {
				if i < len(src) {
					dst[i] = jacklib.AudioSample(src[i])
				} else {
					dst[i] = 0
				}
			}
		}
	}

	if r.midiOut != nil {
		r.midiOutEvents += uint64(len(result.Events))
		for _, event := range result.Events {
			r.writeMIDI(event, frames)
		}
	}

	// The JACK MIDI buffer is only valid inside the process callback.
	r.midiOutBuffer = nil
	r.frames = 0
	return 0
}

func (r *clapRuntime) clapInputs(frames int) [][]float32 {
	for ch := range r.inFloatViews {
		r.inFloatViews[ch] = r.inFloats[ch][:frames]
	}
	return r.inFloatViews
}

func (r *clapRuntime) clapOutputs(frames int) [][]float32 {
	for ch := range r.outFloatViews {
		r.outFloatViews[ch] = r.outFloats[ch][:frames]
	}
	return r.outFloatViews
}

func (r *clapRuntime) clapDoubleInputs(frames int) [][]float64 {
	for ch := range r.inDoubleViews {
		r.inDoubleViews[ch] = r.inDoubles[ch][:frames]
	}
	return r.inDoubleViews
}

func (r *clapRuntime) clapDoubleOutputs(frames int) [][]float64 {
	for ch := range r.outDoubleViews {
		r.outDoubleViews[ch] = r.outDoubles[ch][:frames]
	}
	return r.outDoubleViews
}

func (r *clapRuntime) writeMIDI(event clap.MIDIEvent, frames int) {
	if r.midiOutBuffer == nil || len(event.Data) == 0 {
		return
	}
	frame := event.Frame
	if frames > 0 && frame >= uint32(frames) {
		frame = uint32(frames - 1)
	}
	r.midiOut.MidiEventWrite(&jacklib.MidiData{Time: frame, Buffer: event.Data}, r.midiOutBuffer)
}

func (r *clapRuntime) bufferSizeChanged(nframes uint32) int {
	// The plugin stays activated with its original maximum frame count.
	// Larger JACK buffers are split by Instance.Process.
	size := int(nframes)
	if size <= 0 {
		return 0
	}
	r.mu.Lock()
	old := r.bufferSize
	r.bufferSize = size
	r.mu.Unlock()
	if size != old {
		r.logger.Infof("JACK buffer size changed: %d -> %d frames", old, size)
	}
	return 0
}

func (r *clapRuntime) sampleRateChanged(sampleRate uint32) int {
	if sampleRate > 0 {
		r.pendingRate.Store(sampleRate)
	}
	return 0
}

// service runs on the main thread. It answers host callbacks and applies
// deferred activation changes.
func (r *clapRuntime) service() {
	r.logs.drain(r.logger)
	// GUI toolkits (notably DPF/DGL) drive their UI from clap.timer-support.
	r.inst.FireTimers()

	r.handleRequests(true)
	if rate := r.pendingRate.Swap(0); rate != 0 && int(rate) != r.sampleRate {
		r.logger.Infof("sample rate changed to %d Hz, reactivating the plugin", rate)
		r.reactivate(int(rate))
		// Activation re-arms the plugin's requests; consume them so the next
		// tick does not restart the plugin again.
		r.handleRequests(false)
	}
	r.logStreamState(false)
}

// streamSnapshot captures the current JACK stream state for debug logging.
func (r *clapRuntime) streamSnapshot() streamSnapshot {
	r.mu.Lock()
	snapshot := streamSnapshot{
		Format:        "CLAP",
		Active:        !r.paused.Load() && r.fatal.load() == nil,
		Paused:        r.paused.Load(),
		Failed:        r.fatal.load() != nil,
		Mode:          r.mode,
		SampleRate:    r.sampleRate,
		BufferSize:    r.bufferSize,
		MaxFrames:     r.maxFrames,
		Capacity:      r.capacity,
		LastFrames:    r.lastFrames,
		InChannels:    r.inChannels,
		OutChannels:   r.outChannels,
		Blocks:        r.blocks,
		MIDIInEvents:  r.midiInEvents,
		MIDIOutEvents: r.midiOutEvents,
		Transport:     r.transport,
		HasTransport:  r.hasTransport,
		XRuns:         r.xruns.Load(),
		Ports:         append([]string(nil), r.portNames...),
	}
	client := r.client
	r.mu.Unlock()
	if client != nil {
		snapshot.CPULoad = client.CPULoad()
		snapshot.Realtime = client.IsRealtime()
	}
	return snapshot
}

func (r *clapRuntime) logStreamState(force bool) {
	logger := r.logger
	if logger == nil {
		return
	}
	if !logger.Enabled(logging.LevelDebug) {
		r.mu.Lock()
		transport, hasTransport := r.transport, r.hasTransport
		r.mu.Unlock()
		r.streamLogs.tickTransport(logger, transport, hasTransport)
		return
	}
	r.streamLogs.tick(logger, time.Now(), r.streamSnapshot(), force)
}

// handleRequests answers one batch of clap_host requests. A restart is
// followed by a drain with allowRestart=false, because activation commonly
// makes the plugin re-request a restart; without the drain a plugin that does
// so would be deactivated and activated on every service tick.
func (r *clapRuntime) handleRequests(allowRestart bool) {
	requests := r.inst.TakeRequests()
	if requests.Callback {
		r.inst.OnMainThread()
	}
	if requests.Process {
		r.logger.Debug("plugin requested processing")
	}
	if requests.ParameterRescan != 0 {
		// JACK has no parameter UI; the request is consumed so it cannot
		// accumulate, and the values are queried live by anyone that needs
		// them.
		r.logger.Debugf("plugin requested a parameter rescan (flags %#x)", requests.ParameterRescan)
	}
	if len(requests.ParameterClear) > 0 {
		r.logger.Debugf("plugin cleared %d parameter references", len(requests.ParameterClear))
	}
	if requests.ParameterFlush {
		// Pending host automation is delivered by the next process call.
		// JACK has no main-thread flush path, so the request is only
		// acknowledged here.
		r.logger.Debug("plugin requested a parameter flush")
	}
	if requests.StateDirty {
		r.logger.Debug("plugin marked its state dirty")
	}
	if requests.LatencyChanged || requests.TailChanged {
		latency, tail := r.inst.RefreshLatencyTail()
		applyLatency(r.audioOut, &latency)
		r.logger.Infof("plugin changed latency/tail: %s latency, %s tail", latencyString(&latency), tailString(&tail))
	}
	if requests.AudioPortsRescan != 0 || requests.NotePortsRescan != 0 {
		// A JACK client cannot change its registered port layout without
		// dropping the connections that name those ports. The rescan is
		// acknowledged in the log instead of resizing the client in place.
		r.logger.Warnf("plugin requested a port rescan (audio %#x, note %#x); restart the client to apply it",
			requests.AudioPortsRescan, requests.NotePortsRescan)
	}
	if requests.Restart {
		if allowRestart {
			r.logger.Info("plugin requested a restart")
			r.reactivate(r.sampleRate)
			// Drain the requests the plugin made from the activate callback.
			r.handleRequests(false)
		} else {
			r.logger.Debug("consumed a restart request generated by the last activation")
		}
	}
}

func (r *clapRuntime) reactivate(sampleRate int) {
	if sampleRate <= 0 || r.fatal.load() != nil {
		return
	}
	r.paused.Store(true)
	r.stopProcessing(audioStopTimeout)

	r.mu.Lock()
	defer r.mu.Unlock()

	currentRate := sampleRate
	result := reactivate.Run(reactivate.Plan{
		Format:   "CLAP",
		OldRate:  float64(r.sampleRate),
		OldBlock: r.maxFrames,
		NewRate:  float64(sampleRate),
		NewBlock: r.maxFrames,
		Deactivate: func() {
			r.inst.Deactivate()
		},
		SetSettings: func(rate float64, _ int) {
			currentRate = int(rate)
		},
		Activate: func() error {
			return r.inst.Activate(float64(currentRate), 1, uint32(r.maxFrames))
		},
		Fail: r.fail,
		Logf: r.logger.Warnf,
	})
	if result == reactivate.Failed {
		return
	}
	r.sampleRate = currentRate
	r.paused.Store(false)
}

func (r *clapRuntime) ensureBuffersLocked(frames int) {
	if frames <= 0 {
		frames = 1
	}
	if r.mode == processModeDouble {
		if frames <= r.capacity && len(r.inDoubles) == r.inChannels && len(r.outDoubles) == r.outChannels {
			return
		}
	} else if frames <= r.capacity && len(r.inFloats) == r.inChannels && len(r.outFloats) == r.outChannels {
		return
	}
	capacity := frames
	if capacity < r.capacity {
		capacity = r.capacity
	}
	if capacity < defaultMaxBlock {
		capacity = defaultMaxBlock
	}
	if r.mode == processModeDouble {
		r.inDoubles = audiobuf.AllocFloat64(r.inChannels, capacity)
		r.outDoubles = audiobuf.AllocFloat64(r.outChannels, capacity)
		r.inFloatViews = nil
		r.outFloatViews = nil
		r.inDoubleViews = audiobuf.ResizeViews(r.inDoubleViews, r.inChannels)
		r.outDoubleViews = audiobuf.ResizeViews(r.outDoubleViews, r.outChannels)
	} else {
		r.inFloats = audiobuf.AllocFloat32(r.inChannels, capacity)
		r.outFloats = audiobuf.AllocFloat32(r.outChannels, capacity)
		r.inDoubleViews = nil
		r.outDoubleViews = nil
		r.inFloatViews = audiobuf.ResizeViews(r.inFloatViews, r.inChannels)
		r.outFloatViews = audiobuf.ResizeViews(r.outFloatViews, r.outChannels)
	}
	r.capacity = capacity
}

func (r *clapRuntime) clapMIDIEvents(events []*jacklib.MidiData, frames int) []clap.MIDIEvent {
	r.midiEventCache = r.midiEventCache[:0]
	for _, event := range events {
		if event == nil || len(event.Buffer) == 0 {
			continue
		}
		frame := event.Time
		if frames > 0 && frame >= uint32(frames) {
			frame = uint32(frames - 1)
		}
		data := event.Buffer
		if !midi.IsSysEx(data) {
			data = midi.ClampData(data)
			if data == nil {
				continue
			}
		}
		r.midiEventCache = append(r.midiEventCache, clap.MIDIEvent{Frame: frame, Data: data})
	}
	return r.midiEventCache
}

func makeCLAPPortPlan(audioIn, audioOut []clap.AudioPort, noteIn, noteOut []clap.NotePort) (portPlan, error) {
	plan := portPlan{
		audioIn:  clapChannelCount(audioIn),
		audioOut: clapChannelCount(audioOut),
		midiIn:   len(noteIn) > 0,
		midiOut:  len(noteOut) > 0,
	}
	if plan.audioIn == 0 && plan.audioOut == 0 && !plan.midiIn && !plan.midiOut {
		return portPlan{}, errors.New("plugin exposes no usable JACK ports")
	}
	return plan, nil
}

func clapChannelCount(ports []clap.AudioPort) int {
	total := 0
	for _, port := range ports {
		total += port.ChannelCount
	}
	return total
}

// isWaylandSession reports whether the process runs in a Wayland session and
// X11 access goes through Xwayland.
func isWaylandSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

func clapClientName(requested string, info *clap.Info) string {
	return composeClientName(requested, info.PluginName, info.FileName)
}
