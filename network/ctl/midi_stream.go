package ctl

import (
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/proto"
)

const (
	// DefaultMIDIRingEvents is the default fixed input/output event-ring
	// capacity for a generic ctl MIDI stream.
	DefaultMIDIRingEvents = 64

	// DefaultMIDIReorderPackets is the default number of received MIDI
	// packets held while waiting for an earlier sequence number.
	DefaultMIDIReorderPackets = 32

	// DefaultMIDIRecentHistory remembers recent delivered packets so late
	// duplicates can still be classified as duplicates.
	DefaultMIDIRecentHistory = 16
)

var (
	// ErrMIDIStreamNotActive reports that no generic MIDI stream is active.
	ErrMIDIStreamNotActive = errors.New("ctl: no active MIDI stream")

	// ErrInvalidMIDIEvents reports malformed MIDI event input.
	ErrInvalidMIDIEvents = errors.New("ctl: invalid MIDI events")

	// ErrMIDIEventOutOfRange reports an event whose sample position is before
	// the stream start or already passed by the sender, or an offset outside
	// the configured packet block.
	ErrMIDIEventOutOfRange = errors.New("ctl: MIDI event sample position out of range")

	// ErrMIDIPacketTooLarge reports that an event or the events for one packet
	// block exceed the configured packet payload limit.
	ErrMIDIPacketTooLarge = errors.New("ctl: MIDI packet payload too large")
)

// MIDIEvent is one raw MIDI 1.0 message positioned on the stream's sample
// timeline. SamplePos is the absolute stream sample position
// (packet samplePos + event frameOffset). FrameOffset is filled on received
// events with the offset within the packet block. WriteMIDI derives the offset
// from SamplePos; a nonzero FrameOffset greater than or equal to the stream's
// framesPerPacket is rejected as out of range.
type MIDIEvent struct {
	SamplePos   uint64 `json:"samplePos"`
	FrameOffset uint16 `json:"frameOffset"`
	Data        []byte `json:"data"`
}

// MIDIStreamStats is a snapshot of ctl MIDI stream packet, event, reorder and
// ring statistics.
type MIDIStreamStats struct {
	SentPackets          uint64
	SentEvents           uint64
	SentSysExEvents      uint64
	SendErrors           uint64
	ReceivedPackets      uint64
	AcceptedPackets      uint64
	ReceivedEvents       uint64
	ReceivedSysExEvents  uint64
	DroppedPackets       uint64
	DroppedEvents        uint64
	InvalidPackets       uint64
	WrongSourcePackets   uint64
	DuplicatePackets     uint64
	StalePackets         uint64
	ReorderedPackets     uint64
	LostPackets          uint64
	QueueOverflowPackets uint64
	OutputOverflowEvents uint64
	InputOverflowEvents  uint64
	BufferedInputEvents  int
	BufferedOutputEvents int
}

type midiStreamOptions struct {
	client          *Client
	streamID        uint64
	codec           *audio.Codec
	cfg             audio.Config
	conn            *net.UDPConn
	sendAddr        *net.UDPAddr
	expectedSource  *net.UDPAddr
	startSamplePos  uint64
	reorderTimeout  time.Duration
	inputCapacity   int
	outputCapacity  int
	reorderCapacity int
	sendHook        func([]byte, *net.UDPAddr) error
}

type midiReorderSlot struct {
	used       bool
	sequence   uint32
	samplePos  uint64
	frames     uint16
	eventCount int
	rawLen     int
	raw        []byte
}

type midiPacketID struct {
	valid     bool
	sequence  uint32
	samplePos uint64
}

type midiStreamIO struct {
	client         *Client
	streamID       uint64
	codec          *audio.Codec
	cfg            audio.Config
	conn           *net.UDPConn
	sendAddr       *net.UDPAddr
	expectedSource *net.UDPAddr
	startSamplePos uint64
	frameCount     uint16
	reorderTimeout time.Duration
	sendHook       func([]byte, *net.UDPAddr) error

	stopCh   chan struct{}
	stopOnce sync.Once
	stopDone chan struct{}
	wg       sync.WaitGroup

	readBuf       []byte
	decodeEvents  []audio.MIDIEvent
	releaseEvents []audio.MIDIEvent
	validateBuf   []byte
	validateEvent [1]audio.MIDIEvent
	sendBuf       []byte
	sendData      []byte
	sendEvents    []audio.MIDIEvent

	input  *midiInputRing
	output *midiOutputRing

	mu                sync.Mutex
	closed            bool
	stats             MIDIStreamStats
	nextSendSamplePos uint64
	nextSequence      uint32

	reorder          []midiReorderSlot
	recent           []midiPacketID
	recentNext       int
	expectedSeq      uint32
	hasDelivered     bool
	deliveredEnd     uint64
	hasHighest       bool
	highestSamplePos uint64
	gapStart         time.Time
}

