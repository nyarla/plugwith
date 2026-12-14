package jack

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	ossignal "os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/gui/x11"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
	jacklib "github.com/xthexder/go-jack"
	"pipelined.dev/signal"
)

type processMode int

const (
	processModeFloat processMode = iota
	processModeDouble
)

// vst2Runtime owns the JACK client and the audio buffers used to transfer
// samples between JACK and a VST2 plugin.
type vst2Runtime struct {
	plugin *vst2.Plugin
	host   *vst2host.Host
	plan   portPlan
	client *jacklib.Client
	logger *log.Logger

	audioIn  []*jacklib.Port
	audioOut []*jacklib.Port
	midiIn   *jacklib.Port
	midiOut  *jacklib.Port

	portNames []string

	// latency is the normalized AEffect.InitialDelay reported by
	// format/vst2.Info. Keeping the pointer here means the JACK startup
	// message, port delay and Info cannot disagree about clamping.
	latency *uint32

	mode        processMode
	inChannels  int
	outChannels int
	capacity    int
	frames      int
	bufferSize  int
	allocated   bool

	inFloat   vst2.FloatBuffer
	outFloat  vst2.FloatBuffer
	inDouble  vst2.DoubleBuffer
	outDouble vst2.DoubleBuffer

	midiOutBuffer jacklib.MidiBuffer

	transport jackTransport
	timeInfo  atomic.Pointer[vst2.TimeInfo]

	// processLevel is published through Host.ProcessLevelFunc so the audio
	// thread never writes the Host field while a GUI thread reads it
	// (V2-05).
	processLevel atomic.Int32

	mu sync.Mutex

	done     chan struct{}
	doneOnce sync.Once

	sizeWarning atomic.Bool

	// logs carries process-callback messages to the service loop without
	// locking or allocating on the audio thread (X-06).
	logs rtLog
}

func newVST2Runtime(inst *vst2host.Instance, plan portPlan, client *jacklib.Client, logger *log.Logger) (*vst2Runtime, error) {
	mode, err := chooseVST2ProcessMode(inst.Info)
	if err != nil {
		return nil, err
	}
	r := &vst2Runtime{
		plugin:      inst.Plugin(),
		host:        inst.Host(),
		plan:        plan,
		client:      client,
		logger:      logger,
		mode:        mode,
		inChannels:  maxInt(1, plan.audioIn),
		outChannels: maxInt(1, plan.audioOut),
		latency:     inst.Info.LatencySamples,
		done:        make(chan struct{}),
	}
	r.host.TimeInfoFunc = r.timeInfoFunc
	r.processLevel.Store(int32(vst2.ProcessLevelUser))
	r.host.ProcessLevelFunc = func() vst2.ProcessLevel {
		return vst2.ProcessLevel(r.processLevel.Load())
	}
	return r, nil
}

func chooseVST2ProcessMode(info *vst2host.Info) (processMode, error) {
	if info.FloatProcessing {
		return processModeFloat, nil
	}
	if info.DoubleProcessing {
		return processModeDouble, nil
	}
	return 0, errors.New("plugin does not support the VST2 replacing process (neither float nor double)")
}

