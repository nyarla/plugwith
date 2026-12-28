package pwnetpluginhost

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/pluginhost"
	rpluginhost "github.com/nyarla/plugwith/runtime/pluginhost"
)

const (
	// DefaultMIDIOutputQueueCapacity bounds the number of encoded MIDI output
	// packets waiting for the non-audio sender goroutine.
	DefaultMIDIOutputQueueCapacity = 16
	// DefaultMIDIRecentPacketHistory remembers recently completed MIDI packets
	// so late duplicates can still be classified as duplicates.
	DefaultMIDIRecentPacketHistory = 16
)

// midiStats serializes statistics updates shared by the receive dispatcher,
// the processing pump and the asynchronous output sender.
type midiStats struct {
	mu sync.Mutex
	v  StreamStats
}

func (s *midiStats) update(fn func(*StreamStats)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	fn(&s.v)
	s.mu.Unlock()
}

func (s *midiStats) snapshot() StreamStats {
	if s == nil {
		return StreamStats{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.v
}

type midiPacketSlot struct {
	used      bool
	accounted bool
	started   bool
	samplePos uint64
	sequence  uint32
	frames    uint16
	rawLen    int
	raw       []byte
}

type midiPacketID struct {
	valid     bool
	samplePos uint64
	sequence  uint32
}

type midiRawEventRef struct {
	abs     uint64
	order   uint32
	slot    int
	dataPos int
	dataLen int
}

type midiPendingOutputEvent struct {
	frameOffset uint16
	dataOffset  int
	dataLen     int
}

// midiReceiveBuffer is a fixed-capacity, sample-position reorder buffer for
// MIDI packets. Packets are validated by the codec before insert; this buffer
// validates stream timing, source, duplicate/reorder state and sequence gaps.
// Raw encoded packets are copied into preallocated slots so the receive
// dispatcher never blocks on plugin processing.
type midiReceiveBuffer struct {
	mu sync.Mutex

	capacity     int
	frames       uint64
	framesPerPkt uint16
	capacityMS   int

	startSamplePos uint64
	processedPos   uint64
	originSet      bool

	slots  []midiPacketSlot
	recent []midiPacketID
	ring   int

	nextSeq    uint32
	seqInit    bool
	hasHighest bool
	highestPos uint64

	expectedSource   *net.UDPAddr
	sourceConfigured bool

	stats *midiStats
}

func newMIDIReceiveBuffer(capacity int, frames int, reorderDelay time.Duration, maxPacketSize int, expectedSource *net.UDPAddr, sourceConfigured bool, stats *midiStats) *midiReceiveBuffer {
	if capacity <= 0 {
		capacity = DefaultStreamReceiveQueueCapacity
	}
	if frames <= 0 {
		frames = 1
	}
	if maxPacketSize <= 0 {
		maxPacketSize = audio.MaxPacketSize
	}
	if reorderDelay <= 0 {
		reorderDelay = DefaultStreamReorderDelay
	}
	b := &midiReceiveBuffer{
		capacity:         capacity,
		frames:           uint64(frames),
		framesPerPkt:     uint16(frames),
		capacityMS:       maxPacketSize,
		slots:            make([]midiPacketSlot, capacity),
		recent:           make([]midiPacketID, DefaultMIDIRecentPacketHistory),
		expectedSource:   cloneUDPAddr(expectedSource),
		sourceConfigured: sourceConfigured && expectedSource != nil,
		stats:            stats,
	}
	for i := range b.slots {
		b.slots[i].raw = make([]byte, maxPacketSize)
	}
	return b
}

func (b *midiReceiveBuffer) setOrigin(startSamplePos uint64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.startSamplePos = startSamplePos
	b.processedPos = startSamplePos
	b.originSet = true
	b.nextSeq = 0
	b.seqInit = true
	b.hasHighest = false
	b.highestPos = startSamplePos
	for i := range b.slots {
		b.slots[i].used = false
		b.slots[i].accounted = false
		b.slots[i].started = false
		b.slots[i].rawLen = 0
	}
	for i := range b.recent {
		b.recent[i] = midiPacketID{}
	}
	b.ring = 0
}

func (b *midiReceiveBuffer) sourceAllowed(addr *net.UDPAddr) (allowed bool, learn bool) {
	if b.sourceConfigured {
		return sameUDPAddr(b.expectedSource, addr), false
	}
	if b.expectedSource != nil {
		return sameUDPAddr(b.expectedSource, addr), false
	}
	return true, addr != nil
}

func (b *midiReceiveBuffer) recordInvalid() {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.stats != nil {
		b.stats.update(func(v *StreamStats) {
			v.Received++
			v.Dropped++
			v.Invalid++
		})
	}
	b.mu.Unlock()
}

func (b *midiReceiveBuffer) insert(packet audio.MIDIPacket, raw []byte, from *net.UDPAddr) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	if !b.originSet || len(raw) < audio.HeaderSize || len(raw) > b.capacityMS {
		if b.stats != nil {
			b.stats.update(func(v *StreamStats) {
				v.Received++
				v.Dropped++
				v.Invalid++
			})
		}
		b.mu.Unlock()
		return false
	}
	b.stats.update(func(v *StreamStats) { v.Received++ })
	allowed, learnSource := b.sourceAllowed(from)
	if !allowed {
		b.stats.update(func(v *StreamStats) {
			v.SourceDropped++
			v.Dropped++
		})
		b.mu.Unlock()
		return false
	}
	frames := uint64(b.frames)
	if packet.Frames != b.framesPerPkt || packet.SamplePos < b.startSamplePos ||
		(packet.SamplePos-b.startSamplePos)%frames != 0 {
		b.stats.update(func(v *StreamStats) {
			v.Invalid++
			v.Dropped++
		})
		b.mu.Unlock()
		return false
	}
	// Duplicate checks come before stale checks so a retransmitted processed
	// packet is reported as a duplicate instead of an old packet.
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used || slot.samplePos != packet.SamplePos {
			continue
		}
		b.stats.update(func(v *StreamStats) {
			if slot.sequence == packet.Sequence {
				v.Duplicate++
			} else {
				v.Invalid++
			}
			v.Dropped++
		})
		b.mu.Unlock()
		return false
	}
	for i := range b.recent {
		entry := b.recent[i]
		if entry.valid && entry.samplePos == packet.SamplePos && entry.sequence == packet.Sequence {
			b.stats.update(func(v *StreamStats) {
				v.Duplicate++
				v.Dropped++
			})
			b.mu.Unlock()
			return false
		}
	}
	if packet.SamplePos+frames <= b.processedPos {
		b.stats.update(func(v *StreamStats) {
			v.Stale++
			v.Dropped++
		})
		b.mu.Unlock()
		return false
	}
	// Sequence numbers increase with sample position for packets sent by the
	// same stream, even though empty blocks are not sent. Out-of-order packets
	// remain valid as long as their sequence/samplePos ordering agrees with
	// other buffered packets.
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used {
			continue
		}
		if slot.samplePos < packet.SamplePos && !midiSeqLess(slot.sequence, packet.Sequence) {
			b.stats.update(func(v *StreamStats) {
				v.Invalid++
				v.Dropped++
			})
			b.mu.Unlock()
			return false
		}
		if slot.samplePos > packet.SamplePos && !midiSeqLess(packet.Sequence, slot.sequence) {
			b.stats.update(func(v *StreamStats) {
				v.Invalid++
				v.Dropped++
			})
			b.mu.Unlock()
			return false
		}
	}
	if b.seqInit && midiSeqLess(packet.Sequence, b.nextSeq) {
		b.stats.update(func(v *StreamStats) {
			v.Stale++
			v.Dropped++
		})
		b.mu.Unlock()
		return false
	}

	slotIndex := -1
	for i := range b.slots {
		if !b.slots[i].used {
			slotIndex = i
			break
		}
	}
	if slotIndex < 0 {
		oldest := -1
		for i := range b.slots {
			slot := &b.slots[i]
			if oldest < 0 || slot.samplePos < b.slots[oldest].samplePos {
				oldest = i
			}
		}
		b.slots[oldest].used = false
		b.slots[oldest].accounted = false
		b.slots[oldest].started = false
		b.slots[oldest].rawLen = 0
		b.stats.update(func(v *StreamStats) {
			v.QueueOverflow++
			v.Dropped++
		})
		slotIndex = oldest
	}
	if b.hasHighest && packet.SamplePos < b.highestPos {
		b.stats.update(func(v *StreamStats) { v.Reordered++ })
	}
	if !b.hasHighest || packet.SamplePos > b.highestPos {
		b.highestPos = packet.SamplePos
		b.hasHighest = true
	}
	slot := &b.slots[slotIndex]
	slot.used = true
	slot.accounted = false
	slot.started = false
	slot.samplePos = packet.SamplePos
	slot.sequence = packet.Sequence
	slot.frames = packet.Frames
	slot.rawLen = len(raw)
	copy(slot.raw[:len(raw)], raw)
	if learnSource {
		b.expectedSource = cloneUDPAddr(from)
	}
	b.stats.update(func(v *StreamStats) { v.Accepted++ })
	b.mu.Unlock()
	return true
}