func newMIDIStreamIO(opts midiStreamOptions) *midiStreamIO {
	cfg := opts.cfg
	if cfg.SampleRate == 0 {
		cfg.SampleRate = audio.SampleRate
	}
	if cfg.FramesPerPacket == 0 {
		cfg.FramesPerPacket = audio.FramesPerPacket
	}
	if cfg.MaxPacketSize <= 0 {
		cfg.MaxPacketSize = audio.MaxPacketSize
	}
	maxPayload := cfg.MaxPayloadSize()
	if maxPayload < audio.MIDIEventHeaderSize+1 {
		maxPayload = audio.MIDIEventHeaderSize + 1
	}
	maxData := maxPayload - audio.MIDIEventHeaderSize
	maxEvents := maxPayload/(audio.MIDIEventHeaderSize+1) + 2
	if maxEvents < 2 {
		maxEvents = 2
	}
	reorderTimeout := opts.reorderTimeout
	if reorderTimeout <= 0 {
		reorderTimeout = DefaultStreamReorderTimeout
	}
	inputCap := opts.inputCapacity
	if inputCap <= 0 {
		inputCap = DefaultMIDIRingEvents
	}
	outputCap := opts.outputCapacity
	if outputCap <= 0 {
		outputCap = DefaultMIDIRingEvents
	}
	reorderCap := opts.reorderCapacity
	if reorderCap <= 0 {
		reorderCap = DefaultMIDIReorderPackets
	}
	e := &midiStreamIO{
		client:            opts.client,
		streamID:          opts.streamID,
		codec:             opts.codec,
		cfg:               cfg,
		conn:              opts.conn,
		sendAddr:          opts.sendAddr,
		expectedSource:    opts.expectedSource,
		startSamplePos:    opts.startSamplePos,
		frameCount:        cfg.FramesPerPacket,
		reorderTimeout:    reorderTimeout,
		sendHook:          opts.sendHook,
		stopCh:            make(chan struct{}),
		stopDone:          make(chan struct{}),
		readBuf:           make([]byte, cfg.MaxPacketSize+1),
		decodeEvents:      make([]audio.MIDIEvent, maxEvents),
		releaseEvents:     make([]audio.MIDIEvent, maxEvents),
		validateBuf:       make([]byte, 0, cfg.MaxPacketSize),
		sendBuf:           make([]byte, 0, cfg.MaxPacketSize),
		sendData:          make([]byte, 0, maxPayload),
		sendEvents:        make([]audio.MIDIEvent, 0, maxEvents),
		input:             newMIDIInputRing(inputCap, maxData),
		output:            newMIDIOutputRing(outputCap, maxData),
		nextSendSamplePos: opts.startSamplePos,
		reorder:           make([]midiReorderSlot, reorderCap),
		recent:            make([]midiPacketID, DefaultMIDIRecentHistory),
		deliveredEnd:      opts.startSamplePos,
	}
	for i := range e.decodeEvents {
		e.decodeEvents[i].Data = make([]byte, 0, 16)
		e.releaseEvents[i].Data = make([]byte, 0, 16)
	}
	for i := range e.reorder {
		e.reorder[i].raw = make([]byte, cfg.MaxPacketSize)
	}
	return e
}

func (e *midiStreamIO) start() {
	if e == nil {
		return
	}
	e.wg.Add(2)
	go e.runSender()
	go e.runGapFlusher()
	go func() {
		e.wg.Wait()
		close(e.stopDone)
	}()
}

func (e *midiStreamIO) stop() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.stopOnce.Do(func() { close(e.stopCh) })
	<-e.stopDone
}

func (e *midiStreamIO) failFromIO() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.closed = true
	e.mu.Unlock()
	e.stopOnce.Do(func() { close(e.stopCh) })
}

func (e *midiStreamIO) blockStartFor(samplePos uint64) uint64 {
	frames := uint64(e.frameCount)
	if frames == 0 || samplePos < e.startSamplePos {
		return e.startSamplePos
	}
	return e.startSamplePos + ((samplePos-e.startSamplePos)/frames)*frames
}