func (r *vst2Runtime) start() error {
	r.mu.Lock()
	r.configureLocked(int(r.client.GetSampleRate()), int(r.client.GetBufferSize()))
	r.mu.Unlock()

	if err := r.registerPorts(); err != nil {
		return err
	}
	applyLatency(r.audioOut, r.latency)
	// Tell the plugin about the MIDI support that the JACK ports provide.
	r.host.SendEvents = r.plan.midiIn
	r.host.ReceiveEvents = r.plan.midiOut
	if r.plan.midiOut {
		r.host.ProcessEvents = r.processPluginEvents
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

	// Publish the current transport before the plugin is resumed. The
	// process callback refreshes it for every block.
	r.updateTransport()

	// Resume before activating the client: JACK may call the process
	// callback as soon as the client is active.
	r.plugin.Resume()
	if code := r.client.Activate(); code != 0 {
		return fmt.Errorf("cannot activate the JACK client: %w", jacklib.StrError(code))
	}
	return nil
}

func (r *vst2Runtime) stop() {
	if r.client != nil {
		r.client.Close()
		r.client = nil
	}
	r.mu.Lock()
	r.freeBuffersLocked()
	r.mu.Unlock()
}

func (r *vst2Runtime) signalDone() {
	r.doneOnce.Do(func() { close(r.done) })
}

// service drains messages queued by the process callback on the main thread.
func (r *vst2Runtime) service() {
	r.logs.drain(r.logger)
}

func (r *vst2Runtime) registerPorts() error {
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

func (r *vst2Runtime) configureLocked(sampleRate, bufferSize int) {
	if sampleRate <= 0 {
		sampleRate = int(vst2host.DefaultSampleRate)
	}
	if bufferSize <= 0 {
		bufferSize = vst2host.DefaultBufferSize
	}
	r.host.SampleRate = signal.Frequency(sampleRate)
	r.host.BufferSize = bufferSize
	r.bufferSize = bufferSize
	r.plugin.SetSampleRate(signal.Frequency(sampleRate))
	r.plugin.SetBufferSize(bufferSize)
	r.allocateLocked(vst2RealtimeBufferFrames(bufferSize))
}

func (r *vst2Runtime) bufferSizeChanged(nframes uint32) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	size := int(nframes)
	if size <= 0 {
		return 0
	}
	r.host.BufferSize = size
	r.bufferSize = size
	r.plugin.SetBufferSize(size)
	r.allocateLocked(vst2RealtimeBufferFrames(size))
	return 0
}

// vst2RealtimeBufferFrames is the number of frames the VST2 runtime
// preallocates. Reserving the same default maximum as VST3 and CLAP keeps the
// common JACK block size allocation-free while still covering the current
// client buffer size (X-06).
func vst2RealtimeBufferFrames(bufferSize int) int {
	return maxInt(bufferSize, defaultMaxBlock)
}

func (r *vst2Runtime) sampleRateChanged(sampleRate uint32) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if sampleRate == 0 {
		return 0
	}
	rate := signal.Frequency(sampleRate)
	r.host.SampleRate = rate
	r.plugin.SetSampleRate(rate)
	return 0
}

func (r *vst2Runtime) allocateLocked(frames int) {
	if frames < 1 {
		frames = 1
	}
	if r.allocated && r.capacity == frames {
		return
	}
	r.freeBuffersLocked()
	switch r.mode {
	case processModeDouble:
		r.inDouble = vst2.NewDoubleBuffer(r.inChannels, frames)
		r.outDouble = vst2.NewDoubleBuffer(r.outChannels, frames)
	default:
		r.inFloat = vst2.NewFloatBuffer(r.inChannels, frames)
		r.outFloat = vst2.NewFloatBuffer(r.outChannels, frames)
	}
	r.capacity = frames
	r.allocated = true
}

func (r *vst2Runtime) freeBuffersLocked() {
	if !r.allocated {
		return
	}
	switch r.mode {
	case processModeDouble:
		r.inDouble.Free()
		r.outDouble.Free()
		r.inDouble = vst2.DoubleBuffer{}
		r.outDouble = vst2.DoubleBuffer{}
	default:
		r.inFloat.Free()
		r.outFloat.Free()
		r.inFloat = vst2.FloatBuffer{}
		r.outFloat = vst2.FloatBuffer{}
	}
	r.allocated = false
	r.capacity = 0
}

// process is the JACK realtime callback. All plugin calls happen under the
// same mutex as buffer reallocation, so the plugin never sees half updated
// sample buffers.
func (r *vst2Runtime) process(nframes uint32) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	// A plugin may ask for the current process level from the process
	// callback or from an event callback made inside it. Report realtime
	// only for the duration of the callback and restore the user level
	// afterwards (V2-05).
	restoreLevel := r.enterProcessLevel()
	defer restoreLevel()

	frames := int(nframes)
	if frames <= 0 {
		return 0
	}
	r.updateBufferSizeLocked(frames)
	r.frames = frames
	r.updateTransport()

	r.midiOutBuffer = nil
	if r.midiOut != nil {
		r.midiOutBuffer = r.midiOut.MidiClearBuffer(nframes)
	}
	if r.midiIn != nil {
		if events := r.midiIn.GetMidiEvents(nframes); len(events) > 0 {
			r.sendEvents(events)
		}
	}

	switch r.mode {
	case processModeDouble:
		r.processDouble(frames)
	default:
		r.processFloat(frames)
	}

	// The JACK MIDI buffer is only valid inside the process callback. Drop
	// the reference so late events can not write into a stale buffer.
	r.midiOutBuffer = nil
	r.frames = 0
	return 0
}

// updateBufferSizeLocked tells the plugin about the current JACK block size
// and grows the preallocated buffers only when the block exceeds them. The
// common case (512 through 8192 frames) does not allocate (X-06).
func (r *vst2Runtime) updateBufferSizeLocked(frames int) {
	if frames != r.bufferSize {
		r.bufferSize = frames
		r.host.BufferSize = frames
		r.plugin.SetBufferSize(frames)
	}
	if frames > r.capacity {
		if r.sizeWarning.CompareAndSwap(false, true) {
			r.logs.logBufferGrowth(frames)
		}
		r.allocateLocked(frames)
	}
}

