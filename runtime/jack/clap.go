package jack

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/host"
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
	logger *log.Logger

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

	// stopRequested is handled by the process callback, because CLAP requires
	// start_processing/stop_processing to run on the audio thread. paused
	// prevents the callback from restarting processing while the main thread
	// deactivates or reactivates the plugin.
	stopMu        sync.Mutex
	stopDone      chan struct{}
	stopRequested atomic.Bool
	paused        atomic.Bool

	sampleRate  int
	maxFrames   int
	pendingRate atomic.Uint32
	sizeWarning atomic.Bool

	// fatal holds a reactivation failure that stopped the plugin. The run
	// loop reports it and exits instead of processing with an inactive
	// plugin.
	fatal fatalError

	transport    jackTransport
	hasTransport bool
}

func newCLAPRuntime(inst *clap.Instance, plan portPlan, client *jacklib.Client, logger *log.Logger, mode processMode) *clapRuntime {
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
	logger := log.New(os.Stderr, "plugwith-jack-client: ", 0)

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
	if cfg.debug {
		opts.Debug = func(line string) { logger.Printf("debug: %s", line) }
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

	client, status := jacklib.ClientOpen(clapClientName(cfg.name, inst.Info), jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return errors.New("cannot connect to JACK")
	}

	r := newCLAPRuntime(inst, plan, client, logger, mode)
	started := false
	defer func() {
		r.stop()
		if !started || cfg.saveStatePath == "" {
			return
		}
		parts, err := clapStateParts(inst)
		if err != nil {
			logger.Printf("cannot save plugin state: %v", err)
			return
		}
		if err := writeJACKState(cfg.saveStatePath, clap.Format, parts); err != nil {
			logger.Printf("cannot write plugin state %s: %v", cfg.saveStatePath, err)
		}
	}()

	if cfg.statePath != "" {
		parts, err := readJACKState(cfg.statePath, clap.Format)
		if err != nil {
			return fmt.Errorf("cannot load plugin state %s: %w", cfg.statePath, err)
		}
		if err := applyCLAPState(inst, parts); err != nil {
			return fmt.Errorf("cannot apply plugin state %s: %w", cfg.statePath, err)
		}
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
		e := x11.NewCLAPEditor(inst, logger, cfg.debug)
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
			logger.Printf("Wayland session detected; using a floating CLAP GUI")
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
					logger.Printf("CLAP GUI failed to open: %v; retrying as %s", err, mode)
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

	fmt.Printf("Plugin: %s (%s)\n", host.DisplayName(inst.Info.PluginName, inst.Info.FileName), inst.Info.Kind)
	if vendor := inst.Info.Vendor; vendor != "" {
		fmt.Printf("Vendor: %s\n", vendor)
	}
	fmt.Printf("Format: %s\n", clap.Format)
	fmt.Printf("Client: %s\n", client.GetName())
	fmt.Printf("Ports:  %s\n", strings.Join(r.portNames, ", "))
	for _, line := range latencyTailLines(inst.Info.LatencySamples, inst.Info.TailSamples) {
		fmt.Println(line)
	}
	if editor != nil {
		fmt.Println("Editor: X11 window opened")
	}
	logger.Printf("active; press Ctrl-C to quit")

	// Service host requests, deferred sample rate changes and the plugin GUI
	// on the main thread, which is the thread the plugin was created on.
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Printf("shutting down")
			return nil
		case <-r.done:
			if err := r.fatal.load(); err != nil {
				return err
			}
			logger.Printf("JACK server shut down")
			return nil
		case <-ticker.C:
			r.service()
			if editor != nil && !editor.Pump() {
				// Xwayland sometimes rejects the embedded window setup
				// immediately. Retry once with a floating window before
				// giving up on the GUI.
				if !triedFloating &&
					!editor.Floating() &&
					time.Since(editorStarted) < 2*time.Second &&
					inst.GUISupported(clap.GUIApiX11, true) {
					triedFloating = true
					logger.Printf("embedded CLAP GUI closed immediately; retrying as a floating window")
					if err := openEditor(true, false); err != nil {
						return err
					}
					continue
				}
				logger.Printf("editor closed, shutting down")
				return nil
			}
			if editor != nil &&
				!triedFloating &&
				!editor.Floating() &&
				time.Since(editorStarted) > time.Second &&
				editor.EmbeddingFailed() &&
				inst.GUISupported(clap.GUIApiX11, true) {
				triedFloating = true
				logger.Printf("embedded CLAP GUI has no visible child window; retrying as a floating window")
				if err := openEditor(true, false); err != nil {
					return err
				}
				continue
			}
		}
	}
}