func (e *midiStreamIO) runSender() {
	defer e.wg.Done()
	frames := int(e.frameCount)
	interval := time.Duration(frames) * time.Second / time.Duration(e.cfg.SampleRate)
	if interval <= 0 {
		interval = time.Millisecond
	}
	next := time.Now().Add(interval)
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		wait := time.Until(next)
		if wait > 0 {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(wait)
			select {
			case <-e.stopCh:
				return
			case <-timer.C:
			}
		}
		select {
		case <-e.stopCh:
			return
		default:
		}
		e.sendNextBlock()
		next = next.Add(interval)
		if now := time.Now(); next.Before(now) {
			next = now.Add(interval)
		}
	}
}

func (e *midiStreamIO) runGapFlusher() {
	defer e.wg.Done()
	interval := e.reorderTimeout / 2
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case now := <-ticker.C:
			e.flushReceiveGaps(now)
		}
	}
}

func (e *midiStreamIO) flushReceiveGaps(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.deliverReadyLocked(now)
}

// writeMIDI validates and queues events in sample-position order. It is
// non-blocking and preallocates all ring storage for the stream lifetime.
func (e *midiStreamIO) writeMIDI(events []MIDIEvent) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, ErrStreamClosed
	}
	if len(events) == 0 {
		return 0, nil
	}
	frames := uint64(e.frameCount)
	maxPayload := e.cfg.MaxPayloadSize()
	if maxPayload < audio.MIDIEventHeaderSize+1 {
		return 0, ErrMIDIPacketTooLarge
	}
	for i := range events {
		ev := &events[i]
		if len(ev.Data) == 0 {
			return 0, fmt.Errorf("%w: event %d data is empty", ErrInvalidMIDIEvents, i)
		}
		if ev.SamplePos < e.startSamplePos || ev.SamplePos < e.nextSendSamplePos {
			return 0, fmt.Errorf("%w: event %d samplePos %d is before start %d or next send %d",
				ErrMIDIEventOutOfRange, i, ev.SamplePos, e.startSamplePos, e.nextSendSamplePos)
		}
		if ev.FrameOffset >= e.frameCount {
			return 0, fmt.Errorf("%w: event %d frameOffset %d is not less than frames %d",
				ErrMIDIEventOutOfRange, i, ev.FrameOffset, e.frameCount)
		}
		blockStart := e.blockStartFor(ev.SamplePos)
		offset := ev.SamplePos - blockStart
		if offset >= frames {
			return 0, fmt.Errorf("%w: event %d frameOffset %d is not less than frames %d",
				ErrMIDIEventOutOfRange, i, offset, frames)
		}
		if audio.MIDIEventHeaderSize+len(ev.Data) > maxPayload {
			return 0, fmt.Errorf("%w: event %d data length %d exceeds packet payload limit %d",
				ErrMIDIPacketTooLarge, i, len(ev.Data), maxPayload)
		}
		e.validateEvent[0] = audio.MIDIEvent{FrameOffset: uint16(offset), Data: ev.Data}
		if _, err := e.codec.AppendMIDI(e.validateBuf[:0], audio.MIDIPacket{
			StreamID:  e.streamID,
			Sequence:  0,
			SamplePos: blockStart,
			Frames:    e.frameCount,
			Events:    e.validateEvent[:],
		}); err != nil {
			return 0, fmt.Errorf("%w: event %d: %v", ErrInvalidMIDIEvents, i, err)
		}
	}
	// Reject a batch that would make any packet block exceed the payload
	// limit. Empty blocks are not sent, so one block maps to one packet.
	for i := range events {
		blockStart := e.blockStartFor(events[i].SamplePos)
		total := audio.MIDIEventHeaderSize + len(events[i].Data)
		for j := 0; j < e.input.buffered(); j++ {
			slot := e.input.slot(j)
			if e.blockStartFor(slot.samplePos) == blockStart {
				total += audio.MIDIEventHeaderSize + slot.dataLen
			}
		}
		for j := range events {
			if j == i {
				continue
			}
			if e.blockStartFor(events[j].SamplePos) == blockStart {
				total += audio.MIDIEventHeaderSize + len(events[j].Data)
			}
		}
		if total > maxPayload {
			return 0, fmt.Errorf("%w: block %d payload %d exceeds limit %d",
				ErrMIDIPacketTooLarge, blockStart, total, maxPayload)
		}
	}
	accepted := 0
	for i := range events {
		ev := &events[i]
		blockStart := e.blockStartFor(ev.SamplePos)
		offset := ev.SamplePos - blockStart
		if !e.input.insertSorted(ev.SamplePos, uint16(offset), ev.Data) {
			break
		}
		accepted++
	}
	if accepted < len(events) {
		e.stats.InputOverflowEvents += uint64(len(events) - accepted)
	}
	return accepted, nil
}

