package pwnetpluginhost

import (
	"net"
	"sync"
	"time"

	"github.com/nyarla/plugwith/network/audio"
)

const (
	// DefaultStreamReceiveQueueCapacity bounds the number of decoded audio
	// packets held for reordering per stream. The slots and sample buffers are
	// allocated before the receive/process loops start so the normal receive
	// and processing path does not allocate.
	DefaultStreamReceiveQueueCapacity = 32

	// DefaultStreamReorderDelay is how long the processing pump waits for a
	// missing block when a newer packet is already buffered. Larger values
	// absorb more reordering at the cost of initial/gap latency.
	DefaultStreamReorderDelay = 20 * time.Millisecond
)

// StreamStats is a snapshot of one audio stream's receive/process counters.
// Dropped is the total of invalid, wrong-source, stale, duplicate and queue
// overflow discards. Lost counts blocks synthesized as silence when the
// expected block did not arrive before the reorder deadline.
type StreamStats struct {
	Received      uint64
	Accepted      uint64
	Dropped       uint64
	Invalid       uint64
	SourceDropped uint64
	Stale         uint64
	Duplicate     uint64
	Reordered     uint64
	Lost          uint64
	QueueOverflow uint64
	Processed     uint64
	OutputPackets uint64
	SendErrors    uint64
	ProcessErrors uint64
	EncodeErrors  uint64
	Discontinuity uint64
	Silence       uint64

	// MIDI-specific counters. MIDIInputEvents counts events delivered to the
	// plugin, MIDIOutputEvents counts events accepted from the plugin, and
	// MIDIDroppedEvents counts individual MIDI events discarded due to stale
	// timing, invalid data, packet-size limits or output queue overflow.
	MIDIInputEvents   uint64
	MIDIOutputEvents  uint64
	MIDIDroppedEvents uint64
}

type streamPacketSlot struct {
	used       bool
	processing bool
	samplePos  uint64
	sequence   uint32
	flags      audio.Flags
	samples    []float32
}

type streamDequeueKind uint8

const (
	streamDequeueWait streamDequeueKind = iota
	streamDequeuePacket
	streamDequeueMissing
)

type streamDequeue struct {
	kind      streamDequeueKind
	slot      int
	samplePos uint64
	sequence  uint32
	flags     audio.Flags
}

// streamReceiveBuffer is a fixed-capacity, sample-position ordered receive
// buffer. Receive and processing goroutines share it through a short mutex;
// plugin processing itself never holds the lock. All storage is preallocated.
type streamReceiveBuffer struct {
	mu sync.Mutex

	capacity     int
	futureLimit  uint64
	frames       uint64
	sampleCount  int
	reorderDelay time.Duration
	slots        []streamPacketSlot

	baseSet           bool
	baseSamplePos     uint64
	baseSeq           uint32
	expectedSamplePos uint64
	expectedSeq       uint32
	anchorConfirmed   bool
	anchorDeadline    time.Time
	gapDeadline       time.Time
	startedProcessing bool

	highestSamplePos uint64
	hasHighest       bool

	lastProcessedValid     bool
	lastProcessedSamplePos uint64
	lastProcessedSeq       uint32

	expectedSource   *net.UDPAddr
	sourceConfigured bool

	stats StreamStats
}

// newStreamReceiveBufferWithOrigin creates a receive buffer anchored at the
// stream's startSamplePos and sequence 0. The continuous pump synthesizes a
// missing block at each clock tick instead of waiting for a gap deadline.
func newStreamReceiveBufferWithOrigin(capacity, frames, sampleCount int, reorderDelay time.Duration, expectedSource *net.UDPAddr, sourceConfigured bool, startSamplePos uint64) *streamReceiveBuffer {
	b := newStreamReceiveBuffer(capacity, frames, sampleCount, reorderDelay, expectedSource, sourceConfigured)
	b.setOrigin(startSamplePos)
	return b
}

func newStreamReceiveBuffer(capacity, frames, sampleCount int, reorderDelay time.Duration, expectedSource *net.UDPAddr, sourceConfigured bool) *streamReceiveBuffer {
	if capacity <= 0 {
		capacity = DefaultStreamReceiveQueueCapacity
	}
	if frames <= 0 {
		frames = 1
	}
	if sampleCount < 0 {
		sampleCount = 0
	}
	if reorderDelay <= 0 {
		reorderDelay = DefaultStreamReorderDelay
	}
	futureLimit := uint64(capacity) * 4
	if futureLimit < 1 {
		futureLimit = 1
	}
	b := &streamReceiveBuffer{
		capacity:         capacity,
		futureLimit:      futureLimit,
		frames:           uint64(frames),
		sampleCount:      sampleCount,
		reorderDelay:     reorderDelay,
		slots:            make([]streamPacketSlot, capacity),
		expectedSource:   cloneUDPAddr(expectedSource),
		sourceConfigured: sourceConfigured && expectedSource != nil,
	}
	for i := range b.slots {
		b.slots[i].samples = make([]float32, sampleCount)
	}
	return b
}