func (r *clapRuntime) start() error {
	sampleRate := int(r.client.GetSampleRate())
	if sampleRate <= 0 {
		sampleRate = int(vst2host.DefaultSampleRate)
	}
	bufferSize := int(r.client.GetBufferSize())
	if bufferSize <= 0 {
		bufferSize = vst2host.DefaultBufferSize
	}
	// CLAP needs the maximum block size at activation time. Leave room for
	// JACK growing the buffer without a deactivate/reactivate cycle; larger
	// blocks are split by Instance.Process.
	r.maxFrames = bufferSize
	if r.maxFrames < defaultMaxBlock {
		r.maxFrames = defaultMaxBlock
	}
	r.sampleRate = sampleRate

	r.mu.Lock()
	r.ensureBuffersLocked(bufferSize)
	r.mu.Unlock()

	if err := r.registerPorts(); err != nil {
		return err
	}
	applyLatency(r.audioOut, r.inst.Info.LatencySamples)
	if err := r.inst.Activate(float64(sampleRate), 1, uint32(r.maxFrames)); err != nil {
		return err
	}

	if code := r.client.SetProcessCallback(r.process); code != 0 {
		return fmt.Errorf("cannot set the JACK process callback: %w", jacklib.StrError(code))
	}
	if code := r.client.SetBufferSizeCallback(r.bufferSizeChanged); code != 0 {
		return fmt.Errorf("cannot set the JACK buffer size callback: %w", jacklib.StrError(code))
	}
	if code := r.client.SetSampleRateCallback(r.sampleRateChanged); code != 0 {
		return fmt.Errorf("cannot set the JACK sample rate callback: %w", jacklib.StrError(code))
	}
	r.client.OnShutdown(func() { r.signalDone() })

	if code := r.client.Activate(); code != 0 {
		return fmt.Errorf("cannot activate the JACK client: %w", jacklib.StrError(code))
	}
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
	orDiscardLogger(r.logger).Printf("JACK did not run stop_processing on the audio thread; delivering it from a host audio thread")
	r.mu.Lock()
	clap.RunOnAudioThread(r.inst.StopProcessing)
	r.mu.Unlock()
}

