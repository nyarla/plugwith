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
	jacklib "github.com/xthexder/go-jack"
)

// defaultMaxBlock is the smallest maximum block size the CLAP plugin is
// activated with. JACK may grow its buffer without a reactivation; larger
// blocks are split by clap.Instance.Process.
const defaultMaxBlock = 8192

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

	inFloats  [][]float32
	outFloats [][]float32

	midiOutBuffer jacklib.MidiBuffer

	mu sync.Mutex

	done     chan struct{}
	doneOnce sync.Once

	sampleRate  int
	maxFrames   int
	pendingRate atomic.Uint32
	sizeWarning atomic.Bool
}

func newCLAPRuntime(inst *clap.Instance, plan portPlan, client *jacklib.Client, logger *log.Logger) *clapRuntime {
	return &clapRuntime{
		inst:        inst,
		plan:        plan,
		client:      client,
		logger:      logger,
		inChannels:  plan.audioIn,
		outChannels: plan.audioOut,
		done:        make(chan struct{}),
	}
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

	opts := clap.OpenOptions{PluginID: cfg.pluginID}
	if cfg.debug {
		opts.Debug = func(line string) { logger.Printf("debug: %s", line) }
	}
	inst, err := clap.Open(path, opts)
	if err != nil {
		return err
	}
	defer inst.Close()

	if cfg.gui {
		return errors.New("CLAP plugin editors are not supported yet")
	}

	plan, err := makeCLAPPortPlan(inst.AudioInputs(), inst.AudioOutputs(), inst.NoteInputs(), inst.NoteOutputs())
	if err != nil {
		return err
	}

	client, status := jacklib.ClientOpen(clapClientName(cfg.name, inst.Info), jacklib.NoStartServer)
	if client == nil {
		if err := jacklib.StrError(status); err != nil {
			return fmt.Errorf("cannot connect to JACK: %w", err)
		}
		return errors.New("cannot connect to JACK")
	}

	r := newCLAPRuntime(inst, plan, client, logger)
	defer r.stop()

	if err := r.start(); err != nil {
		return err
	}

	fmt.Printf("Plugin: %s (%s)\n", clapPluginName(inst.Info), inst.Info.Kind)
	if vendor := inst.Info.Vendor; vendor != "" {
		fmt.Printf("Vendor: %s\n", vendor)
	}
	fmt.Printf("Format: %s\n", clap.Format)
	fmt.Printf("Client: %s\n", client.GetName())
	fmt.Printf("Ports:  %s\n", strings.Join(r.portNames, ", "))
	logger.Printf("active; press Ctrl-C to quit")

	// Service host requests and deferred sample rate changes on the main
	// thread, which is the thread the plugin was created on.
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Printf("shutting down")
			return nil
		case <-r.done:
			logger.Printf("JACK server shut down")
			return nil
		case <-ticker.C:
			r.service()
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
	if err := r.inst.Activate(float64(sampleRate), 1, uint32(r.maxFrames)); err != nil {
		return err
	}
	if err := r.inst.StartProcessing(); err != nil {
		r.inst.Deactivate()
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
		r.client.Close()
		r.client = nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inst.StopProcessing()
	r.inst.Deactivate()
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
	r.mu.Lock()
	defer r.mu.Unlock()

	frames := int(nframes)
	if frames <= 0 {
		return 0
	}
	r.ensureBuffersLocked(frames)
	r.frames = frames

	r.midiOutBuffer = nil
	if r.midiOut != nil {
		r.midiOutBuffer = r.midiOut.MidiClearBuffer(nframes)
	}

	var events []clap.MIDIEvent
	if r.midiIn != nil {
		events = clapMIDIEvents(r.midiIn.GetMidiEvents(nframes), frames)
	}

	for ch, port := range r.audioIn {
		src := port.GetBuffer(nframes)
		dst := r.inFloats[ch][:frames]
		for i := range dst {
			if i < len(src) {
				dst[i] = float32(src[i])
			} else {
				dst[i] = 0
			}
		}
	}

	result, err := r.inst.Process(clap.ProcessFrame{
		Frames:  frames,
		Inputs:  r.clapInputs(frames),
		Outputs: r.clapOutputs(frames),
		Events:  events,
	})
	if err != nil {
		if r.sizeWarning.CompareAndSwap(false, true) {
			r.logger.Printf("CLAP process failed: %v", err)
		}
	} else {
		r.sizeWarning.Store(false)
	}

	for ch, port := range r.audioOut {
		dst := port.GetBuffer(nframes)
		src := r.outFloats[ch][:frames]
		for i := range dst {
			if i < len(src) {
				dst[i] = jacklib.AudioSample(src[i])
			} else {
				dst[i] = 0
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
	inputs := make([][]float32, len(r.inFloats))
	for ch := range r.inFloats {
		inputs[ch] = r.inFloats[ch][:frames]
	}
	return inputs
}

func (r *clapRuntime) clapOutputs(frames int) [][]float32 {
	outputs := make([][]float32, len(r.outFloats))
	for ch := range r.outFloats {
		outputs[ch] = r.outFloats[ch][:frames]
	}
	return outputs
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
	requests := r.inst.TakeRequests()
	if requests.Callback {
		r.inst.OnMainThread()
	}
	if requests.Restart {
		r.logger.Printf("plugin requested a restart")
		r.reactivate(r.sampleRate)
	}
	if requests.Process {
		r.logger.Printf("plugin requested processing")
	}
	if rate := r.pendingRate.Swap(0); rate != 0 && int(rate) != r.sampleRate {
		r.logger.Printf("sample rate changed to %d Hz, reactivating the plugin", rate)
		r.reactivate(int(rate))
	}
}

func (r *clapRuntime) reactivate(sampleRate int) {
	if sampleRate <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.inst.StopProcessing()
	r.inst.Deactivate()
	if err := r.inst.Activate(float64(sampleRate), 1, uint32(r.maxFrames)); err != nil {
		r.logger.Printf("cannot reactivate the CLAP plugin: %v", err)
		return
	}
	if err := r.inst.StartProcessing(); err != nil {
		r.logger.Printf("cannot restart CLAP processing: %v", err)
		r.inst.Deactivate()
		return
	}
	r.sampleRate = sampleRate
}

func (r *clapRuntime) ensureBuffersLocked(frames int) {
	if frames <= 0 {
		frames = 1
	}
	if frames <= r.capacity && len(r.inFloats) == r.inChannels && len(r.outFloats) == r.outChannels {
		return
	}
	capacity := frames
	if capacity < r.capacity {
		capacity = r.capacity
	}
	if capacity < defaultMaxBlock {
		capacity = defaultMaxBlock
	}
	r.inFloats = allocFloats(r.inChannels, capacity)
	r.outFloats = allocFloats(r.outChannels, capacity)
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

func clapMIDIEvents(events []*jacklib.MidiData, frames int) []clap.MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	result := make([]clap.MIDIEvent, 0, len(events))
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
		result = append(result, clap.MIDIEvent{Frame: frame, Data: data})
	}
	return result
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

func clapPluginName(info *clap.Info) string {
	if info.PluginName != "" {
		return info.PluginName
	}
	return info.FileName
}

func clapClientName(requested string, info *clap.Info) string {
	return composeClientName(requested, info.PluginName, info.FileName)
}
