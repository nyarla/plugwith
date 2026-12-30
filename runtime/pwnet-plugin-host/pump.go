package pwnetpluginhost

import (
	"fmt"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	rpluginhost "github.com/nyarla/plugwith/runtime/pluginhost"
)

func pumpInterval(frames int, sampleRate uint32) time.Duration {
	if frames <= 0 {
		frames = int(audio.FramesPerPacket)
	}
	if sampleRate == 0 {
		sampleRate = audio.SampleRate
	}
	interval := time.Duration(frames) * time.Second / time.Duration(sampleRate)
	if interval <= 0 {
		interval = time.Millisecond
	}
	return interval
}

func (r *runtimeState) activePumpStreams() (*pluginHostStream, *pluginHostMIDIStream) {
	if r == nil {
		return nil, nil
	}
	r.streamMu.RLock()
	defer r.streamMu.RUnlock()
	var audioStream *pluginHostStream
	var midiStream *pluginHostMIDIStream
	for _, stream := range r.streams {
		switch typed := stream.(type) {
		case *pluginHostStream:
			if typed.isActive() {
				audioStream = typed
			}
		case *pluginHostMIDIStream:
			if typed.isActive() {
				midiStream = typed
			}
		}
	}
	return audioStream, midiStream
}

func (r *runtimeState) activePumpConfig(fallbackFrames int, fallbackRate uint32) (int, uint32) {
	audioStream, midiStream := r.activePumpStreams()
	switch {
	case audioStream != nil:
		frames := int(audioStream.audioCfg.FramesPerPacket)
		rate := audioStream.audioCfg.SampleRate
		if frames <= 0 {
			frames = fallbackFrames
		}
		if rate == 0 {
			rate = fallbackRate
		}
		return frames, rate
	case midiStream != nil:
		frames := int(midiStream.config.FramesPerPacket)
		rate := midiStream.config.SampleRate
		if frames <= 0 {
			frames = fallbackFrames
		}
		if rate == 0 {
			rate = fallbackRate
		}
		return frames, rate
	default:
		return fallbackFrames, fallbackRate
	}
}

// ensurePump starts the single shared processing pump for the instance. Audio
// and MIDI streams share this pump and the instance frame clock.
func (r *runtimeState) ensurePump() {
	if r == nil {
		return
	}
	r.pumpMu.Lock()
	if r.pumpRunning {
		r.pumpMu.Unlock()
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	reset := make(chan struct{}, 1)
	r.pumpTimingMu.Lock()
	r.pumpReset = reset
	r.pumpHoldUntil = time.Time{}
	r.pumpTicks = 0
	r.pumpTimingMu.Unlock()
	r.pumpRunning = true
	r.pumpStop = stop
	r.pumpDone = done
	r.pumpMu.Unlock()
	go r.runPump(stop, done, reset)
}

// stopPump stops the shared pump and waits for its goroutine to exit. It is
// idempotent and never called from the pump goroutine itself.
func (r *runtimeState) stopPump() {
	if r == nil {
		return
	}
	r.pumpMu.Lock()
	if !r.pumpRunning || r.pumpStop == nil {
		r.pumpMu.Unlock()
		return
	}
	stop := r.pumpStop
	done := r.pumpDone
	r.pumpRunning = false
	r.pumpStop = nil
	r.pumpDone = nil
	close(stop)
	r.pumpMu.Unlock()
	<-done
	r.pumpTimingMu.Lock()
	r.pumpReset = nil
	r.pumpHoldUntil = time.Time{}
	r.pumpTicks = 0
	r.pumpTimingMu.Unlock()
}

// holdPump delays the shared processing pump until at least d from now so a
// stream joining an already ticking instance has time to deliver its first
// input blocks before the pump advances past them.
func (r *runtimeState) holdPump(d time.Duration) {
	if r == nil || d <= 0 {
		return
	}
	deadline := r.streamClockOrDefault().Now().Add(d)
	r.pumpTimingMu.Lock()
	if r.pumpTicks == 0 || r.pumpReset == nil {
		r.pumpTimingMu.Unlock()
		return
	}
	if deadline.After(r.pumpHoldUntil) {
		r.pumpHoldUntil = deadline
	}
	reset := r.pumpReset
	r.pumpTimingMu.Unlock()
	select {
	case reset <- struct{}{}:
	default:
	}
}

func (r *runtimeState) pumpHoldDeadline() time.Time {
	if r == nil {
		return time.Time{}
	}
	r.pumpTimingMu.Lock()
	defer r.pumpTimingMu.Unlock()
	return r.pumpHoldUntil
}

func (r *runtimeState) recordPumpTick() {
	if r == nil {
		return
	}
	r.pumpTimingMu.Lock()
	r.pumpTicks++
	r.pumpTimingMu.Unlock()
}

func (r *runtimeState) runPump(stop <-chan struct{}, done chan<- struct{}, reset <-chan struct{}) {
	defer close(done)
	clock := r.streamClockOrDefault()
	reorderDelay := r.streamReorderDelayOrDefault()
	frames, sampleRate := r.activePumpConfig(int(audio.FramesPerPacket), audio.SampleRate)
	interval := pumpInterval(frames, sampleRate)
	next := clock.Now().Add(interval + reorderDelay)
	timer := clock.NewTimer(next.Sub(clock.Now()))
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		default:
		}
		if hold := r.pumpHoldDeadline(); hold.After(next) {
			next = hold
		}
		if clock.Now().Before(next) {
			timer.ResetAt(next)
			select {
			case <-stop:
				return
			case <-reset:
				continue
			case <-timer.C():
			}
			continue
		}
		processed, newFrames, newRate := r.processPumpTick()
		if processed {
			frames, sampleRate = newFrames, newRate
		} else {
			frames, sampleRate = r.activePumpConfig(frames, sampleRate)
		}
		interval = pumpInterval(frames, sampleRate)
		next = next.Add(interval)
	}
}

