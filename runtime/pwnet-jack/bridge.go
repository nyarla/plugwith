package pwnetjack

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/ctl"
)

var errJACKSampleRateChanged = errors.New("JACK sample rate changed")

type streamBackend interface {
	WriteAudio(samples []float32) (int, error)
	ReadAudio(dst []float32) (int, error)
	WriteMIDI(events []ctl.MIDIEvent) (int, error)
	ReadMIDI(dst []ctl.MIDIEvent) (int, error)
	AudioSendSamplePos() (uint64, bool)
	MIDISendSamplePos() (uint64, bool)
	AudioStreamStats() ctl.AudioStreamStats
	MIDIStreamStats() ctl.MIDIStreamStats
}

type ctlStreamBackend struct {
	client *ctl.Client
}

func (b ctlStreamBackend) WriteAudio(samples []float32) (int, error) {
	return b.client.WriteAudio(samples)
}

func (b ctlStreamBackend) ReadAudio(dst []float32) (int, error) {
	return b.client.ReadAudio(dst)
}

func (b ctlStreamBackend) WriteMIDI(events []ctl.MIDIEvent) (int, error) {
	return b.client.WriteMIDI(events)
}

func (b ctlStreamBackend) ReadMIDI(dst []ctl.MIDIEvent) (int, error) {
	return b.client.ReadMIDI(dst)
}

func (b ctlStreamBackend) AudioSendSamplePos() (uint64, bool) {
	return b.client.AudioSendSamplePos()
}

func (b ctlStreamBackend) MIDISendSamplePos() (uint64, bool) {
	return b.client.MIDISendSamplePos()
}

func (b ctlStreamBackend) AudioStreamStats() ctl.AudioStreamStats {
	return b.client.AudioStreamStats()
}

func (b ctlStreamBackend) MIDIStreamStats() ctl.MIDIStreamStats {
	return b.client.MIDIStreamStats()
}

type bridgeConfig struct {
	sampleRate      uint32
	framesPerPacket uint16
	audioIn         int
	audioOut        int
	midiIn          bool
	midiOut         bool
	ports           jackPorts
	pollInterval    time.Duration
	ringPackets     int
	midiEvents      int
	maxMIDIEvent    int
	logger          *logging.Logger
	latencySamples  *int
	tailSamples     *int
}

type bridgeCounters struct {
	xruns                     atomic.Uint64
	audioInFrames             atomic.Uint64
	audioOutFrames            atomic.Uint64
	audioOutputUnderrun       atomic.Uint64
	audioNetworkSentFrames    atomic.Uint64
	audioNetworkReadFrames    atomic.Uint64
	audioNetworkDroppedFrames atomic.Uint64
	audioNetworkWriteErrors   atomic.Uint64
	audioNetworkReadErrors    atomic.Uint64
	midiInputEvents           atomic.Uint64
	midiInputBeforeArm        atomic.Uint64
	midiInputTooLarge         atomic.Uint64
	midiInputScratchDropped   atomic.Uint64
	midiInputDropped          atomic.Uint64
	midiOutputEvents          atomic.Uint64
	midiOutputLate            atomic.Uint64
	midiOutputWriteErrors     atomic.Uint64
	midiNetworkSentEvents     atomic.Uint64
	midiNetworkReceived       atomic.Uint64
	midiNetworkSendErrors     atomic.Uint64
	midiNetworkReadErrors     atomic.Uint64
	midiOutOfRangeDropped     atomic.Uint64
	midiPacketTooLarge        atomic.Uint64
	midiInvalidDropped        atomic.Uint64
	midiOutputTooLarge        atomic.Uint64
	midiNetworkDropped        atomic.Uint64
}

