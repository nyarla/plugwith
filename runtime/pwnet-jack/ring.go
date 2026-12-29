package pwnetjack

import (
	"sync/atomic"
)

// The JACK process callback and the network goroutines exchange data through
// fixed-capacity single-producer/single-consumer rings. Every slot has an
// atomic lifecycle state so the producer can reclaim an unconsumed oldest
// slot when the ring overflows without blocking the JACK thread. All storage
// is allocated when the ring is constructed; push and read paths perform no
// allocations.

const (
	ringSlotFree uint32 = iota
	ringSlotWriting
	ringSlotReady
	ringSlotReading
)

const (
	defaultBridgeRingPackets = 32
	defaultBridgeMIDIEvents  = 128
	defaultBridgeMIDIBatch   = 32
)

type audioRingSlot struct {
	state  atomic.Uint32
	seq    uint64
	frames int
	data   []float32 // channel-major planar, stride slotFrames
}

type audioRing struct {
	channels   int
	slotFrames int
	slots      []audioRingSlot

	// Producer-owned state (JACK callback for input, network for output).
	nextSeq  uint64
	writeSeq atomic.Uint64

	// Consumer-owned state (network for input, JACK callback for output).
	expectSeq uint64
	cur       *audioRingSlot
	curSeq    uint64
	curOffset int

	droppedOldFrames atomic.Uint64
	droppedNewFrames atomic.Uint64
	droppedBlocks    atomic.Uint64
}

func newAudioRing(channels, slotFrames, slotCount int) *audioRing {
	if channels <= 0 || slotFrames <= 0 || slotCount <= 0 {
		return nil
	}
	r := &audioRing{
		channels:   channels,
		slotFrames: slotFrames,
		slots:      make([]audioRingSlot, slotCount),
	}
	for i := range r.slots {
		r.slots[i].data = make([]float32, channels*slotFrames)
	}
	return r
}

func (r *audioRing) acquireWriteSlot() (*audioRingSlot, bool) {
	if r == nil {
		return nil, false
	}
	slot := &r.slots[int(r.nextSeq%uint64(len(r.slots)))]
	for {
		switch slot.state.Load() {
		case ringSlotFree:
			if slot.state.CompareAndSwap(ringSlotFree, ringSlotWriting) {
				return slot, true
			}
		case ringSlotReady:
			// The oldest unconsumed block is overwritten so the newest data
			// survives an overflow.
			if slot.state.CompareAndSwap(ringSlotReady, ringSlotWriting) {
				r.droppedOldFrames.Add(uint64(slot.frames))
				r.droppedBlocks.Add(1)
				return slot, true
			}
		case ringSlotReading:
			// The consumer is currently copying this slot. Drop the incoming
			// block rather than blocking the callback or racing on the data.
			return nil, false
		default:
			return nil, false
		}
	}
}

func (r *audioRing) pushChannels(src [][]float32, frames int) {
	if r == nil || frames <= 0 || len(src) < r.channels {
		return
	}
	for ch := 0; ch < r.channels; ch++ {
		if len(src[ch]) < frames {
			r.droppedNewFrames.Add(uint64(frames))
			r.droppedBlocks.Add(1)
			return
		}
	}
	offset := 0
	for offset < frames {
		chunk := frames - offset
		if chunk > r.slotFrames {
			chunk = r.slotFrames
		}
		slot, ok := r.acquireWriteSlot()
		if !ok {
			r.droppedNewFrames.Add(uint64(frames - offset))
			r.droppedBlocks.Add(1)
			return
		}
		for ch := 0; ch < r.channels; ch++ {
			dst := slot.data[ch*r.slotFrames : ch*r.slotFrames+chunk]
			copy(dst, src[ch][offset:offset+chunk])
		}
		slot.seq = r.nextSeq
		slot.frames = chunk
		slot.state.Store(ringSlotReady)
		r.nextSeq++
		r.writeSeq.Store(r.nextSeq)
		offset += chunk
	}
}

