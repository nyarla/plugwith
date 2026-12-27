package jack

import (
	"context"
	"errors"
	"fmt"
	"os"
	ossignal "os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/internal/audiobuf"
	"github.com/nyarla/plugwith/internal/midi"
	"github.com/nyarla/plugwith/internal/reactivate"
	"github.com/nyarla/plugwith/logging"
	jacklib "github.com/xthexder/go-jack"
)

// vst3Runtime owns the JACK client and a VST3 audio processing instance.
type vst3Runtime struct {
	inst   *vst3host.Instance
	plan   portPlan
	client *jacklib.Client
	logger *logging.Logger

	audioIn  []*jacklib.Port
	audioOut []*jacklib.Port
	midiIn   *jacklib.Port
	midiOut  *jacklib.Port

	portNames []string

	mode        processMode
	inChannels  int
	outChannels int
	capacity    int
	frames      int

	inFloat   [][]float32
	outFloat  [][]float32
	inDouble  [][]float64
	outDouble [][]float64

	// The per-block channel views, MIDI input events and output-event
	// scratch are reused so process does not allocate on every callback
	// (X-06).
	inFloatViews   [][]float32
	outFloatViews  [][]float32
	inDoubleViews  [][]float64
	outDoubleViews [][]float64
	midiEventCache []vst3host.MIDIEvent
	blockEvents    []vst3host.MIDIEvent
	outEventCache  []vst3host.MIDIEvent

	// logs carries process-callback messages to the service loop without
	// locking or allocating on the audio thread (X-06).
	logs rtLog

	midiOutBuffer jacklib.MidiBuffer

	mu sync.Mutex

	done     chan struct{}
	doneOnce sync.Once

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

	// failed is set when a reactivation failed without a usable fallback.
	// The process callback then writes silence until the run loop stops the
	// client.
	failed atomic.Bool
	// fatal holds the reactivation failure reported by the run loop.
	fatal fatalError

	transport    jackTransport
	hasTransport bool
}

func newVST3Runtime(inst *vst3host.Instance, plan portPlan, client *jacklib.Client, logger *logging.Logger) (*vst3Runtime, error) {
	mode := processModeFloat
	switch {
	case inst.SupportsFloat():
		mode = processModeFloat
	case inst.SupportsDouble():
		mode = processModeDouble
	default:
		return nil, errors.New("plugin does not support float32 or float64 processing")
	}
	return &vst3Runtime{
		inst:        inst,
		plan:        plan,
		client:      client,
		logger:      orDiscardLogger(logger),
		mode:        mode,
		inChannels:  plan.audioIn,
		outChannels: plan.audioOut,
		done:        make(chan struct{}),
	}, nil
}

func (r *vst3Runtime) start() error {
	sampleRate, bufferSize := jackClientTiming(r.client)
	// VST3 needs the maximum block size in setupProcessing. Reserve the same
	// room as the CLAP runtime and split larger JACK blocks in process.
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
	if err := r.inst.Activate(float64(sampleRate), r.maxFrames, r.mode == processModeDouble); err != nil {
		return err
	}

	if err := configureJACKClientWithLogger(r.client, r.logger, &r.xruns, r.process, r.bufferSizeChanged, r.sampleRateChanged, func() { r.signalDone() }); err != nil {
		return err
	}
	r.logStreamState(true)
	return nil
}