// BridgeStats is a snapshot of the JACK bridge callback, ring and network
// statistics. It is intended for periodic/final logging and tests; audio
// processing never reads or locks it.
type BridgeStats struct {
	SampleRate                uint32
	FramesPerPacket           uint16
	AudioIn                   int
	AudioOut                  int
	MIDIIn                    bool
	MIDIOut                   bool
	XRuns                     uint64
	AudioInFrames             uint64
	AudioOutFrames            uint64
	AudioOutputUnderrun       uint64
	AudioInputDropped         uint64
	AudioOutputDropped        uint64
	AudioNetworkSent          uint64
	AudioNetworkRead          uint64
	AudioNetworkDropped       uint64
	AudioNetworkWriteErrors   uint64
	AudioNetworkReadErrors    uint64
	MIDIInputEvents           uint64
	MIDIInputBeforeArm        uint64
	MIDIInputTooLarge         uint64
	MIDIInputDropped          uint64
	MIDINetworkDropped        uint64
	MIDIOutputEvents          uint64
	MIDIOutputLate            uint64
	MIDIOutputWriteErrors     uint64
	MIDIOutputDropped         uint64
	MIDIOutputTooLarge        uint64
	MIDINetworkSent           uint64
	MIDINetworkReceived       uint64
	MIDINetworkSendErrors     uint64
	MIDINetworkReadErrors     uint64
	MIDIOutOfRangeDropped     uint64
	MIDIPacketTooLargeDropped uint64
	MIDIInvalidDropped        uint64
	AudioStream               ctl.AudioStreamStats
	MIDIStream                ctl.MIDIStreamStats
	LatencySamples            *int
	TailSamples               *int
}