func (e *midiStreamIO) sendNextBlock() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	blockStart := e.nextSendSamplePos
	blockEnd := blockStart + uint64(e.frameCount)
	e.nextSendSamplePos = blockEnd
	n := e.input.prefixBefore(blockEnd)
	if n == 0 {
		e.mu.Unlock()
		return
	}
	maxPayload := e.cfg.MaxPayloadSize()
	total := 0
	for i := 0; i < n; i++ {
		slot := e.input.slot(i)
		total += audio.MIDIEventHeaderSize + slot.dataLen
	}
	if total > maxPayload {
		e.input.removePrefix(n)
		e.stats.SendErrors++
		e.stats.DroppedEvents += uint64(n)
		e.mu.Unlock()
		return
	}
	e.sendData = e.sendData[:0]
	e.sendEvents = e.sendEvents[:0]
	sentCount := 0
	sysexCount := 0
	for i := 0; i < n; i++ {
		slot := e.input.slot(i)
		if slot.samplePos < blockStart || slot.samplePos >= blockEnd {
			continue
		}
		offset := slot.samplePos - blockStart
		if offset >= uint64(e.frameCount) {
			continue
		}
		start := len(e.sendData)
		e.sendData = append(e.sendData, slot.data[:slot.dataLen]...)
		e.sendEvents = append(e.sendEvents, audio.MIDIEvent{
			FrameOffset: uint16(offset),
			Data:        e.sendData[start:len(e.sendData)],
		})
		sentCount++
		if slot.dataLen > 0 && slot.data[0] == 0xF0 {
			sysexCount++
		}
	}
	e.input.removePrefix(n)
	if sentCount == 0 {
		e.mu.Unlock()
		return
	}
	seq := e.nextSequence
	e.nextSequence++
	packet := audio.MIDIPacket{
		StreamID:  e.streamID,
		Sequence:  seq,
		SamplePos: blockStart,
		Frames:    e.frameCount,
		Events:    e.sendEvents[:sentCount],
	}
	e.mu.Unlock()

	encoded, err := e.codec.AppendMIDI(e.sendBuf[:0], packet)
	if err != nil {
		e.mu.Lock()
		if !e.closed {
			e.stats.SendErrors++
			e.stats.DroppedEvents += uint64(sentCount)
		}
		e.mu.Unlock()
		return
	}
	e.sendBuf = encoded
	select {
	case <-e.stopCh:
		return
	default:
	}
	var sendErr error
	if e.sendHook != nil {
		sendErr = e.sendHook(encoded, e.sendAddr)
	} else if e.conn != nil && e.sendAddr != nil {
		_, sendErr = e.conn.WriteToUDP(encoded, e.sendAddr)
	} else {
		sendErr = errors.New("midi send endpoint is unavailable")
	}
	if sendErr != nil {
		e.mu.Lock()
		if !e.closed {
			e.stats.SendErrors++
		}
		e.mu.Unlock()
		return
	}
	e.mu.Lock()
	if !e.closed {
		e.stats.SentPackets++
		e.stats.SentEvents += uint64(sentCount)
		e.stats.SentSysExEvents += uint64(sysexCount)
	}
	e.mu.Unlock()
}

func (e *midiStreamIO) recordRejected(kind string) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.stats.ReceivedPackets++
	switch kind {
	case "source":
		e.stats.WrongSourcePackets++
	default:
		e.stats.InvalidPackets++
	}
	e.stats.DroppedPackets++
	e.mu.Unlock()
}

// handleUDPPacket validates and enqueues one raw MIDI packet for this stream.
// It is called by the client's shared UDP receiver goroutine.
func (e *midiStreamIO) handleUDPPacket(data []byte, from *net.UDPAddr) {
	if e == nil {
		return
	}
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return
	}
	if !udpAddrMatches(e.expectedSource, from) {
		e.recordRejected("source")
		return
	}
	if len(data) > len(e.readBuf) {
		e.recordRejected("invalid")
		return
	}
	copy(e.readBuf, data)
	packet, err := e.codec.DecodeMIDIInto(e.decodeEvents, e.readBuf[:len(data)], e.streamID)
	if err != nil {
		e.recordRejected("invalid")
		return
	}
	e.processIncoming(packet, e.readBuf[:len(data)], time.Now())
}

func (e *midiStreamIO) rememberRecentLocked(samplePos uint64, sequence uint32) {
	if len(e.recent) == 0 {
		return
	}
	e.recent[e.recentNext] = midiPacketID{valid: true, samplePos: samplePos, sequence: sequence}
	e.recentNext = (e.recentNext + 1) % len(e.recent)
}