func (r *vst3Runtime) stop() {
	if r.client != nil {
		r.client.Close()
		r.client = nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inst.Deactivate()
}

// fail records an unrecoverable processing failure and wakes the run loop.
// The process callback writes silence until the client is closed.
func (r *vst3Runtime) fail(err error) {
	r.failed.Store(true)
	r.fatal.set(err)
	r.signalDone()
}

func (r *vst3Runtime) signalDone() {
	r.doneOnce.Do(func() { close(r.done) })
}

func (r *vst3Runtime) registerPorts() error {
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

// errVST3Process is the stable prefix for process failures queued from the
// realtime callback.
var errVST3Process = errors.New("VST3 process failed")

// process is the JACK realtime callback. Plugin calls and buffer changes are
// serialized by the mutex.
func (r *vst3Runtime) process(nframes uint32) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.failed.Load() {
		for _, port := range r.audioOut {
			clear(port.GetBuffer(nframes))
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

	var events []vst3host.MIDIEvent
	if r.midiIn != nil {
		events = r.vst3MIDIEvents(r.midiIn.GetMidiEvents(nframes), frames)
		r.midiInEvents += uint64(len(events))
	}

	// Copy JACK input to the plugin buffers before processing. Output
	// buffers are cleared so a plugin that does not write a channel leaves
	// silence, not the previous block.
	switch r.mode {
	case processModeDouble:
		for ch, port := range r.audioIn {
			dst := r.inDouble[ch][:frames]
			clear(dst)
			copyToDouble(dst, port.GetBuffer(nframes))
		}
		for ch := range r.outDouble {
			clear(r.outDouble[ch][:frames])
		}
	default:
		for ch, port := range r.audioIn {
			dst := r.inFloat[ch][:frames]
			clear(dst)
			copyToFloat(dst, port.GetBuffer(nframes))
		}
		for ch := range r.outFloat {
			clear(r.outFloat[ch][:frames])
		}
	}

	var outEvents []vst3host.MIDIEvent
	outEvents = r.outEventCache[:0]
	for offset := 0; offset < frames; {
		blockFrames := r.maxFrames
		if blockFrames > frames-offset {
			blockFrames = frames - offset
		}
		blockEvents := r.vst3EventSlice(events, offset, blockFrames)
		result, err := r.processBlock(offset, blockFrames, blockEvents)
		if err != nil {
			if r.sizeWarning.CompareAndSwap(false, true) {
				r.logs.logProcessFailure(errVST3Process, err)
			}
			break
		}
		r.sizeWarning.Store(false)
		for _, event := range result {
			event.Frame += uint32(offset)
			outEvents = append(outEvents, event)
		}
		offset += blockFrames
	}
	r.outEventCache = outEvents[:0]

	switch r.mode {
	case processModeDouble:
		for ch, port := range r.audioOut {
			copyToJackDouble(port.GetBuffer(nframes), r.outDouble[ch][:frames])
		}
	default:
		for ch, port := range r.audioOut {
			copyToJack(port.GetBuffer(nframes), r.outFloat[ch][:frames])
		}
	}

	if r.midiOut != nil {
		r.midiOutEvents += uint64(len(outEvents))
		for _, event := range outEvents {
			r.writeMIDI(event, frames)
		}
	}

	// The JACK MIDI buffer is only valid inside the process callback.
	r.midiOutBuffer = nil
	r.frames = 0
	return 0
}

// prepareBlockViews fills the reusable channel views for one split block.
func (r *vst3Runtime) prepareBlockViews(offset, frames int) {
	switch r.mode {
	case processModeDouble:
		for ch := range r.inDoubleViews {
			r.inDoubleViews[ch] = r.inDouble[ch][offset : offset+frames]
		}
		for ch := range r.outDoubleViews {
			r.outDoubleViews[ch] = r.outDouble[ch][offset : offset+frames]
		}
	default:
		for ch := range r.inFloatViews {
			r.inFloatViews[ch] = r.inFloat[ch][offset : offset+frames]
		}
		for ch := range r.outFloatViews {
			r.outFloatViews[ch] = r.outFloat[ch][offset : offset+frames]
		}
	}
}

func (r *vst3Runtime) processBlock(offset, frames int, events []vst3host.MIDIEvent) ([]vst3host.MIDIEvent, error) {
	r.prepareBlockViews(offset, frames)
	switch r.mode {
	case processModeDouble:
		return r.inst.ProcessDouble(frames, r.inDoubleViews, r.outDoubleViews, events)
	default:
		return r.inst.ProcessFloat(frames, r.inFloatViews, r.outFloatViews, events)
	}
}

func (r *vst3Runtime) writeMIDI(event vst3host.MIDIEvent, frames int) {
	if r.midiOutBuffer == nil || len(event.Data) == 0 {
		return
	}
	frame := event.Frame
	if frames > 0 && frame >= uint32(frames) {
		frame = uint32(frames - 1)
	}
	r.midiOut.MidiEventWrite(&jacklib.MidiData{Time: frame, Buffer: event.Data}, r.midiOutBuffer)
}

func (r *vst3Runtime) bufferSizeChanged(nframes uint32) int {
	// Larger JACK blocks are split by process. ensureBuffersLocked grows the
	// sample buffers from the process callback.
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

func (r *vst3Runtime) sampleRateChanged(sampleRate uint32) int {
	if sampleRate > 0 {
		r.pendingRate.Store(sampleRate)
	}
	return 0
}

// service runs on the plugin's main thread. It applies deferred sample rate
// changes and handles the component restart requests by kind.
func (r *vst3Runtime) service() {
	r.logs.drain(r.logger)
	if flags := r.inst.TakeRestartFlags(); flags != 0 {
		r.handleRestartFlags(flags)
	}
	if rate := r.pendingRate.Swap(0); rate != 0 && int(rate) != r.sampleRate {
		r.logger.Infof("sample rate changed to %d Hz, reactivating the plugin", rate)
		r.reactivate(int(rate))
	}
	r.logStreamState(false)
}

// streamSnapshot captures the current JACK stream state for debug logging.
func (r *vst3Runtime) streamSnapshot() streamSnapshot {
	r.mu.Lock()
	active := r.inst != nil && r.inst.IsActive()
	snapshot := streamSnapshot{
		Format:        "VST3",
		Active:        active,
		Failed:        r.failed.Load(),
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

func (r *vst3Runtime) logStreamState(force bool) {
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

// handleRestartFlags applies one restartComponent request. Parameter-only
// changes stay inside the main-thread cache and never deactivate the plugin;
// IO, routing and full component reloads rebuild the JACK port layout and the
// activation. A MIDI CC assignment change only invalidates IMidiMapping.
func (r *vst3Runtime) handleRestartFlags(flags int32) {
	handling := classifyVST3Restart(flags)
	if unknown := flags &^ allVST3RestartFlags; unknown != 0 {
		r.logger.Warnf("plugin requested an unknown component restart flag %#x", unknown)
	}
	if handling.MIDICCChanged {
		r.inst.RefreshMidiMapping()
		r.logger.Info("plugin changed its MIDI CC assignments; refreshed IMidiMapping")
	}
	if handling.needsInfoRefresh() {
		r.logger.Infof("VST3 plugin requested a restart (flags=%#x, ports=%t)", flags, handling.needsPortsRefresh())
		r.reconfigureForRestart(handling)
		return
	}
	if handling.LatencyChanged {
		latency, tail := r.inst.RefreshLatencyTail()
		applyLatency(r.audioOut, &latency)
		r.logger.Infof("plugin changed latency/tail: %s latency, %s tail", latencyString(&latency), tailString(&tail))
	}
	if handling.needsParamRefresh() {
		r.logger.Debugf("plugin changed its parameters (flags=%#x)", flags)
	}
}

// reconfigureForRestart deactivates the component, re-reads its buses and
// latency, rebuilds the JACK ports when the layout may have changed, and
// activates it again with the same sample rate and block size.
func (r *vst3Runtime) reconfigureForRestart(handling vst3RestartHandling) {
	if r.fatal.load() != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	wasActive := r.inst.IsActive()
	if wasActive {
		r.inst.Deactivate()
	}
	info := r.inst.RefreshInfo()
	if info.Path == "" && info.PluginName == "" {
		r.logger.Warn("cannot refresh VST3 info after a restart request")
		if wasActive {
			if err := r.inst.Activate(float64(r.sampleRate), r.maxFrames, r.mode == processModeDouble); err != nil {
				r.fail(fmt.Errorf("cannot reactivate the VST3 plugin after a restart: %w", err))
			}
		}
		return
	}
	if handling.needsPortsRefresh() {
		plan, err := makeVST3PortPlan(&info)
		if err != nil {
			r.fail(fmt.Errorf("cannot rebuild the JACK ports after a VST3 restart: %w", err))
			return
		}
		if err := r.replacePortsLocked(plan); err != nil {
			r.fail(fmt.Errorf("cannot replace the JACK ports after a VST3 restart: %w", err))
			return
		}
	}
	applyLatency(r.audioOut, info.LatencySamples)
	if wasActive {
		if err := r.inst.Activate(float64(r.sampleRate), r.maxFrames, r.mode == processModeDouble); err != nil {
			r.fail(fmt.Errorf("cannot reactivate the VST3 plugin after a restart: %w", err))
			return
		}
	}
	r.logger.Infof("reconfigured the VST3 plugin after a restart request (%d in / %d out, latency %s)",
		r.inChannels, r.outChannels, latencyString(info.LatencySamples))
}

// replacePortsLocked unregisters the current JACK ports and registers the ones
// described by plan. The process callback is excluded by r.mu, and the sample
// buffers are resized to the new channel counts.
func (r *vst3Runtime) replacePortsLocked(plan portPlan) error {
	runtimePorts{
		audioIn:  r.audioIn,
		audioOut: r.audioOut,
		midiIn:   r.midiIn,
		midiOut:  r.midiOut,
	}.Unregister(r.client)
	r.audioIn = nil
	r.audioOut = nil
	r.midiIn = nil
	r.midiOut = nil
	r.portNames = nil
	r.plan = plan
	r.inChannels = plan.audioIn
	r.outChannels = plan.audioOut
	r.capacity = 0
	r.inFloat = nil
	r.outFloat = nil
	r.inDouble = nil
	r.outDouble = nil
	r.midiOutBuffer = nil
	if r.client != nil {
		if err := r.registerPorts(); err != nil {
			return err
		}
	}
	r.ensureBuffersLocked(defaultMaxBlock)
	r.logger.Infof("JACK ports rebuilt: %s", strings.Join(r.portNames, ", "))
	return nil
}

func (r *vst3Runtime) reactivate(sampleRate int) {
	if sampleRate <= 0 || r.fatal.load() != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	currentRate := sampleRate
	result := reactivate.Run(reactivate.Plan{
		Format:   "VST3",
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
			return r.inst.Activate(float64(currentRate), r.maxFrames, r.mode == processModeDouble)
		},
		Fail: r.fail,
		Logf: r.logger.Warnf,
	})
	if result == reactivate.Failed {
		return
	}
	r.sampleRate = currentRate
}

func (r *vst3Runtime) ensureBuffersLocked(frames int) {
	if frames < 1 {
		frames = 1
	}
	if frames <= r.capacity {
		return
	}
	capacity := frames
	if capacity < defaultMaxBlock {
		capacity = defaultMaxBlock
	}
	if capacity < r.capacity {
		capacity = r.capacity
	}
	switch r.mode {
	case processModeDouble:
		r.inDouble = audiobuf.AllocFloat64(r.inChannels, capacity)
		r.outDouble = audiobuf.AllocFloat64(r.outChannels, capacity)
		r.inFloat = nil
		r.outFloat = nil
		r.inFloatViews = nil
		r.outFloatViews = nil
		r.inDoubleViews = audiobuf.ResizeViews(r.inDoubleViews, r.inChannels)
		r.outDoubleViews = audiobuf.ResizeViews(r.outDoubleViews, r.outChannels)
	default:
		r.inFloat = audiobuf.AllocFloat32(r.inChannels, capacity)
		r.outFloat = audiobuf.AllocFloat32(r.outChannels, capacity)
		r.inDouble = nil
		r.outDouble = nil
		r.inDoubleViews = nil
		r.outDoubleViews = nil
		r.inFloatViews = audiobuf.ResizeViews(r.inFloatViews, r.inChannels)
		r.outFloatViews = audiobuf.ResizeViews(r.outFloatViews, r.outChannels)
	}
	r.capacity = capacity
}

func (r *vst3Runtime) vst3MIDIEvents(events []*jacklib.MidiData, frames int) []vst3host.MIDIEvent {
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
		r.midiEventCache = append(r.midiEventCache, vst3host.MIDIEvent{Frame: frame, Data: data})
	}
	return r.midiEventCache
}

// vst3EventSlice returns the events that fall inside [offset, offset+frames)
// and shifts their frame numbers to the start of the block.
func (r *vst3Runtime) vst3EventSlice(events []vst3host.MIDIEvent, offset, frames int) []vst3host.MIDIEvent {
	r.blockEvents = r.blockEvents[:0]
	end := offset + frames
	for _, event := range events {
		if int(event.Frame) < offset || int(event.Frame) >= end {
			continue
		}
		r.blockEvents = append(r.blockEvents, vst3host.MIDIEvent{
			Frame: event.Frame - uint32(offset),
			Data:  event.Data,
		})
	}
	return r.blockEvents
}

// makeVST3PortPlan builds the JACK ports that reflect a VST3 plugin's
// declared audio and event buses. When the bus list is available it is used
// as the source of truth, so auxiliary audio inputs become sidechain_in_*
// ports and the event buses decide the MIDI ports. The channel order stays
// the flat VST3 bus order used by process. A plugin without buses falls back
// to the channel totals.
func makeVST3PortPlan(info *vst3host.Info) (portPlan, error) {
	if info == nil {
		return portPlan{}, errors.New("plugin information is missing")
	}
	if info.Inputs < 0 || info.Outputs < 0 {
		return portPlan{}, fmt.Errorf("invalid plugin I/O: %d in / %d out", info.Inputs, info.Outputs)
	}

	plan := portPlan{
		audioIn:  info.Inputs,
		audioOut: info.Outputs,
		midiIn:   info.MIDIInputChannels > 0,
		midiOut:  info.MIDIOutputChannels > 0,
	}
	if len(info.Buses) > 0 {
		plan = portPlan{}
		var sidechain []bool
		for index, bus := range info.Buses {
			if bus.Channels < 0 {
				return portPlan{}, fmt.Errorf("bus %d has invalid channel count %d", index, bus.Channels)
			}
			switch bus.MediaType {
			case vst3host.BusMediaAudio:
				switch bus.Direction {
				case vst3host.BusDirectionInput:
					plan.audioIn += bus.Channels
					for channel := 0; channel < bus.Channels; channel++ {
						sidechain = append(sidechain, bus.IsSidechain())
					}
				case vst3host.BusDirectionOutput:
					plan.audioOut += bus.Channels
				default:
					return portPlan{}, fmt.Errorf("bus %d has invalid direction %q", index, bus.Direction)
				}
			case vst3host.BusMediaEvent:
				switch bus.Direction {
				case vst3host.BusDirectionInput:
					plan.midiIn = plan.midiIn || bus.Channels > 0
				case vst3host.BusDirectionOutput:
					plan.midiOut = plan.midiOut || bus.Channels > 0
				default:
					return portPlan{}, fmt.Errorf("bus %d has invalid direction %q", index, bus.Direction)
				}
			default:
				return portPlan{}, fmt.Errorf("bus %d has invalid media type %q", index, bus.MediaType)
			}
		}
		plan.audioInSidechain = sidechain
	}
	if plan.audioIn == 0 && plan.audioOut == 0 && !plan.midiIn && !plan.midiOut {
		return portPlan{}, errors.New("plugin exposes no usable JACK ports")
	}
	return plan, nil
}

func vst3ClientName(requested string, info *vst3host.Info) string {
	return composeClientName(requested, info.PluginName, info.FileName)
}

func runVST3Client(path string, cfg config) error {
	logger := orDiscardLogger(cfg.logger)

	// VST3 wants create/activate/destroy on the plugin's main thread. Pin
	// this goroutine to one OS thread before the instance is opened.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ctx, stopSignals := ossignal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	opts := vst3host.OpenOptions{
		PluginID:         cfg.pluginID,
		KeepModuleLoaded: true,
	}
	if cfg.debugEnabled() {
		opts.Debug = func(line string) { logger.Debugf("plugin: %s", line) }
	}
	inst, err := vst3host.Open(path, opts)
	if err != nil {
		return err
	}
	defer inst.Close()

	if cfg.gui && !inst.Info.HasEditor {
		return fmt.Errorf("plugin %s does not provide an editor", host.DisplayName(inst.Info.PluginName, inst.Info.FileName))
	}

	plan, err := makeVST3PortPlan(&inst.Info)
	if err != nil {
		return err
	}

	client, err := openJACKClient(vst3ClientName(cfg.name, &inst.Info))
	if err != nil {
		return err
	}

	r, err := newVST3Runtime(inst, plan, client, logger)
	if err != nil {
		client.Close()
		return err
	}
	started := false
	defer func() {
		r.stop()
		if !started || cfg.saveStatePath == "" {
			return
		}
		saveSessionState(cfg.saveStatePath, vst3host.Format, func() ([]jackStatePart, error) {
			return vst3StateParts(inst)
		}, logger)
	}()

	if cfg.statePath != "" {
		if err := loadSessionState(cfg.statePath, vst3host.Format, func(parts []jackStatePart) error {
			return applyVST3State(inst, parts)
		}); err != nil {
			return err
		}
		logger.Infof("loaded plugin state from %s", cfg.statePath)
	}
	if err := r.start(); err != nil {
		return err
	}
	started = true

	var editor *x11.VST3Editor
	if cfg.gui {
		editor = x11.NewVST3Editor(inst, logger, cfg.debugEnabled())
		if err := editor.Start(); err != nil {
			return err
		}
		// Close the editor before deactivating and destroying the plugin.
		defer editor.Close()
	}

	printSessionInfo(
		host.DisplayName(inst.Info.PluginName, inst.Info.FileName),
		inst.Info.Kind,
		inst.Info.Vendor,
		vst3host.Format,
		client.GetName(),
		r.portNames,
		inst.Info.LatencySamples,
		inst.Info.TailSamples,
		editor != nil,
	)
	logger.Info("active; press Ctrl-C to quit")

	var editorDone <-chan struct{}
	if editor != nil {
		editorDone = editor.Done()
	}

	// Service restart requests, deferred sample rate changes and the plugin
	// GUI on the plugin's main thread.
	return runClientLoop(clientLoop{
		ctx:        ctx,
		logger:     logger,
		done:       r.done,
		fatal:      r.fatal.load,
		service:    r.service,
		editorDone: editorDone,
		tick: func() (bool, error) {
			if editor != nil && !editor.Pump() {
				return true, nil
			}
			return false, nil
		},
	})
}