func cloneOptionalInt(value *int) *int {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

// String formats the bridge statistics for non-audio logging.
func (s BridgeStats) String() string {
	return fmt.Sprintf(
		"rate=%d frames=%d audio=%d/%d midi=%v/%v xruns=%d "+
			"audio(in=%d out=%d underrun=%d drop=%d/%d netSent=%d netRead=%d netDrop=%d netErr=%d/%d) "+
			"midi(in=%d beforeArm=%d tooLarge=%d drop=%d netDrop=%d out=%d late=%d writeErr=%d drop=%d tooLarge=%d "+
			"netSent=%d netRead=%d netErr=%d/%d outOfRange=%d packetTooLarge=%d invalid=%d) "+
			"audioStream(sent=%d recv=%d drop=%d lost=%d inOverflow=%d outOverflow=%d underflow=%d sendErr=%d) "+
			"midiStream(sent=%d recv=%d drop=%d lost=%d sendErr=%d sysex=%d/%d inOverflow=%d outOverflow=%d queueOverflow=%d) latency=%s tail=%s",
		s.SampleRate, s.FramesPerPacket, s.AudioIn, s.AudioOut, s.MIDIIn, s.MIDIOut,
		s.XRuns,
		s.AudioInFrames, s.AudioOutFrames, s.AudioOutputUnderrun,
		s.AudioInputDropped, s.AudioOutputDropped,
		s.AudioNetworkSent, s.AudioNetworkRead, s.AudioNetworkDropped,
		s.AudioNetworkWriteErrors, s.AudioNetworkReadErrors,
		s.MIDIInputEvents, s.MIDIInputBeforeArm, s.MIDIInputTooLarge, s.MIDIInputDropped, s.MIDINetworkDropped,
		s.MIDIOutputEvents, s.MIDIOutputLate, s.MIDIOutputWriteErrors,
		s.MIDIOutputDropped, s.MIDIOutputTooLarge,
		s.MIDINetworkSent, s.MIDINetworkReceived,
		s.MIDINetworkSendErrors, s.MIDINetworkReadErrors,
		s.MIDIOutOfRangeDropped, s.MIDIPacketTooLargeDropped, s.MIDIInvalidDropped,
		s.AudioStream.SentPackets, s.AudioStream.ReceivedPackets, s.AudioStream.DroppedPackets,
		s.AudioStream.LostPackets, s.AudioStream.InputOverflowFrames, s.AudioStream.OutputOverflowFrames,
		s.AudioStream.OutputUnderflowFrames, s.AudioStream.SendErrors,
		s.MIDIStream.SentPackets, s.MIDIStream.ReceivedPackets, s.MIDIStream.DroppedPackets,
		s.MIDIStream.LostPackets, s.MIDIStream.SendErrors,
		s.MIDIStream.SentSysExEvents, s.MIDIStream.ReceivedSysExEvents,
		s.MIDIStream.InputOverflowEvents, s.MIDIStream.OutputOverflowEvents,
		s.MIDIStream.QueueOverflowPackets,
		formatOptionalInt(s.LatencySamples), formatOptionalInt(s.TailSamples),
	)
}

type bridge struct {
	jack    Jack
	backend streamBackend
	cfg     bridgeConfig

	audioInput  *audioRing
	audioOutput *audioRing
	midiInput   *midiEventRing
	midiOutput  *midiEventRing

	inBufs             [][]float32
	outBufs            [][]float32
	midiReadScratch    []JackMIDIEvent
	midiSendEvents     []ctl.MIDIEvent
	midiRecvEvents     []ctl.MIDIEvent
	audioInAccum       []float32
	audioInAccumFrames int
	audioOutRecv       []float32
	zeroBlock          []float32

	clock            atomic.Uint64
	armed            atomic.Bool
	jackBase         atomic.Uint64
	inputBaseStream  atomic.Uint64
	outputBaseStream atomic.Uint64
	bufferSize       atomic.Uint32
	sampleRateChange atomic.Uint64

	counters      bridgeCounters
	midiWarnedIn  atomic.Uint64
	midiWarnedOut atomic.Uint64

	failCh   chan error
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	started  atomic.Bool
}

const maxJackMIDIEventsPerCycle = 128

func newBridge(jack Jack, backend streamBackend, cfg bridgeConfig) (*bridge, error) {
	if jack == nil {
		return nil, errors.New("JACK client is required")
	}
	if backend == nil {
		return nil, errors.New("stream backend is required")
	}
	if cfg.sampleRate == 0 {
		return nil, errors.New("sample rate must be positive")
	}
	if cfg.framesPerPacket == 0 {
		return nil, errors.New("framesPerPacket must be positive")
	}
	if cfg.ringPackets <= 0 {
		cfg.ringPackets = defaultBridgeRingPackets
	}
	if cfg.midiEvents <= 0 {
		cfg.midiEvents = defaultBridgeMIDIEvents
	}
	if cfg.maxMIDIEvent <= 0 {
		codecCfg := audio.DefaultMIDIConfig()
		cfg.maxMIDIEvent = codecCfg.MaxPayloadSize() - audio.MIDIEventHeaderSize
		if cfg.maxMIDIEvent <= 0 {
			cfg.maxMIDIEvent = audio.MaxPayloadSize - audio.MIDIEventHeaderSize
		}
	}
	if cfg.invalid() {
		return nil, errors.New("invalid bridge configuration")
	}
	if cfg.audioIn != len(cfg.ports.audioIn) || cfg.audioOut != len(cfg.ports.audioOut) ||
		cfg.midiIn != cfg.ports.hasMidiIn || cfg.midiOut != cfg.ports.hasMidiOut {
		return nil, errors.New("JACK port configuration does not match instance ports")
	}
	frames := int(cfg.framesPerPacket)
	b := &bridge{
		jack:            jack,
		backend:         backend,
		cfg:             cfg,
		inBufs:          make([][]float32, cfg.audioIn),
		outBufs:         make([][]float32, cfg.audioOut),
		midiReadScratch: make([]JackMIDIEvent, maxJackMIDIEventsPerCycle),
		midiSendEvents:  make([]ctl.MIDIEvent, defaultBridgeMIDIBatch),
		midiRecvEvents:  make([]ctl.MIDIEvent, defaultBridgeMIDIBatch),
		audioInAccum:    make([]float32, cfg.audioIn*frames),
		audioOutRecv:    make([]float32, cfg.audioOut*frames),
		zeroBlock:       make([]float32, cfg.audioIn*frames),
		failCh:          make(chan error, 1),
		stopCh:          make(chan struct{}),
	}
	if cfg.audioIn > 0 {
		b.audioInput = newAudioRing(cfg.audioIn, frames, cfg.ringPackets)
	}
	if cfg.audioOut > 0 {
		b.audioOutput = newAudioRing(cfg.audioOut, frames, cfg.ringPackets)
	}
	if cfg.midiIn {
		b.midiInput = newMIDIEventRing(cfg.midiEvents, cfg.maxMIDIEvent)
	}
	if cfg.midiOut {
		b.midiOutput = newMIDIEventRing(cfg.midiEvents, cfg.maxMIDIEvent)
	}
	for i := range b.midiReadScratch {
		b.midiReadScratch[i].Data = make([]byte, 0, cfg.maxMIDIEvent)
	}
	for i := range b.midiSendEvents {
		b.midiSendEvents[i].Data = make([]byte, 0, cfg.maxMIDIEvent)
	}
	for i := range b.midiRecvEvents {
		b.midiRecvEvents[i].Data = make([]byte, 0, cfg.maxMIDIEvent)
	}
	b.bufferSize.Store(jack.BufferSize())
	return b, nil
}

func (c bridgeConfig) invalid() bool {
	return c.audioIn < 0 || c.audioOut < 0 ||
		(c.audioIn == 0 && c.audioOut == 0 && !c.midiIn && !c.midiOut)
}

func (b *bridge) Callbacks() JackCallbacks {
	return JackCallbacks{
		Process:    b.process,
		BufferSize: b.bufferSizeChanged,
		SampleRate: b.sampleRateChanged,
		XRun:       b.xrun,
	}
}

func (b *bridge) Failures() <-chan error {
	return b.failCh
}

func (b *bridge) reportFailure(err error) {
	if b == nil || err == nil {
		return
	}
	select {
	case b.failCh <- err:
	default:
	}
}

func (b *bridge) bufferSizeChanged(nframes uint32) int {
	if b != nil {
		b.bufferSize.Store(nframes)
	}
	return 0
}

func (b *bridge) sampleRateChanged(rate uint32) int {
	if b == nil {
		return 0
	}
	if rate != b.cfg.sampleRate {
		b.sampleRateChange.Store(uint64(rate))
		b.reportFailure(errJACKSampleRateChanged)
		return 1
	}
	return 0
}

func (b *bridge) xrun() int {
	if b != nil {
		b.counters.xruns.Add(1)
	}
	return 0
}

func (b *bridge) arm(audioStartPos, midiStartPos uint64) {
	if b == nil {
		return
	}
	activeAudio := b.cfg.audioIn > 0 || b.cfg.audioOut > 0
	activeMIDI := b.cfg.midiIn || b.cfg.midiOut
	var common uint64
	hasCommon := false
	var audioCursor uint64
	hasAudioCursor := false
	if activeAudio {
		cursor, ok := b.backend.AudioSendSamplePos()
		if ok {
			audioCursor = cursor
			hasAudioCursor = true
			common = cursor
			hasCommon = true
		} else {
			common = audioStartPos
			hasCommon = true
		}
	}
	if activeMIDI {
		cursor, ok := b.backend.MIDISendSamplePos()
		if ok {
			if !hasCommon || cursor > common {
				common = cursor
			}
			hasCommon = true
		} else if !hasCommon || midiStartPos > common {
			common = midiStartPos
			hasCommon = true
		}
	}
	if !hasCommon {
		common = audioStartPos
		if midiStartPos > common {
			common = midiStartPos
		}
	}
	var lead uint64
	if activeMIDI {
		lead = 2 * uint64(b.cfg.framesPerPacket)
	}
	jackBase := b.clock.Load()
	b.jackBase.Store(jackBase)
	b.outputBaseStream.Store(common)
	b.inputBaseStream.Store(common + lead)
	if b.audioInput != nil {
		prefill := lead
		if activeAudio && hasAudioCursor && common > audioCursor {
			prefill += common - audioCursor
		}
		frames := int(b.cfg.framesPerPacket)
		for prefill > 0 {
			chunk := prefill
			if chunk > uint64(frames) {
				chunk = uint64(frames)
			}
			b.audioInput.pushFlat(b.zeroBlock, frames, int(chunk))
			prefill -= chunk
		}
	}
	b.armed.Store(true)
}

func (b *bridge) Start(audioStartPos, midiStartPos uint64) {
	if b == nil || !b.started.CompareAndSwap(false, true) {
		return
	}
	b.arm(audioStartPos, midiStartPos)
	b.wg.Add(1)
	go b.runNetwork()
}

func (b *bridge) Stop() {
	if b == nil {
		return
	}
	b.armed.Store(false)
	b.stopOnce.Do(func() { close(b.stopCh) })
	b.wg.Wait()
}

func (b *bridge) runNetwork() {
	defer b.wg.Done()
	interval := b.cfg.pollInterval
	if interval <= 0 {
		interval = time.Duration(b.cfg.framesPerPacket) * time.Second /
			time.Duration(4*b.cfg.sampleRate)
		if interval <= 0 {
			interval = 200 * time.Microsecond
		}
		if interval < 200*time.Microsecond {
			interval = 200 * time.Microsecond
		}
		if interval > 2*time.Millisecond {
			interval = 2 * time.Millisecond
		}
	}
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		b.pollNetworkOnce()
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(interval)
		select {
		case <-b.stopCh:
			return
		case <-timer.C:
		}
	}
}