// setOrigin anchors the receive buffer at startSamplePos with sequence 0.
// It is called before the receive goroutines start.
func (b *streamReceiveBuffer) setOrigin(startSamplePos uint64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.baseSet = true
	b.baseSamplePos = startSamplePos
	b.baseSeq = 0
	b.expectedSamplePos = startSamplePos
	b.expectedSeq = 0
	b.anchorConfirmed = true
	b.anchorDeadline = time.Time{}
	b.gapDeadline = time.Time{}
	b.highestSamplePos = startSamplePos
	b.hasHighest = false
	for i := range b.slots {
		b.slots[i].used = false
		b.slots[i].processing = false
	}
}

func cloneUDPAddr(addr *net.UDPAddr) *net.UDPAddr {
	if addr == nil {
		return nil
	}
	copied := *addr
	if addr.IP != nil {
		copied.IP = append(net.IP(nil), addr.IP...)
	}
	return &copied
}

func sameUDPAddr(a, b *net.UDPAddr) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Port != b.Port {
		return false
	}
	if a.IP == nil || b.IP == nil {
		return a.IP == nil && b.IP == nil
	}
	return a.IP.Equal(b.IP)
}

func (b *streamReceiveBuffer) sourceAllowed(addr *net.UDPAddr) (allowed bool, learn bool) {
	if b.sourceConfigured {
		return sameUDPAddr(b.expectedSource, addr), false
	}
	if b.expectedSource != nil {
		return sameUDPAddr(b.expectedSource, addr), false
	}
	return true, addr != nil
}

// recordInvalid accounts for a packet rejected before decode or buffering.
func (b *streamReceiveBuffer) recordInvalid() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stats.Received++
	b.stats.Dropped++
	b.stats.Invalid++
	b.mu.Unlock()
}

// insert validates and buffers one decoded audio packet. It never blocks on
// plugin processing. The samples slice is copied into a preallocated slot.
func (b *streamReceiveBuffer) insert(samplePos uint64, sequence uint32, flags audio.Flags, samples []float32, from *net.UDPAddr, now time.Time) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	b.stats.Received++
	if len(samples) != b.sampleCount {
		b.stats.Invalid++
		b.stats.Dropped++
		return false
	}
	allowed, learnSource := b.sourceAllowed(from)
	if !allowed {
		b.stats.SourceDropped++
		b.stats.Dropped++
		return false
	}

	reorderCounted := false
	if !b.baseSet {
		b.baseSet = true
		b.baseSamplePos = samplePos
		b.baseSeq = sequence
		b.expectedSamplePos = samplePos
		b.expectedSeq = sequence
		if samplePos == 0 {
			// A stream starting at the common origin can be processed without
			// an initial reorder wait. Non-zero initial positions keep a short
			// anchor window so an earlier reordered packet can still rebase.
			b.anchorConfirmed = true
		} else {
			b.anchorDeadline = now.Add(b.reorderDelay)
		}
		b.highestSamplePos = samplePos
		b.hasHighest = true
	} else if samplePos < b.baseSamplePos && !b.startedProcessing {
		// The first packet may not be the lowest sequence when packets are
		// reordered before the stream settles. Rebase while no block has been
		// processed yet, keeping the buffered packets consistent.
		if !b.rebase(samplePos, sequence, now) {
			b.stats.Invalid++
			b.stats.Dropped++
			return false
		}
		if b.hasHighest && samplePos < b.highestSamplePos {
			b.stats.Reordered++
		}
		// Rebase already validates buffered slots and records reordering for
		// this packet; skip the generic reorder check below.
		reorderCounted = true
	} else if samplePos < b.baseSamplePos {
		b.recordStaleLocked(samplePos, sequence)
		return false
	} else {
		delta := samplePos - b.baseSamplePos
		if delta%b.frames != 0 {
			b.stats.Invalid++
			b.stats.Dropped++
			return false
		}
		wantSeq := b.baseSeq + uint32(delta/b.frames)
		if sequence != wantSeq {
			b.stats.Invalid++
			b.stats.Dropped++
			return false
		}
	}

	if samplePos < b.expectedSamplePos {
		b.recordStaleLocked(samplePos, sequence)
		return false
	}
	if b.expectedSamplePos >= b.baseSamplePos {
		delta := samplePos - b.baseSamplePos
		if delta%b.frames != 0 {
			b.stats.Invalid++
			b.stats.Dropped++
			return false
		}
		if wantSeq := b.baseSeq + uint32(delta/b.frames); sequence != wantSeq {
			b.stats.Invalid++
			b.stats.Dropped++
			return false
		}
	}

	if samplePos > b.expectedSamplePos {
		distance := (samplePos - b.expectedSamplePos) / b.frames
		if distance >= b.futureLimit {
			// Reject packets too far ahead of the processing position instead
			// of buffering or eventually synthesizing an unbounded gap.
			b.stats.QueueOverflow++
			b.stats.Dropped++
			return false
		}
	}

	for i := range b.slots {
		slot := &b.slots[i]
		if slot.used && slot.samplePos == samplePos {
			b.stats.Duplicate++
			b.stats.Dropped++
			return false
		}
	}

	if !reorderCounted && b.hasHighest && samplePos < b.highestSamplePos && samplePos >= b.baseSamplePos {
		b.stats.Reordered++
	}
	if !b.hasHighest || samplePos > b.highestSamplePos {
		b.highestSamplePos = samplePos
		b.hasHighest = true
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
			if !slot.used || slot.processing {
				continue
			}
			if oldest < 0 || slot.samplePos < b.slots[oldest].samplePos {
				oldest = i
			}
		}
		if oldest < 0 {
			b.stats.QueueOverflow++
			b.stats.Dropped++
			return false
		}
		b.slots[oldest].used = false
		b.slots[oldest].processing = false
		b.stats.QueueOverflow++
		b.stats.Dropped++
		slotIndex = oldest
	}
	slot := &b.slots[slotIndex]
	slot.used = true
	slot.processing = false
	slot.samplePos = samplePos
	slot.sequence = sequence
	slot.flags = flags
	copy(slot.samples, samples)

	if !b.anchorConfirmed && b.stats.Accepted > 0 {
		b.anchorConfirmed = true
		b.anchorDeadline = time.Time{}
	}
	if learnSource {
		b.expectedSource = cloneUDPAddr(from)
	}
	b.stats.Accepted++
	return true
}