func midiSeqLess(a, b uint32) bool {
	return int32(a-b) < 0
}

func (b *midiReceiveBuffer) destination() *net.UDPAddr {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.expectedSource
}

func (b *midiReceiveBuffer) rememberPacketLocked(samplePos uint64, sequence uint32) {
	if len(b.recent) == 0 {
		return
	}
	b.recent[b.ring] = midiPacketID{valid: true, samplePos: samplePos, sequence: sequence}
	b.ring = (b.ring + 1) % len(b.recent)
}

// midiOutputPacket is one preallocated slot in the MIDI output sender queue.
type midiOutputPacket struct {
	data       []byte
	eventCount int
}

type midiOutputQueue struct {
	mu      sync.Mutex
	entries []midiOutputPacket
	head    int
	count   int
	wake    chan struct{}
}

func newMIDIOutputQueue(capacity, maxPacketSize int) *midiOutputQueue {
	if capacity <= 0 {
		capacity = DefaultMIDIOutputQueueCapacity
	}
	if maxPacketSize <= 0 {
		maxPacketSize = audio.MaxPacketSize
	}
	q := &midiOutputQueue{
		entries: make([]midiOutputPacket, capacity),
		wake:    make(chan struct{}, 1),
	}
	for i := range q.entries {
		q.entries[i].data = make([]byte, 0, maxPacketSize)
	}
	return q
}