func (b *bridge) pollNetworkOnce() {
	if b == nil {
		return
	}
	b.pollAudioInput()
	b.pollAudioOutput()
	b.pollMIDIInput()
	b.pollMIDIOutput()
	b.warnMIDILimits()
}

func (b *bridge) warnMIDILimits() {
	if b == nil || b.cfg.logger == nil {
		return
	}
	inTooLarge := b.counters.midiInputTooLarge.Load()
	if inTooLarge > b.midiWarnedIn.Load() {
		b.midiWarnedIn.Store(inTooLarge)
		b.cfg.logger.Warnf("JACK MIDI input event dropped: event exceeds stream payload limit (total=%d)", inTooLarge)
	}
	outTooLarge := b.counters.midiOutputTooLarge.Load()
	if outTooLarge > b.midiWarnedOut.Load() {
		b.midiWarnedOut.Store(outTooLarge)
		b.cfg.logger.Warnf("MIDI output event dropped: event exceeds stream payload limit (total=%d)", outTooLarge)
	}
}

func (b *bridge) pollAudioInput() {
	if b.audioInput == nil || b.cfg.audioIn == 0 {
		return
	}
	frames := int(b.cfg.framesPerPacket)
	if b.audioInAccumFrames < frames {
		remaining := frames - b.audioInAccumFrames
		n := b.audioInput.readFlat(b.audioInAccum, frames, b.audioInAccumFrames, remaining)
		b.audioInAccumFrames += n
	}
	if b.audioInAccumFrames < frames {
		return
	}
	n, err := b.backend.WriteAudio(b.audioInAccum)
	b.audioInAccumFrames = 0
	if err != nil {
		if !errors.Is(err, ctl.ErrStreamNotActive) && !errors.Is(err, ctl.ErrStreamClosed) {
			b.counters.audioNetworkWriteErrors.Add(1)
		}
		return
	}
	if n > 0 {
		b.counters.audioNetworkSentFrames.Add(uint64(n))
	}
	if n < frames {
		if n < 0 {
			n = 0
		}
		b.counters.audioNetworkDroppedFrames.Add(uint64(frames - n))
	}
}