// stopAudioProcessing asks the JACK process callback to call stop_processing.
// It returns false when no process callback arrived before the timeout.
func (r *clapRuntime) stopAudioProcessing(timeout time.Duration) bool {
	r.stopMu.Lock()
	done := make(chan struct{})
	r.stopDone = done
	r.paused.Store(true)
	r.stopRequested.Store(true)
	r.stopMu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// finishAudioStop wakes the main thread after stop_processing ran.
func (r *clapRuntime) finishAudioStop() {
	r.stopMu.Lock()
	done := r.stopDone
	r.stopDone = nil
	if done != nil {
		close(done)
	}
	r.stopMu.Unlock()
}

// clearAudioStop drops a stop request without resuming processing, so the
// process callback stays silent until the main thread finishes deactivating.
func (r *clapRuntime) clearAudioStop() {
	r.stopMu.Lock()
	r.stopDone = nil
	r.stopRequested.Store(false)
	r.stopMu.Unlock()
}

// fail records an unrecoverable processing failure and wakes the run loop.
// Processing stays paused so the process callback returns silence until the
// client is closed.
func (r *clapRuntime) fail(err error) {
	r.paused.Store(true)
	r.fatal.set(err)
	orDiscardLogger(r.logger).Printf("%v; stopping the JACK client", err)
	r.signalDone()
}

func (r *clapRuntime) signalDone() {
	r.doneOnce.Do(func() { close(r.done) })
}

func (r *clapRuntime) registerPorts() error {
	for i := 1; i <= r.plan.audioIn; i++ {
		name := fmt.Sprintf("audio_in_%d", i)
		port := r.client.PortRegister(name, jacklib.DEFAULT_AUDIO_TYPE, jacklib.PortIsInput, 0)
		if port == nil {
			return fmt.Errorf("cannot register JACK port %s", name)
		}
		r.audioIn = append(r.audioIn, port)
		r.portNames = append(r.portNames, name)
	}
	for i := 1; i <= r.plan.audioOut; i++ {
		name := fmt.Sprintf("audio_out_%d", i)
		port := r.client.PortRegister(name, jacklib.DEFAULT_AUDIO_TYPE, jacklib.PortIsOutput, 0)
		if port == nil {
			return fmt.Errorf("cannot register JACK port %s", name)
		}
		r.audioOut = append(r.audioOut, port)
		r.portNames = append(r.portNames, name)
	}
	if r.plan.midiIn {
		port := r.client.PortRegister("midi_in", jacklib.DEFAULT_MIDI_TYPE, jacklib.PortIsInput, 0)
		if port == nil {
			return errors.New("cannot register JACK port midi_in")
		}
		r.midiIn = port
		r.portNames = append(r.portNames, "midi_in")
	}
	if r.plan.midiOut {
		port := r.client.PortRegister("midi_out", jacklib.DEFAULT_MIDI_TYPE, jacklib.PortIsOutput, 0)
		if port == nil {
			return errors.New("cannot register JACK port midi_out")
		}
		r.midiOut = port
		r.portNames = append(r.portNames, "midi_out")
	}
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
		if r.stopRequested.Swap(false) {
			r.inst.StopProcessing()
			r.finishAudioStop()
		}
		return 0
	}

	frames := int(nframes)
	if frames <= 0 {
		return 0
	}
	r.ensureBuffersLocked(frames)
	r.frames = frames
	r.updateTransport()

	r.midiOutBuffer = nil
	if r.midiOut != nil {
		r.midiOutBuffer = r.midiOut.MidiClearBuffer(nframes)
	}

	var events []clap.MIDIEvent
	if r.midiIn != nil {
		events = r.clapMIDIEvents(r.midiIn.GetMidiEvents(nframes), frames)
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
		orDiscardLogger(r.logger).Printf("sample rate changed to %d Hz, reactivating the plugin", rate)
		r.reactivate(int(rate))
		// Activation re-arms the plugin's requests; consume them so the next
		// tick does not restart the plugin again.
		r.handleRequests(false)
	}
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
		orDiscardLogger(r.logger).Printf("plugin requested processing")
	}
	if requests.ParameterRescan != 0 {
		// JACK has no parameter UI; the request is consumed so it cannot
		// accumulate, and the values are queried live by anyone that needs
		// them.
		orDiscardLogger(r.logger).Printf("plugin requested a parameter rescan (flags %#x)", requests.ParameterRescan)
	}
	if len(requests.ParameterClear) > 0 {
		orDiscardLogger(r.logger).Printf("plugin cleared %d parameter references", len(requests.ParameterClear))
	}
	if requests.ParameterFlush {
		// Pending host automation is delivered by the next process call.
		// JACK has no main-thread flush path, so the request is only
		// acknowledged here.
		orDiscardLogger(r.logger).Printf("plugin requested a parameter flush")
	}
	if requests.StateDirty {
		orDiscardLogger(r.logger).Printf("plugin marked its state dirty")
	}
	if requests.LatencyChanged || requests.TailChanged {
		latency, tail := r.inst.RefreshLatencyTail()
		applyLatency(r.audioOut, &latency)
		orDiscardLogger(r.logger).Printf("plugin changed latency/tail: %d samples latency, %d samples tail", latency, tail)
	}
	if requests.AudioPortsRescan != 0 || requests.NotePortsRescan != 0 {
		// A JACK client cannot change its registered port layout without
		// dropping the connections that name those ports. The rescan is
		// acknowledged in the log instead of resizing the client in place.
		orDiscardLogger(r.logger).Printf("plugin requested a port rescan (audio %#x, note %#x); restart the client to apply it",
			requests.AudioPortsRescan, requests.NotePortsRescan)
	}
	if requests.Restart {
		if allowRestart {
			orDiscardLogger(r.logger).Printf("plugin requested a restart")
			r.reactivate(r.sampleRate)
			// Drain the requests the plugin made from the activate callback.
			r.handleRequests(false)
		} else {
			orDiscardLogger(r.logger).Printf("consumed a restart request generated by the last activation")
		}
	}
}