// push copies one encoded packet into the fixed ring. When full, the oldest
// queued packet is dropped and its event count is returned for statistics.
func (q *midiOutputQueue) push(data []byte, eventCount int) (droppedPackets uint64, droppedEvents uint64) {
	if q == nil {
		return 0, 0
	}
	q.mu.Lock()
	if q.count == len(q.entries) {
		oldest := &q.entries[q.head]
		droppedPackets = 1
		droppedEvents = uint64(oldest.eventCount)
		oldest.eventCount = 0
		oldest.data = oldest.data[:0]
		q.head = (q.head + 1) % len(q.entries)
		q.count--
	}
	tail := (q.head + q.count) % len(q.entries)
	entry := &q.entries[tail]
	if cap(entry.data) < len(data) {
		entry.data = make([]byte, len(data))
	} else {
		entry.data = entry.data[:len(data)]
	}
	copy(entry.data, data)
	entry.eventCount = eventCount
	q.count++
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return droppedPackets, droppedEvents
}

// popTo copies the oldest queued packet into dst and returns it. The sender
// goroutine owns dst while sending, so a concurrent push cannot overwrite it.
func (q *midiOutputQueue) popTo(dst []byte) ([]byte, int, bool) {
	if q == nil {
		return dst, 0, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.count == 0 {
		return dst, 0, false
	}
	entry := &q.entries[q.head]
	if cap(dst) < len(entry.data) {
		dst = make([]byte, len(entry.data))
	} else {
		dst = dst[:len(entry.data)]
	}
	copy(dst, entry.data)
	eventCount := entry.eventCount
	entry.eventCount = 0
	entry.data = entry.data[:0]
	q.head = (q.head + 1) % len(q.entries)
	q.count--
	return dst, eventCount, true
}

func (q *midiOutputQueue) discard() (packets uint64, events uint64) {
	if q == nil {
		return 0, 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.count > 0 {
		entry := &q.entries[q.head]
		packets++
		events += uint64(entry.eventCount)
		entry.eventCount = 0
		entry.data = entry.data[:0]
		q.head = (q.head + 1) % len(q.entries)
		q.count--
	}
	return packets, events
}

// pluginHostMIDIStream is the pluginHost's MIDI stream. It validates and
// buffers incoming MIDI packets, exposes events to the shared processing pump
// and sends encoded MIDI output packets through an asynchronous sender.
type pluginHostMIDIStream struct {
	streamID     uint64
	logger       *logging.Logger
	codec        *audio.Codec
	config       audio.Config
	conn         *net.UDPConn
	instance     *PluginInstance
	sendAddr     *net.UDPAddr
	clock        streamClock
	reorderDelay time.Duration
	sendHook     func([]byte, *net.UDPAddr) error
	onFailed     func(uint64, error)
	frameClock   *instanceFrameClock
	format       string
	canReceive   bool
	canSend      bool

	buffer *midiReceiveBuffer
	stats  *midiStats
	outQ   *midiOutputQueue

	mu         sync.Mutex
	started    bool
	closed     bool
	failed     bool
	startPos   uint64
	senderStop chan struct{}
	senderDone chan struct{}
	senderOnce sync.Once

	decodeEvents []audio.MIDIEvent

	// Pump-only scratch buffers. The shared processing pump is the only writer
	// after Start; receive and sender goroutines do not touch them.
	blockRefs     []midiRawEventRef
	blockData     []byte
	blockEvents   []rpluginhost.MIDIEvent
	dueSlots      []int
	outPendingOn  bool
	outPendingPos uint64
	outPending    []midiPendingOutputEvent
	outData       []byte
	outEncode     []audio.MIDIEvent
	outEncoded    []byte
	validateBuf   []byte
	validateOne   [1]audio.MIDIEvent
	incoming      []rpluginhost.MIDIEvent
	nextOutSeq    uint32
	senderBuf     []byte
}

type pluginHostMIDIStreamOptions struct {
	streamID     uint64
	codec        *audio.Codec
	config       audio.Config
	conn         *net.UDPConn
	instance     *PluginInstance
	logger       *logging.Logger
	sendAddr     *net.UDPAddr
	clock        streamClock
	reorderDelay time.Duration
	sendHook     func([]byte, *net.UDPAddr) error
	onFailed     func(uint64, error)
	frameClock   *instanceFrameClock
	format       string
	canReceive   bool
	canSend      bool
	// Test hooks for bounded queue behavior.
	receiveCapacity int
	outputCapacity  int
}

func newPluginHostMIDIStream(opts pluginHostMIDIStreamOptions) *pluginHostMIDIStream {
	reorderDelay := opts.reorderDelay
	if reorderDelay <= 0 {
		reorderDelay = DefaultStreamReorderDelay
	}
	maxPacket := opts.config.MaxPacketSize
	if maxPacket <= 0 {
		maxPacket = audio.MaxPacketSize
	}
	maxPayload := opts.config.MaxPayloadSize()
	if maxPayload < audio.MIDIEventHeaderSize+1 {
		maxPayload = audio.MIDIEventHeaderSize + 1
	}
	stats := &midiStats{}
	receiveCapacity := opts.receiveCapacity
	if receiveCapacity <= 0 {
		receiveCapacity = DefaultStreamReceiveQueueCapacity
	}
	outputCapacity := opts.outputCapacity
	if outputCapacity <= 0 {
		outputCapacity = DefaultMIDIOutputQueueCapacity
	}
	s := &pluginHostMIDIStream{
		streamID:     opts.streamID,
		logger:       opts.logger,
		codec:        opts.codec,
		config:       opts.config,
		conn:         opts.conn,
		instance:     opts.instance,
		sendAddr:     opts.sendAddr,
		clock:        resolveStreamClock(opts.clock),
		reorderDelay: reorderDelay,
		sendHook:     opts.sendHook,
		onFailed:     opts.onFailed,
		frameClock:   opts.frameClock,
		format:       opts.format,
		canReceive:   opts.canReceive,
		canSend:      opts.canSend,
		stats:        stats,
		outQ:         newMIDIOutputQueue(outputCapacity, maxPacket),
		buffer: newMIDIReceiveBuffer(receiveCapacity, int(opts.config.FramesPerPacket),
			reorderDelay, maxPacket, opts.sendAddr, opts.sendAddr != nil, stats),
		blockRefs:   make([]midiRawEventRef, 0, 256),
		blockData:   make([]byte, 0, maxPayload*4),
		blockEvents: make([]rpluginhost.MIDIEvent, 0, 256),
		dueSlots:    make([]int, 0, receiveCapacity),
		outPending:  make([]midiPendingOutputEvent, 0, maxPayload/5+1),
		outData:     make([]byte, 0, maxPayload),
		outEncode:   make([]audio.MIDIEvent, 0, maxPayload/5+1),
		outEncoded:  make([]byte, 0, maxPacket),
		validateBuf: make([]byte, 0, maxPacket),
		incoming:    make([]rpluginhost.MIDIEvent, 0, 64),
		senderBuf:   make([]byte, 0, maxPacket),
	}
	return s
}

func (s *pluginHostMIDIStream) ID() uint64 {
	if s == nil {
		return 0
	}
	return s.streamID
}

func (s *pluginHostMIDIStream) Media() string {
	return pluginhost.MediaMIDI
}

func (s *pluginHostMIDIStream) recordInvalid() {
	if s == nil {
		return
	}
	s.buffer.recordInvalid()
}

func (s *pluginHostMIDIStream) isActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started && !s.closed && !s.failed
}

func (s *pluginHostMIDIStream) markFailed() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.failed {
		return false
	}
	s.failed = true
	return true
}