// enterProcessLevel marks the host as processing realtime and returns a
// function that restores the user level. The JACK process callback calls it
// around every block so editor / idle callbacks do not see stale realtime
// state (V2-05).
func (r *vst2Runtime) enterProcessLevel() func() {
	if r.host == nil {
		return func() {}
	}
	r.processLevel.Store(int32(vst2.ProcessLevelRealtime))
	return func() { r.processLevel.Store(int32(vst2.ProcessLevelUser)) }
}

func (r *vst2Runtime) processFloat(frames int) {
	r.inFloat.Frames = frames
	r.outFloat.Frames = frames

	for i, port := range r.audioIn {
		copyToFloat(r.inFloat.Channel(i), port.GetBuffer(uint32(frames)))
	}
	for i := 0; i < r.outChannels; i++ {
		clear(r.outFloat.Channel(i))
	}

	r.plugin.ProcessFloat(r.inFloat, r.outFloat)

	for i, port := range r.audioOut {
		copyToJack(port.GetBuffer(uint32(frames)), r.outFloat.Channel(i))
	}
}

func (r *vst2Runtime) processDouble(frames int) {
	r.inDouble.Frames = frames
	r.outDouble.Frames = frames

	for i, port := range r.audioIn {
		copyToDouble(r.inDouble.Channel(i), port.GetBuffer(uint32(frames)))
	}
	for i := 0; i < r.outChannels; i++ {
		clear(r.outDouble.Channel(i))
	}

	r.plugin.ProcessDouble(r.inDouble, r.outDouble)

	for i, port := range r.audioOut {
		copyToJackDouble(port.GetBuffer(uint32(frames)), r.outDouble.Channel(i))
	}
}

func (r *vst2Runtime) sendEvents(events []*jacklib.MidiData) {
	vstEvents, sysex := midiToVST2(events, r.frames)
	if vstEvents == nil {
		for _, data := range sysex {
			data.Free()
		}
		return
	}
	r.plugin.Dispatch(vst2.PlugProcessEvents, 0, 0, unsafe.Pointer(vstEvents), 0)
	vstEvents.Free()
	for _, data := range sysex {
		data.Free()
	}
}

func (r *vst2Runtime) processPluginEvents(events *vst2.EventsPtr) {
	if events == nil || r.midiOut == nil || r.midiOutBuffer == nil {
		return
	}
	for i := 0; i < events.NumEvents(); i++ {
		switch event := events.Event(i).(type) {
		case *vst2.MIDIEvent:
			r.writeMIDI(event.DeltaFrames, vst2MIDIBytes(event))
		case *vst2.SysExMIDIEvent:
			r.writeMIDI(event.DeltaFrames, event.SysExDump.Bytes())
		}
	}
}

func (r *vst2Runtime) writeMIDI(delta int32, data []byte) {
	if len(data) == 0 || r.midiOutBuffer == nil {
		return
	}
	if delta < 0 {
		delta = 0
	}
	if r.frames > 0 && int(delta) >= r.frames {
		delta = int32(r.frames - 1)
	}
	r.midiOut.MidiEventWrite(&jacklib.MidiData{Time: uint32(delta), Buffer: data}, r.midiOutBuffer)
}

func copyToFloat(dst []float32, src []jacklib.AudioSample) {
	if len(dst) > len(src) {
		dst = dst[:len(src)]
	}
	for i := range dst {
		dst[i] = float32(src[i])
	}
}

func copyToDouble(dst []float64, src []jacklib.AudioSample) {
	if len(dst) > len(src) {
		dst = dst[:len(src)]
	}
	for i := range dst {
		dst[i] = float64(src[i])
	}
}

func copyToJack(dst []jacklib.AudioSample, src []float32) {
	if len(dst) > len(src) {
		dst = dst[:len(src)]
	}
	for i := range dst {
		dst[i] = jacklib.AudioSample(src[i])
	}
}