func (r *runtimeState) failPumpStreams(audioStream *pluginHostStream, midiStream *pluginHostMIDIStream, err error) {
	if audioStream != nil && audioStream.markFailed() {
		r.handleStreamFailure(audioStream.streamID, err)
		audioStream.closeProcDone()
	}
	if midiStream != nil && midiStream.markFailed() {
		r.handleStreamFailure(midiStream.streamID, err)
		midiStream.recordProcessError()
	}
}

// processPumpTick processes one shared block at the next unprocessed sample
// position. Audio blocks determine the pump block size when an audio stream is
// active; a MIDI-only stream uses its own framesPerPacket. MIDI input events
// are mapped to the absolute block range and output events are grouped into
// each MIDI stream's packet boundaries.
func (r *runtimeState) processPumpTick() (processed bool, frames int, sampleRate uint32) {
	r.pumpOpMu.Lock()
	defer r.pumpOpMu.Unlock()
	if hold := r.pumpHoldDeadline(); !hold.IsZero() && r.streamClockOrDefault().Now().Before(hold) {
		return false, 0, 0
	}
	audioStream, midiStream := r.activePumpStreams()
	if audioStream == nil && midiStream == nil {
		return false, 0, 0
	}
	if audioStream != nil {
		frames = int(audioStream.audioCfg.FramesPerPacket)
		sampleRate = audioStream.audioCfg.SampleRate
	} else {
		frames = int(midiStream.config.FramesPerPacket)
		sampleRate = midiStream.config.SampleRate
	}
	if frames <= 0 {
		return false, 0, 0
	}
	samplePos := r.frameClockRef().Current()
	var inputEvents []rpluginhost.MIDIEvent
	if midiStream != nil {
		inputEvents = midiStream.collectInputEvents(samplePos, uint64(frames))
	}
	if audioStream != nil {
		flags := audioStream.prepareBlockInput()
		sequence := audioStream.sequence
		outEvents, err := audioStream.processBlockWithMIDI(samplePos, sequence, flags, inputEvents)
		if err != nil {
			r.failPumpStreams(audioStream, midiStream, err)
			return true, frames, sampleRate
		}
		audioStream.sequence++
		if midiStream != nil {
			midiStream.addOutputEvents(samplePos, frames, outEvents)
			midiStream.recordProcessed()
			midiStream.flushPending(samplePos + uint64(frames))
		}
	} else if midiStream != nil {
		if err := r.processMIDIOnlyBlock(midiStream, samplePos, frames, inputEvents); err != nil {
			r.failPumpStreams(nil, midiStream, fmt.Errorf("process plugin: stream=%d samplePos=%d: %w", midiStream.streamID, samplePos, err))
			return true, frames, sampleRate
		}
		midiStream.recordProcessed()
		midiStream.flushPending(samplePos + uint64(frames))
	}
	r.frameClockRef().Advance(uint64(frames))
	r.recordPumpTick()
	return true, frames, sampleRate
}

func (r *runtimeState) ensurePumpScratch(inputs, outputs, frames int) {
	if r.pumpScratchFrames == frames && r.pumpScratchInputs == inputs && r.pumpScratchOutputs == outputs &&
		len(r.pumpInputChannels) == inputs && len(r.pumpOutputChannels) == outputs {
		return
	}
	r.pumpScratchFrames = frames
	r.pumpScratchInputs = inputs
	r.pumpScratchOutputs = outputs
	r.pumpInputSamples = make([]float32, inputs*frames)
	r.pumpOutputSamples = make([]float32, outputs*frames)
	r.pumpInputChannels = make([][]float32, inputs)
	r.pumpOutputChannels = make([][]float32, outputs)
}

func (r *runtimeState) processMIDIOnlyBlock(midiStream *pluginHostMIDIStream, samplePos uint64, frames int, events []rpluginhost.MIDIEvent) error {
	inputs, outputs := r.instance.audioChannelCounts()
	r.ensurePumpScratch(inputs, outputs, frames)
	blockFrames := int(r.instance.framesPerPacket)
	if blockFrames <= 0 || blockFrames > frames {
		blockFrames = frames
	}
	for offset := 0; offset < frames; {
		n := frames - offset
		if n > blockFrames {
			n = blockFrames
		}
		for ch := 0; ch < inputs; ch++ {
			start := ch*frames + offset
			r.pumpInputChannels[ch] = r.pumpInputSamples[start : start+n]
		}
		for ch := 0; ch < outputs; ch++ {
			start := ch*frames + offset
			segment := r.pumpOutputSamples[start : start+n]
			clear(segment)
			r.pumpOutputChannels[ch] = segment
		}
		r.pumpChunkEvents = splitMIDIEventsForChunk(r.pumpChunkEvents[:0], events, offset, n)
		outEvents, err := r.instance.ProcessFloatWithMIDI(n, r.pumpInputChannels, r.pumpOutputChannels, r.pumpChunkEvents)
		if err != nil {
			return err
		}
		if len(outEvents) > 0 {
			midiStream.addOutputEvents(samplePos+uint64(offset), n, outEvents)
		}
		offset += n
	}
	return nil
}