func (s *pluginHostMIDIStream) Start(startSamplePos uint64) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("stream is closed")
	}
	if s.started {
		s.mu.Unlock()
		return errors.New("stream is already started")
	}
	s.started = true
	s.startPos = startSamplePos
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	s.senderStop = stopCh
	s.senderDone = doneCh
	s.mu.Unlock()
	s.buffer.setOrigin(startSamplePos)
	s.nextOutSeq = 0
	s.outPendingOn = false
	s.outPending = s.outPending[:0]
	s.outData = s.outData[:0]
	s.outEncode = s.outEncode[:0]
	go s.senderLoop(stopCh, doneCh)
	if s.logger != nil {
		s.logger.Debugf("stream receive loop starting: id=%d media=%s", s.streamID, pluginhost.MediaMIDI)
		s.logger.Debugf("stream process loop starting: id=%d media=%s start-sample-pos=%d frames=%d",
			s.streamID, pluginhost.MediaMIDI, startSamplePos, s.config.FramesPerPacket)
	}
	return nil
}

func (s *pluginHostMIDIStream) senderLoop(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	for {
		select {
		case <-stop:
			return
		default:
		}
		data, eventCount, ok := s.outQ.popTo(s.senderBuf[:0])
		if !ok {
			select {
			case <-stop:
				return
			case <-s.outQ.wake:
				continue
			}
		}
		s.senderBuf = data
		select {
		case <-stop:
			s.recordEventsDropped(uint64(eventCount))
			return
		default:
		}
		if err := s.sendPacket(data); err != nil {
			select {
			case <-stop:
				s.recordEventsDropped(uint64(eventCount))
				return
			default:
			}
			s.stats.update(func(v *StreamStats) { v.SendErrors++ })
			continue
		}
		s.stats.update(func(v *StreamStats) { v.OutputPackets++ })
	}
}