func (r *audioRing) pushFlat(src []float32, srcStride, frames int) {
	if r == nil || frames <= 0 || srcStride < frames || len(src) < r.channels*srcStride {
		return
	}
	offset := 0
	for offset < frames {
		chunk := frames - offset
		if chunk > r.slotFrames {
			chunk = r.slotFrames
		}
		slot, ok := r.acquireWriteSlot()
		if !ok {
			r.droppedNewFrames.Add(uint64(frames - offset))
			r.droppedBlocks.Add(1)
			return
		}
		for ch := 0; ch < r.channels; ch++ {
			srcStart := ch*srcStride + offset
			dst := slot.data[ch*r.slotFrames : ch*r.slotFrames+chunk]
			copy(dst, src[srcStart:srcStart+chunk])
		}
		slot.seq = r.nextSeq
		slot.frames = chunk
		slot.state.Store(ringSlotReady)
		r.nextSeq++
		r.writeSeq.Store(r.nextSeq)
		offset += chunk
	}
}

func (r *audioRing) acquireReadSlot() bool {
	for {
		writeSeq := r.writeSeq.Load()
		var oldest uint64
		if writeSeq > uint64(len(r.slots)) {
			oldest = writeSeq - uint64(len(r.slots))
		}
		if r.expectSeq < oldest {
			// The producer overwrote these blocks and already counted them.
			r.expectSeq = oldest
		}
		if r.expectSeq >= writeSeq {
			return false
		}
		slot := &r.slots[int(r.expectSeq%uint64(len(r.slots)))]
		if !slot.state.CompareAndSwap(ringSlotReady, ringSlotReading) {
			return false
		}
		if slot.seq != r.expectSeq {
			// Handle the small publication window where the producer has
			// filled a slot for a later sequence but has not published
			// writeSeq yet. Skip only the overwritten prefix.
			slot.state.Store(ringSlotReady)
			if slot.seq > r.expectSeq {
				if slot.seq >= uint64(len(r.slots)) {
					oldest := slot.seq - uint64(len(r.slots)) + 1
					if oldest > r.expectSeq {
						r.expectSeq = oldest
						continue
					}
				}
				r.expectSeq++
				continue
			}
			// A stale sequence cannot be consumed; release and advance.
			r.expectSeq++
			continue
		}
		r.cur = slot
		r.curSeq = slot.seq
		r.curOffset = 0
		return true
	}
}

func (r *audioRing) finishReadSlot() {
	if r.cur == nil {
		return
	}
	r.curOffset = 0
	r.cur.state.Store(ringSlotFree)
	r.expectSeq = r.curSeq + 1
	r.cur = nil
}

func (r *audioRing) readChannels(dst [][]float32, frames int) int {
	if r == nil || frames <= 0 || len(dst) < r.channels {
		return 0
	}
	read := 0
	for read < frames {
		if r.cur == nil && !r.acquireReadSlot() {
			break
		}
		avail := r.cur.frames - r.curOffset
		if avail <= 0 {
			r.finishReadSlot()
			continue
		}
		n := frames - read
		if n > avail {
			n = avail
		}
		for ch := 0; ch < r.channels; ch++ {
			if len(dst[ch]) < read+n {
				n = len(dst[ch]) - read
				if n <= 0 {
					return read
				}
			}
		}
		for ch := 0; ch < r.channels; ch++ {
			srcStart := ch*r.slotFrames + r.curOffset
			copy(dst[ch][read:read+n], r.cur.data[srcStart:srcStart+n])
		}
		r.curOffset += n
		read += n
		if r.curOffset >= r.cur.frames {
			r.finishReadSlot()
		}
	}
	return read
}

// readFlat copies up to maxFrames into dst channel-major planar layout with
// channel stride dstStride, placing them at frame offset dstOffset in each
// channel. It returns the number of frames read.
func (r *audioRing) readFlat(dst []float32, dstStride, dstOffset, maxFrames int) int {
	if r == nil || maxFrames <= 0 || dstStride <= 0 || dstOffset < 0 ||
		dstOffset+maxFrames > dstStride || len(dst) < r.channels*dstStride {
		return 0
	}
	read := 0
	for read < maxFrames {
		if r.cur == nil && !r.acquireReadSlot() {
			break
		}
		avail := r.cur.frames - r.curOffset
		if avail <= 0 {
			r.finishReadSlot()
			continue
		}
		n := maxFrames - read
		if n > avail {
			n = avail
		}
		for ch := 0; ch < r.channels; ch++ {
			srcStart := ch*r.slotFrames + r.curOffset
			dstStart := ch*dstStride + dstOffset + read
			copy(dst[dstStart:dstStart+n], r.cur.data[srcStart:srcStart+n])
		}
		r.curOffset += n
		read += n
		if r.curOffset >= r.cur.frames {
			r.finishReadSlot()
		}
	}
	return read
}