func (b *bridge) pollAudioOutput() {
	if b.audioOutput == nil || b.cfg.audioOut == 0 {
		return
	}
	frames := int(b.cfg.framesPerPacket)
	n, err := b.backend.ReadAudio(b.audioOutRecv)
	if err != nil {
		if !errors.Is(err, ctl.ErrStreamNotActive) && !errors.Is(err, ctl.ErrStreamClosed) &&
			!errors.Is(err, ctl.ErrAudioStreamNoOutput) {
			b.counters.audioNetworkReadErrors.Add(1)
		}
		return
	}
	if n <= 0 {
		return
	}
	if n > frames {
		n = frames
	}
	b.audioOutput.pushFlat(b.audioOutRecv, frames, n)
	b.counters.audioNetworkReadFrames.Add(uint64(n))
}

func (b *bridge) pollMIDIInput() {
	if b.midiInput == nil || !b.cfg.midiIn {
		return
	}
	count := 0
	for count < len(b.midiSendEvents) {
		slot := b.midiInput.next()
		if slot == nil {
			break
		}
		ev := &b.midiSendEvents[count]
		ev.SamplePos = slot.samplePos
		ev.FrameOffset = 0
		if cap(ev.Data) < slot.dataLen {
			ev.Data = make([]byte, slot.dataLen)
		} else {
			ev.Data = ev.Data[:slot.dataLen]
		}
		copy(ev.Data, slot.data[:slot.dataLen])
		b.midiInput.consume()
		count++
	}
	if count > 0 {
		b.flushMIDIInput(b.midiSendEvents[:count])
	}
}