func midiSeqLess(a, b uint32) bool {
	return int32(a-b) < 0
}

func (e *midiStreamIO) findSlotBySeqLocked(seq uint32) int {
	for i := range e.reorder {
		if e.reorder[i].used && e.reorder[i].sequence == seq {
			return i
		}
	}
	return -1
}

func (e *midiStreamIO) deliverReadyLocked(now time.Time) {
	for {
		idx := e.findSlotBySeqLocked(e.expectedSeq)
		if idx >= 0 {
			slot := &e.reorder[idx]
			decoded, err := e.codec.DecodeMIDIInto(e.releaseEvents, slot.raw[:slot.rawLen], e.streamID)
			if err != nil {
				e.stats.InvalidPackets++
				e.stats.DroppedPackets++
				e.stats.DroppedEvents += uint64(slot.eventCount)
				slot.used = false
				slot.rawLen = 0
				slot.eventCount = 0
				continue
			}
			// Stable-sort events by frame offset so ReadMIDI observes the
			// stream timeline order even if a wire packet was unordered.
			for i := 1; i < len(decoded.Events); i++ {
				for j := i; j > 0 && decoded.Events[j].FrameOffset < decoded.Events[j-1].FrameOffset; j-- {
					decoded.Events[j], decoded.Events[j-1] = decoded.Events[j-1], decoded.Events[j]
				}
			}
			for _, event := range decoded.Events {
				abs := decoded.SamplePos + uint64(event.FrameOffset)
				dropped := e.output.pushOverwrite(abs, event.FrameOffset, event.Data)
				if dropped > 0 {
					e.stats.OutputOverflowEvents += uint64(dropped)
					e.stats.DroppedEvents += uint64(dropped)
				}
			}
			e.rememberRecentLocked(slot.samplePos, slot.sequence)
			end := slot.samplePos + uint64(e.frameCount)
			if !e.hasDelivered || end > e.deliveredEnd {
				e.deliveredEnd = end
			}
			e.hasDelivered = true
			e.expectedSeq = slot.sequence + 1
			slot.used = false
			slot.rawLen = 0
			slot.eventCount = 0
			e.gapStart = time.Time{}
			continue
		}
		// Find the earliest buffered future sequence.
		minIdx := -1
		for i := range e.reorder {
			slot := &e.reorder[i]
			if !slot.used {
				continue
			}
			if minIdx < 0 || midiSeqLess(slot.sequence, e.reorder[minIdx].sequence) {
				minIdx = i
			}
		}
		if minIdx < 0 {
			e.gapStart = time.Time{}
			return
		}
		if e.gapStart.IsZero() {
			e.gapStart = now
			return
		}
		if now.Sub(e.gapStart) < e.reorderTimeout {
			return
		}
		nextSeq := e.reorder[minIdx].sequence
		missed := uint32(nextSeq - e.expectedSeq)
		if missed > 0 {
			e.stats.LostPackets += uint64(missed)
		}
		e.expectedSeq = nextSeq
		e.gapStart = time.Time{}
	}
}