func (s *pluginHostMIDIStream) sendPacket(data []byte) error {
	dst := s.buffer.destination()
	if dst == nil {
		return errors.New("MIDI stream has no destination endpoint")
	}
	if s.sendHook != nil {
		return s.sendHook(data, dst)
	}
	if s.conn == nil {
		return errors.New("stream UDP socket is not available")
	}
	_, err := s.conn.WriteToUDP(data, dst)
	return err
}

func (s *pluginHostMIDIStream) recordEventsDropped(n uint64) {
	if n == 0 {
		return
	}
	s.stats.update(func(v *StreamStats) {
		v.MIDIDroppedEvents += n
		v.Dropped += n
	})
}

func (s *pluginHostMIDIStream) Close() error {
	s.mu.Lock()
	if s.closed {
		done := s.senderDone
		s.mu.Unlock()
		if done != nil {
			<-done
		}
		return nil
	}
	s.closed = true
	stop := s.senderStop
	done := s.senderDone
	s.mu.Unlock()
	if stop != nil {
		s.senderOnce.Do(func() { close(stop) })
	}
	if done != nil {
		<-done
	}
	if s.outPendingOn {
		s.recordEventsDropped(uint64(len(s.outPending)))
		s.outPendingOn = false
		s.outPending = s.outPending[:0]
		s.outData = s.outData[:0]
		s.outEncode = s.outEncode[:0]
	}
	droppedPackets, droppedEvents := s.outQ.discard()
	if droppedPackets > 0 {
		s.stats.update(func(v *StreamStats) {
			v.QueueOverflow += droppedPackets
			v.Dropped += droppedPackets
			v.MIDIDroppedEvents += droppedEvents
		})
	}
	if s.logger != nil {
		stats := s.stats.snapshot()
		s.logger.Debugf("stream receive loop stopped: id=%d media=%s processed=%d", s.streamID, pluginhost.MediaMIDI, stats.Processed)
		s.logger.Debugf("stream stats: id=%d received=%d accepted=%d dropped=%d invalid=%d source-dropped=%d stale=%d duplicate=%d reordered=%d lost=%d overflow=%d processed=%d output=%d send-errors=%d process-errors=%d encode-errors=%d discontinuity=%d silence=%d midi-in-events=%d midi-out-events=%d midi-dropped-events=%d",
			s.streamID, stats.Received, stats.Accepted, stats.Dropped, stats.Invalid, stats.SourceDropped,
			stats.Stale, stats.Duplicate, stats.Reordered, stats.Lost, stats.QueueOverflow,
			stats.Processed, stats.OutputPackets, stats.SendErrors, stats.ProcessErrors, stats.EncodeErrors,
			stats.Discontinuity, stats.Silence, stats.MIDIInputEvents, stats.MIDIOutputEvents, stats.MIDIDroppedEvents)
		if stats.SendErrors > 0 || stats.ProcessErrors > 0 || stats.EncodeErrors > 0 || stats.MIDIDroppedEvents > 0 {
			s.logger.Warnf("stream ended with errors: id=%d media=%s send-errors=%d process-errors=%d encode-errors=%d midi-dropped-events=%d",
				s.streamID, pluginhost.MediaMIDI, stats.SendErrors, stats.ProcessErrors, stats.EncodeErrors, stats.MIDIDroppedEvents)
		}
	}
	return nil
}

