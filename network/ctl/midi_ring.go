package ctl

// midiInputSlot stores one outbound MIDI event in stream sample-position
// order. data has a fixed capacity sized for one packet's maximum event data.
type midiInputSlot struct {
	samplePos   uint64
	frameOffset uint16
	dataLen     int
	data        []byte
}

// midiInputRing is a fixed-capacity sorted event ring used by the MIDI sender.
// Events are kept stable-sorted by absolute sample position so multiple events
// for one packet are encoded in stream order without allocating. The ring is
// not safe for concurrent use; the MIDI stream engine protects it with its
// mutex.
type midiInputRing struct {
	capacity int
	slots    []midiInputSlot
	count    int
}

func newMIDIInputRing(capacity, maxData int) *midiInputRing {
	if capacity < 0 {
		capacity = 0
	}
	if maxData < 0 {
		maxData = 0
	}
	r := &midiInputRing{
		capacity: capacity,
		slots:    make([]midiInputSlot, capacity),
	}
	for i := range r.slots {
		r.slots[i].data = make([]byte, maxData)
	}
	return r
}

func (r *midiInputRing) buffered() int {
	if r == nil {
		return 0
	}
	return r.count
}

// insertSorted inserts an event at the stable position for samplePos. It
// returns false when the ring is full.
func (r *midiInputRing) insertSorted(samplePos uint64, frameOffset uint16, data []byte) bool {
	if r == nil || r.capacity == 0 || len(data) > cap(r.slots[0].data) {
		return false
	}
	if r.count >= r.capacity {
		return false
	}
	idx := r.count
	for i := 0; i < r.count; i++ {
		if r.slots[i].samplePos > samplePos {
			idx = i
			break
		}
	}
	// Each slot owns a fixed data backing array, so shift metadata and copy
	// data bytes into the destination slot's backing rather than moving slice
	// headers between slots.
	for i := r.count; i > idx; i-- {
		src := &r.slots[i-1]
		dst := &r.slots[i]
		dst.samplePos = src.samplePos
		dst.frameOffset = src.frameOffset
		dst.dataLen = src.dataLen
		copy(dst.data[:src.dataLen], src.data[:src.dataLen])
	}
	slot := &r.slots[idx]
	slot.samplePos = samplePos
	slot.frameOffset = frameOffset
	slot.dataLen = len(data)
	copy(slot.data[:len(data)], data)
	r.count++
	return true
}

// prefixBefore returns how many leading events have SamplePos below limit.
func (r *midiInputRing) prefixBefore(limit uint64) int {
	if r == nil {
		return 0
	}
	n := 0
	for n < r.count && r.slots[n].samplePos < limit {
		n++
	}
	return n
}

func (r *midiInputRing) removePrefix(n int) {
	if r == nil || n <= 0 {
		return
	}
	if n > r.count {
		n = r.count
	}
	remaining := r.count - n
	for i := 0; i < remaining; i++ {
		src := &r.slots[i+n]
		dst := &r.slots[i]
		dst.samplePos = src.samplePos
		dst.frameOffset = src.frameOffset
		dst.dataLen = src.dataLen
		copy(dst.data[:src.dataLen], src.data[:src.dataLen])
	}
	r.count = remaining
	for i := remaining; i < remaining+n && i < len(r.slots); i++ {
		r.slots[i].samplePos = 0
		r.slots[i].frameOffset = 0
		r.slots[i].dataLen = 0
	}
}

func (r *midiInputRing) slot(i int) *midiInputSlot {
	if r == nil || i < 0 || i >= r.count {
		return nil
	}
	return &r.slots[i]
}

// midiOutputSlot stores one received MIDI event in the read ring.
type midiOutputSlot struct {
	samplePos   uint64
	frameOffset uint16
	dataLen     int
	data        []byte
}

// midiOutputRing is a fixed-capacity read ring fed by the MIDI receiver and
// drained by ReadMIDI. When full, pushing overwrites the oldest event and
// returns the number of dropped events. It is protected by the stream engine's
// mutex.
type midiOutputRing struct {
	capacity int
	slots    []midiOutputSlot
	head     int
	count    int
}

func newMIDIOutputRing(capacity, maxData int) *midiOutputRing {
	if capacity < 0 {
		capacity = 0
	}
	if maxData < 0 {
		maxData = 0
	}
	r := &midiOutputRing{
		capacity: capacity,
		slots:    make([]midiOutputSlot, capacity),
	}
	for i := range r.slots {
		r.slots[i].data = make([]byte, maxData)
	}
	return r
}

func (r *midiOutputRing) buffered() int {
	if r == nil {
		return 0
	}
	return r.count
}

// pushOverwrite appends one event, dropping the oldest event when full.
func (r *midiOutputRing) pushOverwrite(samplePos uint64, frameOffset uint16, data []byte) (dropped int) {
	if r == nil || r.capacity == 0 || len(data) > cap(r.slots[0].data) {
		return 0
	}
	if r.count == r.capacity {
		r.head = (r.head + 1) % r.capacity
		r.count--
		dropped = 1
	}
	tail := (r.head + r.count) % r.capacity
	slot := &r.slots[tail]
	slot.samplePos = samplePos
	slot.frameOffset = frameOffset
	slot.dataLen = len(data)
	copy(slot.data[:len(data)], data)
	r.count++
	return dropped
}

// readInto copies up to len(dst) events from oldest to newest and advances the
// ring. dst entries with enough Data capacity are reused; smaller ones are
// allocated for the returned event. It returns the number of events written.
func (r *midiOutputRing) readInto(dst []MIDIEvent) int {
	if r == nil || r.count == 0 || len(dst) == 0 {
		return 0
	}
	n := len(dst)
	if n > r.count {
		n = r.count
	}
	for i := 0; i < n; i++ {
		slot := &r.slots[(r.head+i)%r.capacity]
		data := dst[i].Data
		if cap(data) < slot.dataLen {
			data = make([]byte, slot.dataLen)
		} else {
			data = data[:slot.dataLen]
		}
		copy(data, slot.data[:slot.dataLen])
		dst[i] = MIDIEvent{
			SamplePos:   slot.samplePos,
			FrameOffset: slot.frameOffset,
			Data:        data,
		}
	}
	r.head = (r.head + n) % r.capacity
	r.count -= n
	return n
}