func (e *midiStreamIO) processIncoming(packet audio.MIDIPacket, raw []byte, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stats.ReceivedPackets++
	if e.closed {
		return
	}
	frames := uint64(e.frameCount)
	if packet.Frames != e.frameCount ||
		packet.SamplePos < e.startSamplePos ||
		(packet.SamplePos-e.startSamplePos)%frames != 0 ||
		len(raw) < audio.HeaderSize || len(raw) > e.cfg.MaxPacketSize {
		e.stats.InvalidPackets++
		e.stats.DroppedPackets++
		return
	}
	for i := range e.reorder {
		slot := &e.reorder[i]
		if !slot.used {
			continue
		}
		if slot.samplePos == packet.SamplePos || slot.sequence == packet.Sequence {
			if slot.samplePos == packet.SamplePos && slot.sequence == packet.Sequence {
				e.stats.DuplicatePackets++
			} else {
				e.stats.InvalidPackets++
			}
			e.stats.DroppedPackets++
			return
		}
		if slot.samplePos < packet.SamplePos && !midiSeqLess(slot.sequence, packet.Sequence) {
			e.stats.InvalidPackets++
			e.stats.DroppedPackets++
			return
		}
		if slot.samplePos > packet.SamplePos && !midiSeqLess(packet.Sequence, slot.sequence) {
			e.stats.InvalidPackets++
			e.stats.DroppedPackets++
			return
		}
	}
	for i := range e.recent {
		entry := e.recent[i]
		if !entry.valid {
			continue
		}
		if entry.samplePos == packet.SamplePos && entry.sequence == packet.Sequence {
			e.stats.DuplicatePackets++
			e.stats.DroppedPackets++
			return
		}
		if entry.samplePos == packet.SamplePos || entry.sequence == packet.Sequence {
			e.stats.InvalidPackets++
			e.stats.DroppedPackets++
			return
		}
	}
	if midiSeqLess(packet.Sequence, e.expectedSeq) ||
		(e.hasDelivered && packet.SamplePos < e.deliveredEnd) {
		e.stats.StalePackets++
		e.stats.DroppedPackets++
		return
	}
	if e.hasHighest && packet.SamplePos < e.highestSamplePos {
		e.stats.ReorderedPackets++
	}
	if !e.hasHighest || packet.SamplePos > e.highestSamplePos {
		e.highestSamplePos = packet.SamplePos
		e.hasHighest = true
	}
	slotIdx := -1
	for i := range e.reorder {
		if !e.reorder[i].used {
			slotIdx = i
			break
		}
	}
	if slotIdx < 0 {
		oldest := -1
		for i := range e.reorder {
			slot := &e.reorder[i]
			if oldest < 0 || slot.samplePos < e.reorder[oldest].samplePos {
				oldest = i
			}
		}
		if oldest < 0 {
			e.stats.InvalidPackets++
			e.stats.DroppedPackets++
			return
		}
		old := &e.reorder[oldest]
		e.stats.QueueOverflowPackets++
		e.stats.DroppedEvents += uint64(old.eventCount)
		old.used = false
		old.rawLen = 0
		old.eventCount = 0
		slotIdx = oldest
	}
	slot := &e.reorder[slotIdx]
	if len(raw) > len(slot.raw) {
		e.stats.InvalidPackets++
		e.stats.DroppedPackets++
		return
	}
	slot.used = true
	slot.sequence = packet.Sequence
	slot.samplePos = packet.SamplePos
	slot.frames = packet.Frames
	slot.eventCount = len(packet.Events)
	slot.rawLen = len(raw)
	copy(slot.raw[:len(raw)], raw)
	e.stats.AcceptedPackets++
	e.stats.ReceivedEvents += uint64(len(packet.Events))
	for i := range packet.Events {
		if len(packet.Events[i].Data) > 0 && packet.Events[i].Data[0] == 0xF0 {
			e.stats.ReceivedSysExEvents++
		}
	}
	if packet.Sequence != e.expectedSeq && e.gapStart.IsZero() {
		e.gapStart = now
	}
	e.deliverReadyLocked(now)
}

func (e *midiStreamIO) statsSnapshot() MIDIStreamStats {
	if e == nil {
		return MIDIStreamStats{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	stats := e.stats
	if e.input != nil {
		stats.BufferedInputEvents = e.input.buffered()
	}
	if e.output != nil {
		stats.BufferedOutputEvents = e.output.buffered()
	}
	return stats
}

func midiCodecConfig(base audio.Config, sampleRate uint32, framesPerPacket uint16) audio.Config {
	cfg := audio.DefaultMIDIConfig()
	cfg.SampleRate = sampleRate
	cfg.FramesPerPacket = framesPerPacket
	if base.MaxPacketSize > 0 {
		cfg.MaxPacketSize = base.MaxPacketSize
	}
	if base.Version != 0 {
		cfg.Version = base.Version
	}
	if base.Magic != "" {
		cfg.Magic = base.Magic
	}
	return cfg
}

func (c *Client) resolveMIDIStreamConfig(out StreamConfig) (StreamConfig, *proto.Error) {
	if out.AudioIn != 0 || out.AudioOut != 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"MIDI stream requires zero audio channels")
	}
	if out.FramesPerPacket == 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream framesPerPacket must be positive")
	}
	if out.SampleRate == 0 {
		out.SampleRate = c.cfg.Audio.SampleRate
	}
	if out.SampleRate != c.cfg.Audio.SampleRate {
		return StreamConfig{}, protoError(proto.ErrorCodeSampleRateMismatch,
			"stream sample rate %d does not match configured %d",
			out.SampleRate, c.cfg.Audio.SampleRate)
	}
	if out.InputRingFrames != 0 || out.OutputRingFrames != 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"MIDI stream must use MIDI event ring capacities, not audio frame capacities")
	}
	if perr := validateStreamEndpoint(out.SendEndpoint, "stream.sendEndpoint"); perr != nil {
		return StreamConfig{}, perr
	}
	if perr := validateStreamEndpoint(out.ReceiveEndpoint, "stream.receiveEndpoint"); perr != nil {
		return StreamConfig{}, perr
	}
	codecCfg := midiCodecConfig(c.audioConfig, out.SampleRate, out.FramesPerPacket)
	if codecCfg.MaxPayloadSize() < audio.MIDIEventHeaderSize+1 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream MIDI max packet size is too small")
	}
	if err := codecCfg.Validate(); err != nil {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage, "stream MIDI configuration: %v", err)
	}
	if out.MIDIInputEvents == 0 {
		out.MIDIInputEvents = DefaultMIDIRingEvents
	} else if out.MIDIInputEvents < 1 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream midiInputEvents must be positive")
	}
	if out.MIDIOutputEvents == 0 {
		out.MIDIOutputEvents = DefaultMIDIRingEvents
	} else if out.MIDIOutputEvents < 1 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream midiOutputEvents must be positive")
	}
	if out.MIDIReorderPackets == 0 {
		out.MIDIReorderPackets = DefaultMIDIReorderPackets
	} else if out.MIDIReorderPackets < 1 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream midiReorderPackets must be positive")
	}
	if out.ReorderTimeout < 0 {
		return StreamConfig{}, protoError(proto.ErrorCodeInvalidMessage,
			"stream reorderTimeout must not be negative")
	}
	if out.ReorderTimeout == 0 {
		out.ReorderTimeout = DefaultStreamReorderTimeout
	}
	return out, nil
}