func (s *pluginHostMIDIStream) Stats() StreamStats {
	if s == nil {
		return StreamStats{}
	}
	return s.stats.snapshot()
}

// handlePacket validates one incoming MIDI packet on the shared receive
// dispatcher goroutine and copies it into the reorder buffer.
func (s *pluginHostMIDIStream) handlePacket(data []byte, from *net.UDPAddr) {
	if s == nil {
		return
	}
	s.mu.Lock()
	started, closed := s.started, s.closed
	s.mu.Unlock()
	if !started || closed {
		return
	}
	events := s.decodeEvents
	packet, err := s.codec.DecodeMIDIInto(events, data, s.streamID)
	if err != nil {
		s.buffer.recordInvalid()
		if s.logger != nil {
			s.logger.Warnf("dropping invalid MIDI packet: stream=%d bytes=%d: %v", s.streamID, len(data), err)
		}
		return
	}
	s.decodeEvents = packet.Events
	if !s.buffer.insert(packet, data, from) {
		if s.logger != nil && s.logger.Enabled(logging.LevelDebug) {
			s.logger.Debugf("dropped received MIDI packet: stream=%d sequence=%d samplePos=%d",
				s.streamID, packet.Sequence, packet.SamplePos)
		}
	}
}

// collectInputEvents copies all events in [blockStart, blockStart+blockFrames)
// into the stream's pump arena in absolute sample order. It also accounts for
// missing sequence gaps and stale overlapping events without blocking plugin
// processing on the receive goroutine.
func (s *pluginHostMIDIStream) collectInputEvents(blockStart, blockFrames uint64) []rpluginhost.MIDIEvent {
	if s == nil || s.buffer == nil {
		return nil
	}
	b := s.buffer
	blockEnd := blockStart + blockFrames
	s.blockEvents = s.blockEvents[:0]
	s.blockRefs = s.blockRefs[:0]

	b.mu.Lock()
	if !b.originSet {
		b.mu.Unlock()
		return nil
	}
	s.dueSlots = s.dueSlots[:0]
	for i := range b.slots {
		slot := &b.slots[i]
		if slot.used && !slot.accounted && slot.samplePos < blockEnd {
			s.dueSlots = append(s.dueSlots, i)
		}
	}
	// Sort due slots by samplePos so sequence gaps follow the timeline.
	for i := 1; i < len(s.dueSlots); i++ {
		cur := s.dueSlots[i]
		curSlot := &b.slots[cur]
		j := i - 1
		for j >= 0 {
			prev := &b.slots[s.dueSlots[j]]
			if prev.samplePos < curSlot.samplePos {
				break
			}
			s.dueSlots[j+1] = s.dueSlots[j]
			j--
		}
		s.dueSlots[j+1] = cur
	}
	for _, idx := range s.dueSlots {
		slot := &b.slots[idx]
		if slot.accounted {
			continue
		}
		if b.seqInit && midiSeqLess(slot.sequence, b.nextSeq) {
			slot.accounted = true
			continue
		}
		if b.seqInit {
			delta := slot.sequence - b.nextSeq
			if delta != 0 && delta < 1<<31 {
				b.stats.update(func(v *StreamStats) { v.Lost += uint64(delta) })
			}
		}
		b.nextSeq = slot.sequence + 1
		b.seqInit = true
		slot.accounted = true
	}

	var order uint32
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used {
			continue
		}
		slotEnd := slot.samplePos + uint64(slot.frames)
		if slot.samplePos >= blockEnd || slotEnd <= blockStart {
			continue
		}
		firstCollection := !slot.started
		slot.started = true
		raw := slot.raw[:slot.rawLen]
		pos := audio.HeaderSize
		for pos < len(raw) {
			if len(raw)-pos < audio.MIDIEventHeaderSize {
				break
			}
			offset := binary.LittleEndian.Uint16(raw[pos : pos+2])
			length := int(binary.LittleEndian.Uint16(raw[pos+2 : pos+4]))
			pos += audio.MIDIEventHeaderSize
			if length < 0 || length > len(raw)-pos {
				break
			}
			abs := slot.samplePos + uint64(offset)
			dataPos := pos
			pos += length
			if abs < blockStart {
				if firstCollection {
					b.stats.update(func(v *StreamStats) {
						v.Stale++
						v.Dropped++
						v.MIDIDroppedEvents++
					})
				}
				continue
			}
			if abs >= blockEnd {
				continue
			}
			order++
			s.blockRefs = append(s.blockRefs, midiRawEventRef{
				abs:     abs,
				order:   order,
				slot:    i,
				dataPos: dataPos,
				dataLen: length,
			})
		}
	}
	// Stable sort events by absolute sample position.
	for i := 1; i < len(s.blockRefs); i++ {
		cur := s.blockRefs[i]
		j := i - 1
		for j >= 0 {
			prev := s.blockRefs[j]
			if prev.abs < cur.abs || (prev.abs == cur.abs && prev.order <= cur.order) {
				break
			}
			s.blockRefs[j+1] = prev
			j--
		}
		s.blockRefs[j+1] = cur
	}
	total := 0
	for _, ref := range s.blockRefs {
		total += ref.dataLen
	}
	if cap(s.blockData) < total {
		s.blockData = make([]byte, 0, total)
	} else {
		s.blockData = s.blockData[:0]
	}
	if cap(s.blockEvents) < len(s.blockRefs) {
		s.blockEvents = make([]rpluginhost.MIDIEvent, 0, len(s.blockRefs))
	} else {
		s.blockEvents = s.blockEvents[:0]
	}
	for _, ref := range s.blockRefs {
		slot := &b.slots[ref.slot]
		start := len(s.blockData)
		s.blockData = append(s.blockData, slot.raw[ref.dataPos:ref.dataPos+ref.dataLen]...)
		s.blockEvents = append(s.blockEvents, rpluginhost.MIDIEvent{
			Frame: int32(ref.abs - blockStart),
			Data:  s.blockData[start:len(s.blockData)],
		})
	}
	if len(s.blockEvents) > 0 {
		b.stats.update(func(v *StreamStats) { v.MIDIInputEvents += uint64(len(s.blockEvents)) })
	}
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used {
			continue
		}
		if slot.samplePos+uint64(slot.frames) <= blockEnd {
			b.rememberPacketLocked(slot.samplePos, slot.sequence)
			slot.used = false
			slot.accounted = false
			slot.started = false
			slot.rawLen = 0
		}
	}
	if blockEnd > b.processedPos {
		b.processedPos = blockEnd
	}
	b.mu.Unlock()
	return s.blockEvents
}

