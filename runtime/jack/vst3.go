package jack

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	ossignal "os/signal"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/host"
	jacklib "github.com/xthexder/go-jack"
)

// vst3Runtime owns the JACK client and a VST3 audio processing instance.
type vst3Runtime struct {
	inst   *vst3host.Instance
	plan   portPlan
	client *jacklib.Client
	logger *log.Logger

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
	maxFrames   int
	pendingRate atomic.Uint32
	sizeWarning atomic.Bool

	// failed is set when a reactivation failed without a usable fallback.
	// The process callback then writes silence until the run loop stops the
	// client.
	failed atomic.Bool
	// fatal holds the reactivation failure reported by the run loop.
	fatal fatalError

	transport    jackTransport
	hasTransport bool
}

func newVST3Runtime(inst *vst3host.Instance, plan portPlan, client *jacklib.Client, logger *log.Logger) (*vst3Runtime, error) {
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
	sampleRate := int(r.client.GetSampleRate())
	if sampleRate <= 0 {
		sampleRate = int(vst2host.DefaultSampleRate)
	}
	bufferSize := int(r.client.GetBufferSize())
	if bufferSize <= 0 {
		bufferSize = vst2host.DefaultBufferSize
	}
	// VST3 needs the maximum block size in setupProcessing. Reserve the same
	// room as the CLAP runtime and split larger JACK blocks in process.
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
	if err := r.inst.Activate(float64(sampleRate), r.maxFrames, r.mode == processModeDouble); err != nil {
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
	orDiscardLogger(r.logger).Printf("%v; stopping the JACK client", err)
	r.signalDone()
}

func (r *vst3Runtime) signalDone() {
	r.doneOnce.Do(func() { close(r.done) })
}

func (r *vst3Runtime) registerPorts() error {
	for i := 1; i <= r.plan.audioIn; i++ {
		name := r.plan.audioInPortName(i)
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
	r.updateTransport()

	r.midiOutBuffer = nil
	if r.midiOut != nil {
		r.midiOutBuffer = r.midiOut.MidiClearBuffer(nframes)
	}

	var events []vst3host.MIDIEvent
	if r.midiIn != nil {
		events = r.vst3MIDIEvents(r.midiIn.GetMidiEvents(nframes), frames)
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
		orDiscardLogger(r.logger).Printf("sample rate changed to %d Hz, reactivating the plugin", rate)
		r.reactivate(int(rate))
	}
}

// handleRestartFlags applies one restartComponent request. Parameter-only
// changes stay inside the main-thread cache and never deactivate the plugin;
// IO, routing and full component reloads rebuild the JACK port layout and the
// activation. A MIDI CC assignment change only invalidates IMidiMapping.
func (r *vst3Runtime) handleRestartFlags(flags int32) {
	handling := classifyVST3Restart(flags)
	if unknown := flags &^ allVST3RestartFlags; unknown != 0 {
		orDiscardLogger(r.logger).Printf("plugin requested an unknown component restart flag %#x", unknown)
	}
	if handling.MIDICCChanged {
		r.inst.RefreshMidiMapping()
		orDiscardLogger(r.logger).Printf("plugin changed its MIDI CC assignments; refreshed IMidiMapping")
	}
	if handling.needsInfoRefresh() {
		r.reconfigureForRestart(handling)
		return
	}
	if handling.LatencyChanged {
		latency, tail := r.inst.RefreshLatencyTail()
		applyLatency(r.audioOut, &latency)
		orDiscardLogger(r.logger).Printf("plugin changed latency/tail: %d samples latency, %d samples tail", latency, tail)
	}
	if handling.needsParamRefresh() {
		orDiscardLogger(r.logger).Printf("plugin changed its parameters (flags %#x)", flags)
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
		orDiscardLogger(r.logger).Printf("cannot refresh VST3 info after a restart request")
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
	orDiscardLogger(r.logger).Printf("reconfigured the VST3 plugin after a restart request (%d in / %d out, latency %s)",
		r.inChannels, r.outChannels, latencyString(info.LatencySamples))
}

// replacePortsLocked unregisters the current JACK ports and registers the ones
// described by plan. The process callback is excluded by r.mu, and the sample
// buffers are resized to the new channel counts.
func (r *vst3Runtime) replacePortsLocked(plan portPlan) error {
	if r.client != nil {
		for _, port := range r.audioIn {
			r.client.PortUnregister(port)
		}
		for _, port := range r.audioOut {
			r.client.PortUnregister(port)
		}
		if r.midiIn != nil {
			r.client.PortUnregister(r.midiIn)
		}
		if r.midiOut != nil {
			r.client.PortUnregister(r.midiOut)
		}
	}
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
	return nil
}

func (r *vst3Runtime) reactivate(sampleRate int) {
	if sampleRate <= 0 || r.fatal.load() != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	oldRate := r.sampleRate
	r.inst.Deactivate()
	if err := r.inst.Activate(float64(sampleRate), r.maxFrames, r.mode == processModeDouble); err != nil {
		reactivateErr := fmt.Errorf("cannot reactivate the VST3 plugin at %d Hz: %w", sampleRate, err)
		// A failed activation leaves the plugin inactive. Try the previous
		// sample rate once; when that fails too the client cannot process
		// any more and has to stop instead of running silently.
		if oldRate > 0 && oldRate != sampleRate {
			if retryErr := r.inst.Activate(float64(oldRate), r.maxFrames, r.mode == processModeDouble); retryErr != nil {
				r.fail(fmt.Errorf("%v; cannot restore %d Hz: %w", reactivateErr, oldRate, retryErr))
				return
			}
			orDiscardLogger(r.logger).Printf("%v; continuing at %d Hz", reactivateErr, oldRate)
			return
		}
		r.fail(reactivateErr)
		return
	}
	r.sampleRate = sampleRate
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
		r.inDouble = allocDoubles(r.inChannels, capacity)
		r.outDouble = allocDoubles(r.outChannels, capacity)
		r.inFloat = nil
		r.outFloat = nil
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
	default:
		r.inFloat = allocFloats(r.inChannels, capacity)
		r.outFloat = allocFloats(r.outChannels, capacity)
		r.inDouble = nil
		r.outDouble = nil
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

func allocDoubles(channels, frames int) [][]float64 {
	if channels <= 0 {
		return nil
	}
	buffers := make([][]float64, channels)
	for ch := range buffers {
		buffers[ch] = make([]float64, frames)
	}
	return buffers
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
	logger := log.New(os.Stderr, "plugwith-jack-client: ", 0)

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
	if cfg.debug {
		opts.Debug = func(line string) { logger.Printf("debug: %s", line) }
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

	client, status := jacklib.ClientOpen(vst3ClientName(cfg.name, &inst.Info), jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return errors.New("cannot connect to JACK")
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
		parts, err := vst3StateParts(inst)
		if err != nil {
			logger.Printf("cannot save plugin state: %v", err)
			return
		}
		if err := writeJACKState(cfg.saveStatePath, vst3host.Format, parts); err != nil {
			logger.Printf("cannot write plugin state %s: %v", cfg.saveStatePath, err)
		}
	}()

	if cfg.statePath != "" {
		parts, err := readJACKState(cfg.statePath, vst3host.Format)
		if err != nil {
			return fmt.Errorf("cannot load plugin state %s: %w", cfg.statePath, err)
		}
		if err := applyVST3State(inst, parts); err != nil {
			return fmt.Errorf("cannot apply plugin state %s: %w", cfg.statePath, err)
		}
	}
	if err := r.start(); err != nil {
		return err
	}
	started = true

	var editor *x11.VST3Editor
	if cfg.gui {
		editor = x11.NewVST3Editor(inst, logger, cfg.debug)
		if err := editor.Start(); err != nil {
			return err
		}
		// Close the editor before deactivating and destroying the plugin.
		defer editor.Close()
	}

	fmt.Printf("Plugin: %s (%s)\n", host.DisplayName(inst.Info.PluginName, inst.Info.FileName), inst.Info.Kind)
	if vendor := inst.Info.Vendor; vendor != "" {
		fmt.Printf("Vendor: %s\n", vendor)
	}
	fmt.Printf("Format: %s\n", vst3host.Format)
	fmt.Printf("Client: %s\n", client.GetName())
	fmt.Printf("Ports:  %s\n", strings.Join(r.portNames, ", "))
	for _, line := range latencyTailLines(inst.Info.LatencySamples, inst.Info.TailSamples) {
		fmt.Println(line)
	}
	if editor != nil {
		fmt.Println("Editor: X11 window opened")
	}
	logger.Printf("active; press Ctrl-C to quit")

	var editorDone <-chan struct{}
	if editor != nil {
		editorDone = editor.Done()
	}

	// Service restart requests, deferred sample rate changes and the plugin
	// GUI on the plugin's main thread.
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
		case <-editorDone:
			if err := r.fatal.load(); err != nil {
				return err
			}
			logger.Printf("editor closed, shutting down")
			return nil
		case <-ticker.C:
			r.service()
			if editor != nil && !editor.Pump() {
				logger.Printf("editor closed, shutting down")
				return nil
			}
		}
	}
}