func (b *bridge) flushMIDIInput(events []ctl.MIDIEvent) {
	if len(events) == 0 {
		return
	}
	accepted, err := b.backend.WriteMIDI(events)
	if err == nil {
		b.counters.midiNetworkSentEvents.Add(uint64(accepted))
		if accepted < len(events) {
			b.counters.midiNetworkSendErrors.Add(1)
			b.counters.midiNetworkDropped.Add(uint64(len(events) - accepted))
		}
		return
	}
	if errors.Is(err, ctl.ErrStreamClosed) || errors.Is(err, ctl.ErrMIDIStreamNotActive) {
		b.counters.midiNetworkSendErrors.Add(1)
		b.counters.midiNetworkDropped.Add(uint64(len(events)))
		return
	}
	// A batch can fail because one event is stale, malformed or overflows one
	// packet block. Retry individually so valid events still reach the stream.
	for i := range events {
		accepted, err := b.backend.WriteMIDI(events[i : i+1])
		if err == nil {
			b.counters.midiNetworkSentEvents.Add(uint64(accepted))
			if accepted == 0 {
				b.counters.midiNetworkSendErrors.Add(1)
				b.counters.midiNetworkDropped.Add(1)
			}
			continue
		}
		b.counters.midiNetworkSendErrors.Add(1)
		b.counters.midiNetworkDropped.Add(1)
		switch {
		case errors.Is(err, ctl.ErrMIDIEventOutOfRange):
			b.counters.midiOutOfRangeDropped.Add(1)
		case errors.Is(err, ctl.ErrMIDIPacketTooLarge):
			b.counters.midiPacketTooLarge.Add(1)
		case errors.Is(err, ctl.ErrInvalidMIDIEvents):
			b.counters.midiInvalidDropped.Add(1)
		case errors.Is(err, ctl.ErrMIDIStreamNotActive), errors.Is(err, ctl.ErrStreamClosed):
			return
		}
	}
}

func (b *bridge) pollMIDIOutput() {
	if b.midiOutput == nil || !b.cfg.midiOut {
		return
	}
	n, err := b.backend.ReadMIDI(b.midiRecvEvents)
	if err != nil {
		if !errors.Is(err, ctl.ErrMIDIStreamNotActive) && !errors.Is(err, ctl.ErrStreamClosed) {
			b.counters.midiNetworkReadErrors.Add(1)
		}
		return
	}
	for i := 0; i < n; i++ {
		ev := &b.midiRecvEvents[i]
		if len(ev.Data) == 0 {
			b.counters.midiInvalidDropped.Add(1)
			continue
		}
		if len(ev.Data) > b.cfg.maxMIDIEvent {
			b.counters.midiOutputTooLarge.Add(1)
			continue
		}
		if !b.midiOutput.push(ev.SamplePos, ev.Data) {
			// Too large events were handled above; a false return here means
			// the consumer currently holds the target ring slot.
			continue
		}
		b.counters.midiNetworkReceived.Add(1)
	}
}