func (c *Client) startMIDIStreamIO(streamID uint64, cfg StreamConfig) *proto.Error {
	cfg = cloneStreamConfig(cfg)
	sendAddr, receiveAddr, perr := c.resolveMIDIStreamEndpoints(cfg)
	if perr != nil {
		return perr
	}
	c.mu.Lock()
	if c.midiIO != nil {
		c.mu.Unlock()
		return protoError(proto.ErrorCodeConnectionConflict, "control client already has an active MIDI stream")
	}
	conn := c.udpConn
	base := c.audioConfig
	c.mu.Unlock()
	if conn == nil {
		return protoError(proto.ErrorCodeUDPUnreachable, "control client UDP socket is not available")
	}
	codecCfg := midiCodecConfig(base, cfg.SampleRate, cfg.FramesPerPacket)
	codec, err := audio.NewCodec(codecCfg)
	if err != nil {
		return protoError(proto.ErrorCodeInvalidMessage, "stream MIDI codec: %v", err)
	}
	engine := newMIDIStreamIO(midiStreamOptions{
		client:          c,
		streamID:        streamID,
		codec:           codec,
		cfg:             codecCfg,
		conn:            conn,
		sendAddr:        sendAddr,
		expectedSource:  receiveAddr,
		startSamplePos:  cfg.StartSamplePos,
		reorderTimeout:  cfg.ReorderTimeout,
		inputCapacity:   cfg.MIDIInputEvents,
		outputCapacity:  cfg.MIDIOutputEvents,
		reorderCapacity: cfg.MIDIReorderPackets,
	})
	c.mu.Lock()
	if c.midiIO != nil {
		c.mu.Unlock()
		return protoError(proto.ErrorCodeConnectionConflict, "control client already has an active MIDI stream")
	}
	c.midiIO = engine
	c.hasClosedMIDI = false
	c.lastMIDIStats = MIDIStreamStats{}
	c.mu.Unlock()
	engine.start()
	if perr := c.registerUDPHandler(streamID, proto.MediaMIDI, engine.handleUDPPacket, engine.failFromIO); perr != nil {
		c.mu.Lock()
		if c.midiIO == engine {
			c.midiIO = nil
		}
		c.mu.Unlock()
		engine.stop()
		return perr
	}
	return nil
}

// MIDISendSamplePos returns the sample position of the next MIDI packet block
// the stream sender will advance to, or false when no generic MIDI stream is
// active. The JACK bridge uses it to align its own frame timeline with the
// stream timeline at startup.
func (c *Client) MIDISendSamplePos() (uint64, bool) {
	if c == nil {
		return 0, false
	}
	c.mu.Lock()
	e := c.midiIO
	c.mu.Unlock()
	if e == nil {
		return 0, false
	}
	e.mu.Lock()
	pos := e.nextSendSamplePos
	e.mu.Unlock()
	return pos, true
}