// addOutputEvents maps plugin output events onto MIDI stream packet blocks.
// Blocks whose full frame range has been processed are flushed by the pump;
// a block with no output events never produces an empty packet.
func (s *pluginHostMIDIStream) addOutputEvents(baseSamplePos uint64, blockFrames int, events []rpluginhost.MIDIEvent) {
	if s == nil || len(events) == 0 || blockFrames <= 0 {
		return
	}
	s.incoming = append(s.incoming[:0], events...)
	for i := 1; i < len(s.incoming); i++ {
		cur := s.incoming[i]
		j := i - 1
		for j >= 0 && s.incoming[j].Frame > cur.Frame {
			s.incoming[j+1] = s.incoming[j]
			j--
		}
		s.incoming[j+1] = cur
	}
	for _, event := range s.incoming {
		if event.Frame < 0 || int(event.Frame) >= blockFrames {
			s.recordEventsDropped(1)
			s.stats.update(func(v *StreamStats) { v.EncodeErrors++ })
			continue
		}
		abs := baseSamplePos + uint64(event.Frame)
		s.addOutputEvent(abs, event.Data)
	}
}

func (s *pluginHostMIDIStream) addOutputEvent(abs uint64, data []byte) {
	if len(data) == 0 {
		s.recordEventsDropped(1)
		return
	}
	if abs < s.startPos {
		s.recordEventsDropped(1)
		return
	}
	frames := uint64(s.config.FramesPerPacket)
	if frames == 0 {
		frames = 1
	}
	rel := abs - s.startPos
	blockStart := s.startPos + (rel/frames)*frames
	frameOffset := uint16(rel % frames)
	if s.outPendingOn && blockStart != s.outPendingPos {
		if blockStart < s.outPendingPos {
			s.recordEventsDropped(1)
			return
		}
		s.flushPending(blockStart)
	}
	if !s.outPendingOn {
		s.outPendingOn = true
		s.outPendingPos = blockStart
		s.outPending = s.outPending[:0]
		s.outData = s.outData[:0]
	}
	// Validate one event with the same codec used for the wire packet so a
	// malformed or oversized SysEx/event is discarded without breaking the
	// pump or the audio stream.
	s.validateOne[0] = audio.MIDIEvent{FrameOffset: frameOffset, Data: data}
	if _, err := s.codec.AppendMIDI(s.validateBuf[:0], audio.MIDIPacket{
		StreamID:  s.streamID,
		Sequence:  0,
		SamplePos: blockStart,
		Frames:    uint16(frames),
		Events:    s.validateOne[:],
	}); err != nil {
		s.recordEventsDropped(1)
		s.stats.update(func(v *StreamStats) { v.EncodeErrors++ })
		return
	}
	used := len(s.outData) + len(s.outPending)*audio.MIDIEventHeaderSize
	maxPayload := s.config.MaxPayloadSize()
	if len(data) > maxPayload-used-audio.MIDIEventHeaderSize {
		s.recordEventsDropped(1)
		s.stats.update(func(v *StreamStats) { v.EncodeErrors++ })
		return
	}
	offset := len(s.outData)
	s.outData = append(s.outData, data...)
	s.outPending = append(s.outPending, midiPendingOutputEvent{
		frameOffset: frameOffset,
		dataOffset:  offset,
		dataLen:     len(data),
	})
	s.stats.update(func(v *StreamStats) { v.MIDIOutputEvents++ })
}