// rebase moves the stream origin down to a lower first sample position while
// no block has been processed yet. Buffered slots must remain sequence-
// consistent with the new origin.
func (b *streamReceiveBuffer) rebase(samplePos uint64, sequence uint32, now time.Time) bool {
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used || slot.processing {
			continue
		}
		if slot.samplePos < samplePos {
			return false
		}
		delta := slot.samplePos - samplePos
		if delta%b.frames != 0 || slot.sequence != sequence+uint32(delta/b.frames) {
			return false
		}
	}
	b.baseSamplePos = samplePos
	b.baseSeq = sequence
	b.expectedSamplePos = samplePos
	b.expectedSeq = sequence
	b.anchorDeadline = now.Add(b.reorderDelay)
	return true
}

func (b *streamReceiveBuffer) recordStaleLocked(samplePos uint64, sequence uint32) {
	if b.lastProcessedValid &&
		b.lastProcessedSamplePos == samplePos &&
		b.lastProcessedSeq == sequence {
		b.stats.Duplicate++
	} else {
		b.stats.Stale++
	}
	b.stats.Dropped++
}

// next returns the next block to process, a missing block to synthesize, or a
// wait deadline. It advances the expected position for returned packets and
// synthesized gaps.
func (b *streamReceiveBuffer) next(now time.Time) (streamDequeue, time.Time, bool) {
	if b == nil {
		return streamDequeue{}, time.Time{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if !b.baseSet {
		return streamDequeue{}, time.Time{}, false
	}
	if !b.anchorConfirmed {
		if now.Before(b.anchorDeadline) {
			return streamDequeue{}, b.anchorDeadline, true
		}
		b.anchorConfirmed = true
		b.anchorDeadline = time.Time{}
	}

	expected := b.expectedSamplePos
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used || slot.processing || slot.samplePos != expected {
			continue
		}
		slot.processing = true
		b.startedProcessing = true
		b.lastProcessedValid = true
		b.lastProcessedSamplePos = slot.samplePos
		b.lastProcessedSeq = slot.sequence
		if slot.flags&audio.FlagDiscontinuity != 0 {
			b.stats.Discontinuity++
		}
		if slot.flags&audio.FlagSilence != 0 {
			b.stats.Silence++
		}
		b.expectedSamplePos = expected + b.frames
		b.expectedSeq++
		b.gapDeadline = time.Time{}
		return streamDequeue{
			kind:      streamDequeuePacket,
			slot:      i,
			samplePos: slot.samplePos,
			sequence:  slot.sequence,
			flags:     slot.flags,
		}, time.Time{}, false
	}

	hasFuture := false
	for i := range b.slots {
		slot := &b.slots[i]
		if slot.used && !slot.processing && slot.samplePos > expected {
			hasFuture = true
			break
		}
	}
	if !hasFuture {
		b.gapDeadline = time.Time{}
		return streamDequeue{}, time.Time{}, false
	}
	if b.gapDeadline.IsZero() {
		b.gapDeadline = now.Add(b.reorderDelay)
		return streamDequeue{}, b.gapDeadline, true
	}
	if now.Before(b.gapDeadline) {
		return streamDequeue{}, b.gapDeadline, true
	}

	b.startedProcessing = true
	b.lastProcessedValid = true
	b.lastProcessedSamplePos = expected
	b.lastProcessedSeq = b.expectedSeq
	flags := audio.FlagSilence | audio.FlagDiscontinuity
	b.stats.Lost++
	b.stats.Discontinuity++
	b.stats.Silence++
	b.expectedSamplePos = expected + b.frames
	b.expectedSeq++
	return streamDequeue{
		kind:      streamDequeueMissing,
		samplePos: expected,
		sequence:  b.lastProcessedSeq,
		flags:     flags,
	}, time.Time{}, false
}

// nextOrMissing returns the expected block without waiting for a reorder
// deadline. When no packet is buffered for the expected position it
// synthesizes a silent block with discontinuity/silence flags so the
// continuous pump keeps its monotonic sample position. This is used only by
// the continuous pump; next keeps the PWN-302 deadline-driven semantics used
// by buffer unit tests.
func (b *streamReceiveBuffer) nextOrMissing() streamDequeue {
	if b == nil {
		return streamDequeue{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.baseSet {
		return streamDequeue{}
	}
	expected := b.expectedSamplePos
	for i := range b.slots {
		slot := &b.slots[i]
		if !slot.used || slot.processing || slot.samplePos != expected {
			continue
		}
		slot.processing = true
		b.startedProcessing = true
		b.lastProcessedValid = true
		b.lastProcessedSamplePos = slot.samplePos
		b.lastProcessedSeq = slot.sequence
		if slot.flags&audio.FlagDiscontinuity != 0 {
			b.stats.Discontinuity++
		}
		if slot.flags&audio.FlagSilence != 0 {
			b.stats.Silence++
		}
		b.expectedSamplePos = expected + b.frames
		b.expectedSeq++
		b.gapDeadline = time.Time{}
		return streamDequeue{
			kind:      streamDequeuePacket,
			slot:      i,
			samplePos: slot.samplePos,
			sequence:  slot.sequence,
			flags:     slot.flags,
		}
	}

	b.startedProcessing = true
	b.lastProcessedValid = true
	b.lastProcessedSamplePos = expected
	b.lastProcessedSeq = b.expectedSeq
	b.stats.Lost++
	b.stats.Discontinuity++
	b.stats.Silence++
	sequence := b.expectedSeq
	b.expectedSamplePos = expected + b.frames
	b.expectedSeq++
	return streamDequeue{
		kind:      streamDequeueMissing,
		slot:      -1,
		samplePos: expected,
		sequence:  sequence,
		flags:     audio.FlagSilence | audio.FlagDiscontinuity,
	}
}

// consumeSlot copies a dequeued packet's samples into dst and releases the
// slot back to the queue.
func (b *streamReceiveBuffer) consumeSlot(index int, dst []float32) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if index < 0 || index >= len(b.slots) {
		return
	}
	slot := &b.slots[index]
	if !slot.used || !slot.processing {
		return
	}
	copy(dst, slot.samples)
	slot.used = false
	slot.processing = false
}

func (b *streamReceiveBuffer) recordProcessed() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stats.Processed++
	b.mu.Unlock()
}

func (b *streamReceiveBuffer) recordProcessError() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stats.Dropped++
	b.stats.ProcessErrors++
	b.mu.Unlock()
}

func (b *streamReceiveBuffer) recordEncodeError() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stats.Dropped++
	b.stats.EncodeErrors++
	b.mu.Unlock()
}

func (b *streamReceiveBuffer) recordOutput() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stats.OutputPackets++
	b.mu.Unlock()
}

func (b *streamReceiveBuffer) recordSendError() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.stats.SendErrors++
	b.mu.Unlock()
}

func (b *streamReceiveBuffer) statsSnapshot() StreamStats {
	if b == nil {
		return StreamStats{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

func (b *streamReceiveBuffer) destination() *net.UDPAddr {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// expectedSource is immutable after it is configured or learned, so the
	// processing path can reuse the pointer without allocating a clone.
	return b.expectedSource
}