func (b *bridge) process(nframes uint32) int {
	if b == nil || nframes == 0 {
		return 0
	}
	if !b.armed.Load() {
		if b.audioOutput != nil && b.cfg.audioOut > 0 {
			for ch := range b.outBufs {
				b.outBufs[ch] = b.jack.AudioBuffer(b.cfg.ports.audioOut[ch], nframes)
				if b.outBufs[ch] != nil {
					clear(b.outBufs[ch])
				}
			}
		}
		if b.cfg.midiOut && b.cfg.ports.hasMidiOut {
			b.jack.ClearMIDI(b.cfg.ports.midiOut, nframes)
		}
		if b.cfg.midiIn && b.cfg.ports.hasMidiIn {
			_, total := b.jack.ReadMIDI(b.cfg.ports.midiIn, nframes, b.midiReadScratch)
			if total > 0 {
				b.counters.midiInputBeforeArm.Add(uint64(total))
			}
		}
		return 0
	}
	cycleStart := b.clock.Load()

	if b.audioOutput != nil && b.cfg.audioOut > 0 {
		for ch := range b.outBufs {
			b.outBufs[ch] = b.jack.AudioBuffer(b.cfg.ports.audioOut[ch], nframes)
		}
		n := b.audioOutput.readChannels(b.outBufs, int(nframes))
		if n < int(nframes) {
			for ch := range b.outBufs {
				buf := b.outBufs[ch]
				if n < len(buf) {
					clear(buf[n:])
				}
			}
			b.counters.audioOutputUnderrun.Add(uint64(int(nframes) - n))
		}
		b.counters.audioOutFrames.Add(uint64(nframes))
	}

	if b.audioInput != nil && b.cfg.audioIn > 0 {
		for ch := range b.inBufs {
			b.inBufs[ch] = b.jack.AudioBuffer(b.cfg.ports.audioIn[ch], nframes)
		}
		b.audioInput.pushChannels(b.inBufs, int(nframes))
		b.counters.audioInFrames.Add(uint64(nframes))
	}

	if b.cfg.midiOut && b.cfg.ports.hasMidiOut {
		b.jack.ClearMIDI(b.cfg.ports.midiOut, nframes)
		if b.midiOutput != nil {
			b.drainMIDIOutput(cycleStart, nframes)
		}
	}

	if b.cfg.midiIn && b.cfg.ports.hasMidiIn {
		n, total := b.jack.ReadMIDI(b.cfg.ports.midiIn, nframes, b.midiReadScratch)
		if total > n {
			b.counters.midiInputScratchDropped.Add(uint64(total - n))
		}
		baseJack := b.jackBase.Load()
		baseStream := b.inputBaseStream.Load()
		cycleStream := mapJackToStream(cycleStart, baseJack, baseStream)
		for i := 0; i < n; i++ {
			ev := &b.midiReadScratch[i]
			if ev.Overflow || len(ev.Data) == 0 || len(ev.Data) > b.cfg.maxMIDIEvent {
				b.counters.midiInputTooLarge.Add(1)
				continue
			}
			if ev.Time >= nframes {
				b.counters.midiInputDropped.Add(1)
				continue
			}
			pos := cycleStream + uint64(ev.Time)
			if b.midiInput == nil {
				b.counters.midiInputDropped.Add(1)
				continue
			}
			if !b.midiInput.push(pos, ev.Data) {
				// The ring counted the dropped new event on overflow.
				continue
			}
			b.counters.midiInputEvents.Add(1)
		}
	}

	b.clock.Store(cycleStart + uint64(nframes))
	return 0
}

func mapJackToStream(jackPos, baseJack, baseStream uint64) uint64 {
	if jackPos >= baseJack {
		return baseStream + (jackPos - baseJack)
	}
	delta := baseJack - jackPos
	if delta > baseStream {
		return 0
	}
	return baseStream - delta
}

func mapStreamToJack(streamPos, baseStream, baseJack uint64) uint64 {
	if streamPos >= baseStream {
		return baseJack + (streamPos - baseStream)
	}
	delta := baseStream - streamPos
	if delta > baseJack {
		return 0
	}
	return baseJack - delta
}

func (b *bridge) drainMIDIOutput(cycleStart uint64, nframes uint32) {
	if b.midiOutput == nil {
		return
	}
	baseJack := b.jackBase.Load()
	baseStream := b.outputBaseStream.Load()
	cycleEnd := cycleStart + uint64(nframes)
	for {
		slot := b.midiOutput.next()
		if slot == nil {
			return
		}
		target := mapStreamToJack(slot.samplePos, baseStream, baseJack)
		if target >= cycleEnd {
			return
		}
		offset := uint32(0)
		if target < cycleStart {
			b.counters.midiOutputLate.Add(1)
			offset = 0
		} else {
			offset = uint32(target - cycleStart)
		}
		data := slot.data[:slot.dataLen]
		if err := b.jack.WriteMIDI(b.cfg.ports.midiOut, offset, data); err != nil {
			b.counters.midiOutputWriteErrors.Add(1)
		} else {
			b.counters.midiOutputEvents.Add(1)
		}
		b.midiOutput.consume()
	}
}