func (c *Client) resolveMIDIStreamEndpoints(cfg StreamConfig) (sendAddr, receiveAddr *net.UDPAddr, perr *proto.Error) {
	c.mu.Lock()
	conn := c.udpConn
	var instanceEndpoint *proto.UDPEndpoint
	if c.instance != nil {
		instanceEndpoint = cloneEndpoint(c.instance.UDPEndpoint)
	}
	c.mu.Unlock()
	if conn == nil {
		return nil, nil, protoError(proto.ErrorCodeUDPUnreachable,
			"control client UDP socket is not available")
	}
	sendEndpoint := cloneEndpoint(cfg.SendEndpoint)
	if sendEndpoint == nil {
		sendEndpoint = cloneEndpoint(instanceEndpoint)
	}
	receiveEndpoint := cloneEndpoint(cfg.ReceiveEndpoint)
	if receiveEndpoint == nil {
		if cfg.SendEndpoint != nil {
			receiveEndpoint = cloneEndpoint(cfg.SendEndpoint)
		} else {
			receiveEndpoint = cloneEndpoint(instanceEndpoint)
		}
	}
	if sendEndpoint == nil {
		return nil, nil, protoError(proto.ErrorCodeUDPUnreachable, "stream send endpoint is missing")
	}
	if receiveEndpoint == nil {
		return nil, nil, protoError(proto.ErrorCodeUDPUnreachable, "stream receive endpoint is missing")
	}
	sendAddr, err := resolveRemoteEndpoint(sendEndpoint)
	if err != nil {
		return nil, nil, protoError(proto.ErrorCodeUDPUnreachable, "%v", err)
	}
	receiveAddr, err = resolveRemoteEndpoint(receiveEndpoint)
	if err != nil {
		return nil, nil, protoError(proto.ErrorCodeUDPUnreachable, "%v", err)
	}
	return sendAddr, receiveAddr, nil
}

func (c *Client) currentMIDIIO() (*midiStreamIO, error) {
	if c == nil {
		return nil, ErrMIDIStreamNotActive
	}
	c.mu.Lock()
	e := c.midiIO
	closed := c.hasClosedMIDI
	c.mu.Unlock()
	if e != nil {
		return e, nil
	}
	if closed {
		return nil, ErrStreamClosed
	}
	return nil, ErrMIDIStreamNotActive
}

// WriteMIDI queues raw MIDI 1.0 events for the active MIDI stream without
// blocking. Events may be passed in any order; SamplePos is the absolute
// stream sample position and must not be before the stream start or the next
// unsent packet block. Events are stable-sorted by SamplePos and grouped into
// framesPerPacket blocks. It returns the number of events accepted (possibly
// fewer than len(events) when the input ring is full). Invalid MIDI data,
// out-of-range sample positions, and events whose block exceeds the packet
// payload limit return an error without modifying the ring.
func (c *Client) WriteMIDI(events []MIDIEvent) (int, error) {
	e, err := c.currentMIDIIO()
	if err != nil {
		return 0, err
	}
	return e.writeMIDI(events)
}

// ReadMIDI reads up to len(dst) received MIDI events in sample-position order
// without blocking and advances the output ring. dst entries whose Data slice
// has enough capacity are reused; smaller Data slices are allocated for the
// returned event. Missing events are not synthesized. If the stream is stopped
// or disconnected it returns 0 and ErrStreamClosed.
func (c *Client) ReadMIDI(dst []MIDIEvent) (int, error) {
	e, err := c.currentMIDIIO()
	if err != nil {
		return 0, err
	}
	if len(dst) == 0 {
		return 0, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0, ErrStreamClosed
	}
	return e.output.readInto(dst), nil
}

// MIDIStreamStats returns a snapshot of the active generic MIDI stream
// statistics, or the final snapshot after the stream stopped. It returns zero
// statistics when no generic MIDI stream has started.
func (c *Client) MIDIStreamStats() MIDIStreamStats {
	if c == nil {
		return MIDIStreamStats{}
	}
	c.mu.Lock()
	e := c.midiIO
	closed := c.hasClosedMIDI
	last := c.lastMIDIStats
	c.mu.Unlock()
	if e != nil {
		return e.statsSnapshot()
	}
	if closed {
		return last
	}
	return MIDIStreamStats{}
}

func (c *Client) stopMIDIStream() {
	if c == nil {
		return
	}
	c.mu.Lock()
	engine := c.midiIO
	c.midiIO = nil
	if engine != nil {
		delete(c.udpHandlers, engine.streamID)
	}
	c.mu.Unlock()
	if engine == nil {
		return
	}
	engine.stop()
	stats := engine.statsSnapshot()
	c.mu.Lock()
	c.lastMIDIStats = stats
	c.hasClosedMIDI = true
	c.mu.Unlock()
}