func (r *audioRing) droppedFrames() (old, new uint64) {
	if r == nil {
		return 0, 0
	}
	return r.droppedOldFrames.Load(), r.droppedNewFrames.Load()
}

func (r *audioRing) droppedBlockCount() uint64 {
	if r == nil {
		return 0
	}
	return r.droppedBlocks.Load()
}

type midiRingSlot struct {
	state     atomic.Uint32
	seq       uint64
	samplePos uint64
	dataLen   int
	data      []byte
}

type midiEventRing struct {
	slots  []midiRingSlot
	maxLen int

	nextSeq  uint64
	writeSeq atomic.Uint64

	expectSeq uint64
	cur       *midiRingSlot
	curSeq    uint64

	droppedOldEvents atomic.Uint64
	droppedNewEvents atomic.Uint64
	droppedOldBytes  atomic.Uint64
}

func newMIDIEventRing(slotCount, maxData int) *midiEventRing {
	if slotCount <= 0 || maxData <= 0 {
		return nil
	}
	r := &midiEventRing{
		slots:  make([]midiRingSlot, slotCount),
		maxLen: maxData,
	}
	for i := range r.slots {
		r.slots[i].data = make([]byte, maxData)
	}
	return r
}

func (r *midiEventRing) acquireWriteSlot() (*midiRingSlot, bool) {
	slot := &r.slots[int(r.nextSeq%uint64(len(r.slots)))]
	for {
		switch slot.state.Load() {
		case ringSlotFree:
			if slot.state.CompareAndSwap(ringSlotFree, ringSlotWriting) {
				return slot, true
			}
		case ringSlotReady:
			if slot.state.CompareAndSwap(ringSlotReady, ringSlotWriting) {
				r.droppedOldEvents.Add(1)
				r.droppedOldBytes.Add(uint64(slot.dataLen))
				return slot, true
			}
		case ringSlotReading:
			return nil, false
		default:
			return nil, false
		}
	}
}

// push appends one MIDI event. It returns false when the event was too large
// or dropped because the consumer holds the next ring slot.
func (r *midiEventRing) push(samplePos uint64, data []byte) bool {
	if r == nil || len(data) == 0 || len(data) > r.maxLen {
		return false
	}
	slot, ok := r.acquireWriteSlot()
	if !ok {
		r.droppedNewEvents.Add(1)
		return false
	}
	copy(slot.data[:len(data)], data)
	slot.dataLen = len(data)
	slot.samplePos = samplePos
	slot.seq = r.nextSeq
	slot.state.Store(ringSlotReady)
	r.nextSeq++
	r.writeSeq.Store(r.nextSeq)
	return true
}

func (r *midiEventRing) next() *midiRingSlot {
	if r == nil {
		return nil
	}
	if r.cur != nil {
		return r.cur
	}
	for {
		writeSeq := r.writeSeq.Load()
		var oldest uint64
		if writeSeq > uint64(len(r.slots)) {
			oldest = writeSeq - uint64(len(r.slots))
		}
		if r.expectSeq < oldest {
			r.expectSeq = oldest
		}
		if r.expectSeq >= writeSeq {
			return nil
		}
		slot := &r.slots[int(r.expectSeq%uint64(len(r.slots)))]
		if !slot.state.CompareAndSwap(ringSlotReady, ringSlotReading) {
			return nil
		}
		if slot.seq != r.expectSeq {
			slot.state.Store(ringSlotReady)
			if slot.seq > r.expectSeq {
				if slot.seq >= uint64(len(r.slots)) {
					oldest := slot.seq - uint64(len(r.slots)) + 1
					if oldest > r.expectSeq {
						r.expectSeq = oldest
						continue
					}
				}
				r.expectSeq++
				continue
			}
			r.expectSeq++
			continue
		}
		r.cur = slot
		r.curSeq = slot.seq
		return slot
	}
}

func (r *midiEventRing) consume() {
	if r == nil || r.cur == nil {
		return
	}
	r.cur.state.Store(ringSlotFree)
	r.expectSeq = r.curSeq + 1
	r.cur = nil
}

func (r *midiEventRing) droppedEvents() (old, new uint64) {
	if r == nil {
		return 0, 0
	}
	return r.droppedOldEvents.Load(), r.droppedNewEvents.Load()
}