func (b *bridge) Stats() BridgeStats {
	if b == nil {
		return BridgeStats{}
	}
	var inOld, inNew, outOld, outNew uint64
	if b.audioInput != nil {
		inOld, inNew = b.audioInput.droppedFrames()
	}
	if b.audioOutput != nil {
		outOld, outNew = b.audioOutput.droppedFrames()
	}
	var midiOutOld, midiOutNew uint64
	if b.midiOutput != nil {
		midiOutOld, midiOutNew = b.midiOutput.droppedEvents()
	}
	var midiInOld, midiInNew uint64
	if b.midiInput != nil {
		midiInOld, midiInNew = b.midiInput.droppedEvents()
	}
	stats := BridgeStats{
		SampleRate:                b.cfg.sampleRate,
		FramesPerPacket:           b.cfg.framesPerPacket,
		AudioIn:                   b.cfg.audioIn,
		AudioOut:                  b.cfg.audioOut,
		MIDIIn:                    b.cfg.midiIn,
		MIDIOut:                   b.cfg.midiOut,
		XRuns:                     b.counters.xruns.Load(),
		AudioInFrames:             b.counters.audioInFrames.Load(),
		AudioOutFrames:            b.counters.audioOutFrames.Load(),
		AudioOutputUnderrun:       b.counters.audioOutputUnderrun.Load(),
		AudioInputDropped:         inOld + inNew,
		AudioOutputDropped:        outOld + outNew,
		AudioNetworkSent:          b.counters.audioNetworkSentFrames.Load(),
		AudioNetworkRead:          b.counters.audioNetworkReadFrames.Load(),
		AudioNetworkDropped:       b.counters.audioNetworkDroppedFrames.Load(),
		AudioNetworkWriteErrors:   b.counters.audioNetworkWriteErrors.Load(),
		AudioNetworkReadErrors:    b.counters.audioNetworkReadErrors.Load(),
		MIDIInputEvents:           b.counters.midiInputEvents.Load(),
		MIDIInputBeforeArm:        b.counters.midiInputBeforeArm.Load(),
		MIDIInputTooLarge:         b.counters.midiInputTooLarge.Load(),
		MIDIInputDropped:          midiInOld + midiInNew + b.counters.midiInputScratchDropped.Load() + b.counters.midiInputDropped.Load(),
		MIDINetworkDropped:        b.counters.midiNetworkDropped.Load(),
		MIDIOutputEvents:          b.counters.midiOutputEvents.Load(),
		MIDIOutputLate:            b.counters.midiOutputLate.Load(),
		MIDIOutputWriteErrors:     b.counters.midiOutputWriteErrors.Load(),
		MIDIOutputDropped:         midiOutOld + midiOutNew,
		MIDIOutputTooLarge:        b.counters.midiOutputTooLarge.Load(),
		MIDINetworkSent:           b.counters.midiNetworkSentEvents.Load(),
		MIDINetworkReceived:       b.counters.midiNetworkReceived.Load(),
		MIDINetworkSendErrors:     b.counters.midiNetworkSendErrors.Load(),
		MIDINetworkReadErrors:     b.counters.midiNetworkReadErrors.Load(),
		MIDIOutOfRangeDropped:     b.counters.midiOutOfRangeDropped.Load(),
		MIDIPacketTooLargeDropped: b.counters.midiPacketTooLarge.Load(),
		MIDIInvalidDropped:        b.counters.midiInvalidDropped.Load(),
		LatencySamples:            cloneOptionalInt(b.cfg.latencySamples),
		TailSamples:               cloneOptionalInt(b.cfg.tailSamples),
	}
	if b.backend != nil {
		stats.AudioStream = b.backend.AudioStreamStats()
		stats.MIDIStream = b.backend.MIDIStreamStats()
	}
	return stats
}