func copyToJackDouble(dst []jacklib.AudioSample, src []float64) {
	if len(dst) > len(src) {
		dst = dst[:len(src)]
	}
	for i := range dst {
		dst[i] = jacklib.AudioSample(src[i])
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func runVST2Client(path string, cfg config) error {
	logger := log.New(os.Stderr, "plugwith-jack-client: ", 0)

	ctx, stopSignals := ossignal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	opts := vst2host.Options{
		// The JACK client lives until the process exits. Keep the library
		// mapped so a plugin that leaves helper threads behind cannot crash
		// while it is unloaded; this matches the VST3 and CLAP JACK runtimes
		// (X-22).
		KeepLoaded: true,
		// The final MIDI port plan is known only after the plugin has been
		// opened, but many plugins ask the host about MIDI in effOpen. Tell
		// them yes while loading; start() narrows this to the ports that
		// were actually created.
		ConfigureHost: func(h *vst2host.Host) {
			h.SendEvents = true
			h.ReceiveEvents = true
		},
	}
	if cfg.debug {
		opts.Debug = func(line string) { logger.Printf("debug: %s", line) }
	}
	inst, err := vst2host.Open(path, opts)
	if err != nil {
		return err
	}
	defer inst.Close()

	var editor *x11.VST2Editor
	if cfg.gui {
		if !inst.Info.HasEditor {
			return fmt.Errorf("plugin %s does not provide an editor", host.DisplayName(inst.Info.PluginName, inst.Info.FileName))
		}
		editor = x11.NewVST2Editor(inst, logger, cfg.debug)
		// Set this before the plugin is resumed so sizeWindow requests made
		// from the audio thread can not race with a later assignment.
		inst.Host().SizeWindow = editor.RequestSize
	}

	plan, err := makeVST2PortPlan(inst.Info)
	if err != nil {
		return err
	}

	client, status := jacklib.ClientOpen(vst2ClientName(cfg.name, inst.Info), jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return errors.New("cannot connect to JACK")
	}

	r, err := newVST2Runtime(inst, plan, client, logger)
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
		parts, err := vst2StateParts(inst)
		if err != nil {
			logger.Printf("cannot save plugin state: %v", err)
			return
		}
		if err := writeJACKState(cfg.saveStatePath, vst2host.Format, parts); err != nil {
			logger.Printf("cannot write plugin state %s: %v", cfg.saveStatePath, err)
		}
	}()

	if cfg.statePath != "" {
		parts, err := readJACKState(cfg.statePath, vst2host.Format)
		if err != nil {
			return fmt.Errorf("cannot load plugin state %s: %w", cfg.statePath, err)
		}
		if err := applyVST2State(inst, parts); err != nil {
			return fmt.Errorf("cannot apply plugin state %s: %w", cfg.statePath, err)
		}
	}
	if err := r.start(); err != nil {
		return err
	}
	started = true
	if editor != nil {
		if err := editor.Start(ctx); err != nil {
			return err
		}
		defer editor.Close()
	}

	fmt.Printf("Plugin: %s (%s)\n", host.DisplayName(inst.Info.PluginName, inst.Info.FileName), inst.Info.Kind)
	if vendor := inst.Info.Vendor; vendor != "" {
		fmt.Printf("Vendor: %s\n", vendor)
	}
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
	ticker := time.NewTicker(16 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			logger.Printf("shutting down")
			return nil
		case <-r.done:
			logger.Printf("JACK server shut down")
			return nil
		case <-editorDone:
			logger.Printf("editor closed, shutting down")
			return nil
		case <-ticker.C:
			r.service()
		}
	}
}

// makeVST2PortPlan builds the JACK ports that reflect a VST2 plugin's type
// and declared connectivity.
func makeVST2PortPlan(info *vst2host.Info) (portPlan, error) {
	if info == nil {
		return portPlan{}, errors.New("plugin information is missing")
	}
	if !info.HeaderAvailable {
		return portPlan{}, errors.New("cannot determine the plugin audio I/O on this platform")
	}
	if info.Inputs < 0 || info.Outputs < 0 {
		return portPlan{}, fmt.Errorf("invalid plugin I/O: %d in / %d out", info.Inputs, info.Outputs)
	}

	plan := portPlan{
		audioIn:  info.Inputs,
		audioOut: info.Outputs,
		// CanReceiveMIDI treats instruments as receiving MIDI even when the
		// plugin does not answer the capability query.
		midiIn: info.CanReceiveMIDI(),
		// A synth may also emit MIDI (arpeggiators, MIDI effects, ...), but
		// only create an output port when the plugin actually says it can.
		midiOut: info.CanSendMIDI(),
	}
	if plan.audioIn == 0 && plan.audioOut == 0 && !plan.midiIn && !plan.midiOut {
		return portPlan{}, errors.New("plugin exposes no usable JACK ports")
	}
	return plan, nil
}

func vst2ClientName(requested string, info *vst2host.Info) string {
	return composeClientName(requested, info.PluginName, info.FileName)
}