func (r *clapRuntime) reactivate(sampleRate int) {
	if sampleRate <= 0 || r.fatal.load() != nil {
		return
	}
	oldRate := r.sampleRate
	r.paused.Store(true)
	r.stopProcessing(audioStopTimeout)

	r.mu.Lock()
	defer r.mu.Unlock()

	r.inst.Deactivate()
	if err := r.inst.Activate(float64(sampleRate), 1, uint32(r.maxFrames)); err != nil {
		reactivateErr := fmt.Errorf("cannot reactivate the CLAP plugin at %d Hz: %w", sampleRate, err)
		// A failed activation leaves the plugin inactive. Try the previous
		// sample rate once; when that fails too the client cannot process
		// any more and has to stop instead of running silently.
		if oldRate > 0 && oldRate != sampleRate {
			if retryErr := r.inst.Activate(float64(oldRate), 1, uint32(r.maxFrames)); retryErr != nil {
				r.fail(fmt.Errorf("%v; cannot restore %d Hz: %w", reactivateErr, oldRate, retryErr))
				return
			}
			orDiscardLogger(r.logger).Printf("%v; continuing at %d Hz", reactivateErr, oldRate)
			r.paused.Store(false)
			return
		}
		r.fail(reactivateErr)
		return
	}
	r.sampleRate = sampleRate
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
		r.inDoubles = allocDoubles(r.inChannels, capacity)
		r.outDoubles = allocDoubles(r.outChannels, capacity)
		r.inFloatViews = nil
		r.outFloatViews = nil
		if cap(r.inDoubleViews) < r.inChannels {
			r.inDoubleViews = make([][]float64, r.inChannels)
		} else {
			r.inDoubleViews = r.inDoubleViews[:r.inChannels]
		}
		if cap(r.outDoubleViews) < r.outChannels {
			r.outDoubleViews = make([][]float64, r.outChannels)
		} else {
			r.outDoubleViews = r.outDoubleViews[:r.outChannels]
		}
	} else {
		r.inFloats = allocFloats(r.inChannels, capacity)
		r.outFloats = allocFloats(r.outChannels, capacity)
		r.inDoubleViews = nil
		r.outDoubleViews = nil
		if cap(r.inFloatViews) < r.inChannels {
			r.inFloatViews = make([][]float32, r.inChannels)
		} else {
			r.inFloatViews = r.inFloatViews[:r.inChannels]
		}
		if cap(r.outFloatViews) < r.outChannels {
			r.outFloatViews = make([][]float32, r.outChannels)
		} else {
			r.outFloatViews = r.outFloatViews[:r.outChannels]
		}
	}
	r.capacity = capacity
}

func allocFloats(channels, frames int) [][]float32 {
	if channels <= 0 {
		return nil
	}
	buffers := make([][]float32, channels)
	for ch := range buffers {
		buffers[ch] = make([]float32, frames)
	}
	return buffers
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
		if data[0] != 0xF0 {
			length := midiMessageLength(data[0])
			if length <= 0 {
				continue
			}
			if length > len(data) {
				length = len(data)
			}
			data = data[:length]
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