func (s *pluginHostMIDIStream) flushPending(processedEnd uint64) {
	if s == nil || !s.outPendingOn {
		return
	}
	frames := uint64(s.config.FramesPerPacket)
	if frames == 0 {
		frames = 1
	}
	if s.outPendingPos+frames > processedEnd {
		return
	}
	s.emitPending()
}

func (s *pluginHostMIDIStream) emitPending() {
	if !s.outPendingOn {
		return
	}
	blockStart := s.outPendingPos
	eventCount := len(s.outPending)
	if eventCount == 0 {
		s.outPendingOn = false
		s.outPending = s.outPending[:0]
		s.outData = s.outData[:0]
		return
	}
	s.outEncode = s.outEncode[:0]
	for _, event := range s.outPending {
		data := s.outData[event.dataOffset : event.dataOffset+event.dataLen]
		s.outEncode = append(s.outEncode, audio.MIDIEvent{
			FrameOffset: event.frameOffset,
			Data:        data,
		})
	}
	dst := s.buffer.destination()
	if dst != nil {
		packet := audio.MIDIPacket{
			StreamID:  s.streamID,
			Sequence:  s.nextOutSeq,
			SamplePos: blockStart,
			Frames:    s.config.FramesPerPacket,
			Events:    s.outEncode,
		}
		encoded, err := s.codec.AppendMIDI(s.outEncoded[:0], packet)
		if err != nil {
			s.stats.update(func(v *StreamStats) {
				v.EncodeErrors++
				v.MIDIDroppedEvents += uint64(eventCount)
			})
		} else {
			s.outEncoded = encoded
			s.nextOutSeq++
			droppedPackets, droppedEvents := s.outQ.push(encoded, eventCount)
			if droppedPackets > 0 {
				s.stats.update(func(v *StreamStats) {
					v.QueueOverflow += droppedPackets
					v.Dropped += droppedPackets
					v.MIDIDroppedEvents += droppedEvents
				})
			}
		}
	} else {
		s.stats.update(func(v *StreamStats) { v.MIDIDroppedEvents += uint64(eventCount) })
	}
	s.outPendingOn = false
	s.outPending = s.outPending[:0]
	s.outData = s.outData[:0]
	s.outEncode = s.outEncode[:0]
}

func (s *pluginHostMIDIStream) recordProcessed() {
	if s == nil {
		return
	}
	s.stats.update(func(v *StreamStats) { v.Processed++ })
}

func (s *pluginHostMIDIStream) recordProcessError() {
	if s == nil {
		return
	}
	s.stats.update(func(v *StreamStats) {
		v.ProcessErrors++
		v.Dropped++
	})
}

func (s *pluginHostMIDIStream) description() string {
	if s == nil {
		return ""
	}
	conversion := "unknown"
	switch s.format {
	case pluginhost.PluginFormatVST2:
		conversion = "midi+sysex"
	case pluginhost.PluginFormatVST3:
		conversion = "midi1+imidi-mapped-cc"
	case pluginhost.PluginFormatCLAP:
		conversion = "raw-midi+sysex"
	}
	return fmt.Sprintf("format=%s midi-in=%v midi-out=%v conversion=%s",
		s.format, s.canReceive, s.canSend, conversion)
}
