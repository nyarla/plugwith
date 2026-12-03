package jack

import (
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"unsafe"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	jacklib "github.com/xthexder/go-jack"
	"pipelined.dev/audio/vst2"
	"pipelined.dev/signal"
)

type processMode int

const (
	processFloat processMode = iota
	processDouble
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

	mode        processMode
	inChannels  int
	outChannels int
	capacity    int
	frames      int
	allocated   bool

	inFloat   vst2.FloatBuffer
	outFloat  vst2.FloatBuffer
	inDouble  vst2.DoubleBuffer
	outDouble vst2.DoubleBuffer

	midiOutBuffer jacklib.MidiBuffer

	mu sync.Mutex

	done     chan struct{}
	doneOnce sync.Once

	sizeWarning atomic.Bool
}

func newVST2Runtime(inst *vst2host.Instance, plan portPlan, client *jacklib.Client, logger *log.Logger) (*vst2Runtime, error) {
	mode, err := chooseVST2ProcessMode(inst.Info)
	if err != nil {
		return nil, err
	}
	return &vst2Runtime{
		plugin:      inst.Plugin(),
		host:        inst.Host(),
		plan:        plan,
		client:      client,
		logger:      logger,
		mode:        mode,
		inChannels:  maxInt(1, plan.audioIn),
		outChannels: maxInt(1, plan.audioOut),
		done:        make(chan struct{}),
	}, nil
}

func chooseVST2ProcessMode(info *vst2host.Info) (processMode, error) {
	if info.FloatProcessing {
		return processFloat, nil
	}
	if info.DoubleProcessing {
		return processDouble, nil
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

	// Tell the plugin about the MIDI support that the JACK ports provide.
	r.host.SendEvents = r.plan.midiIn
	r.host.ReceiveEvents = r.plan.midiOut
	if r.plan.midiOut {
		r.host.ProcessEvents = r.processPluginEvents
	}
	r.host.ProcessLevel = vst2.ProcessLevelRealtime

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
	r.plugin.SetSampleRate(signal.Frequency(sampleRate))
	r.plugin.SetBufferSize(bufferSize)
	r.allocateLocked(bufferSize)
}

func (r *vst2Runtime) bufferSizeChanged(nframes uint32) int {
	r.mu.Lock()
	defer r.mu.Unlock()

	size := int(nframes)
	if size <= 0 {
		return 0
	}
	r.host.BufferSize = size
	r.plugin.SetBufferSize(size)
	r.allocateLocked(size)
	return 0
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
	case processDouble:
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
	case processDouble:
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

	frames := int(nframes)
	if frames <= 0 {
		return 0
	}
	if frames > r.capacity {
		if r.sizeWarning.CompareAndSwap(false, true) {
			r.logger.Printf("JACK buffer size grew to %d, resizing plugin buffers", frames)
		}
		r.host.BufferSize = frames
		r.plugin.SetBufferSize(frames)
		r.allocateLocked(frames)
	}
	r.frames = frames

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
	case processDouble:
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
	vstEvents, sysex := midiToVST(events, r.frames)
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
			r.writeMIDI(event.DeltaFrames, vstMIDIBytes(event))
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
