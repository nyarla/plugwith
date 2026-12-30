package ctl

// audioRing is a fixed-capacity planar audio frame ring. Samples are stored
// per channel with channel-major layout at the API boundary; callers use the
// flat helpers with a channel stride equal to the requested frame count.
//
// The ring is not safe for concurrent use; the stream engine protects it with
// its mutex. All backing storage is allocated when the ring is constructed so
// read/write paths do not allocate.
type audioRing struct {
	channels int
	capacity int
	data     [][]float32
	readPos  int
	count    int
}

func newAudioRing(channels, capacity int) *audioRing {
	if channels < 0 {
		channels = 0
	}
	if capacity < 0 {
		capacity = 0
	}
	r := &audioRing{
		channels: channels,
		capacity: capacity,
		data:     make([][]float32, channels),
	}
	for ch := range r.data {
		r.data[ch] = make([]float32, capacity)
	}
	return r
}

func (r *audioRing) free() int {
	if r == nil {
		return 0
	}
	free := r.capacity - r.count
	if free < 0 {
		return 0
	}
	return free
}

func (r *audioRing) buffered() int {
	if r == nil {
		return 0
	}
	return r.count
}

// writeChannel copies n frames into one channel at writePos, splitting across
// the ring wrap boundary.
func (r *audioRing) writeChannel(ch, writePos int, src []float32, n int) {
	if n <= 0 {
		return
	}
	dst := r.data[ch]
	first := n
	if writePos+first > r.capacity {
		first = r.capacity - writePos
	}
	copy(dst[writePos:writePos+first], src[:first])
	if second := n - first; second > 0 {
		copy(dst[:second], src[first:n])
	}
}

// readChannel copies n frames out of one channel starting at readPos, splitting
// across the ring wrap boundary.
func (r *audioRing) readChannel(ch, readPos int, dst []float32, n int) {
	if n <= 0 {
		return
	}
	src := r.data[ch]
	first := n
	if readPos+first > r.capacity {
		first = r.capacity - readPos
	}
	copy(dst[:first], src[readPos:readPos+first])
	if second := n - first; second > 0 {
		copy(dst[first:n], src[:second])
	}
}

// writeFlat writes frames from channel-major planar src (channel stride
// srcStride) into the ring. It writes at most frames and returns the number of
// frames actually stored; excess frames are left to the caller to count as an
// overflow.
func (r *audioRing) writeFlat(src []float32, srcStride, frames int) int {
	if r == nil || r.channels == 0 || r.capacity == 0 || frames <= 0 {
		return 0
	}
	n := frames
	if free := r.free(); n > free {
		n = free
	}
	if n <= 0 {
		return 0
	}
	writePos := (r.readPos + r.count) % r.capacity
	for ch := 0; ch < r.channels; ch++ {
		start := ch * srcStride
		r.writeChannel(ch, writePos, src[start:start+n], n)
	}
	r.count += n
	return n
}

// writeChannels writes frames from per-channel slices into the ring.
func (r *audioRing) writeChannels(src [][]float32, frames int) int {
	if r == nil || r.channels == 0 || r.capacity == 0 || frames <= 0 || len(src) != r.channels {
		return 0
	}
	n := frames
	if free := r.free(); n > free {
		n = free
	}
	if n <= 0 {
		return 0
	}
	writePos := (r.readPos + r.count) % r.capacity
	for ch := 0; ch < r.channels; ch++ {
		r.writeChannel(ch, writePos, src[ch][:n], n)
	}
	r.count += n
	return n
}

// writeFlatOverwrite writes frames into the ring, dropping the oldest buffered
// frames when full so the newest frames are retained. It requires frames <=
// capacity (stream configuration validates this) and returns the number of
// frames written plus the number of old frames dropped.
func (r *audioRing) writeFlatOverwrite(src []float32, srcStride, frames int) (written, dropped int) {
	if r == nil || r.channels == 0 || r.capacity == 0 || frames <= 0 {
		return 0, 0
	}
	if frames > r.capacity {
		// Defensive fallback for direct callers: keep only the newest capacity
		// frames by advancing the source start while preserving the caller's
		// channel stride.
		skip := frames - r.capacity
		return r.writeFlatTrimmed(src, srcStride, skip, r.capacity)
	}
	if overflow := r.count + frames - r.capacity; overflow > 0 {
		r.readPos = (r.readPos + overflow) % r.capacity
		r.count -= overflow
		dropped = overflow
	}
	written = r.writeFlat(src, srcStride, frames)
	return written, dropped
}

// writeChannelsOverwrite is the per-channel variant of writeFlatOverwrite.
func (r *audioRing) writeChannelsOverwrite(src [][]float32, frames int) (written, dropped int) {
	if r == nil || r.channels == 0 || r.capacity == 0 || frames <= 0 || len(src) != r.channels {
		return 0, 0
	}
	if frames > r.capacity {
		skip := frames - r.capacity
		trimmed := make([][]float32, r.channels)
		for ch := range trimmed {
			trimmed[ch] = src[ch][skip : skip+r.capacity]
		}
		// Only used for defensive direct callers; the normal stream path never
		// reaches this branch.
		frames = r.capacity
		src = trimmed
	}
	if overflow := r.count + frames - r.capacity; overflow > 0 {
		r.readPos = (r.readPos + overflow) % r.capacity
		r.count -= overflow
		dropped = overflow
	}
	written = r.writeChannels(src, frames)
	return written, dropped
}

func (r *audioRing) writeFlatTrimmed(src []float32, srcStride, skip, frames int) (written, dropped int) {
	if frames <= 0 {
		return 0, 0
	}
	dropped = r.count
	r.readPos = 0
	r.count = 0
	writePos := 0
	for ch := 0; ch < r.channels; ch++ {
		start := ch*srcStride + skip
		r.writeChannel(ch, writePos, src[start:start+frames], frames)
	}
	r.count = frames
	return frames, dropped
}

// writeZeroFlatOverwrite writes frames of silence into the ring, retaining the
// newest capacity frames. It avoids per-frame allocation and loops by filling
// whole channel segments.
func (r *audioRing) writeZeroFlatOverwrite(frames int) (written, dropped int) {
	if r == nil || r.channels == 0 || r.capacity == 0 || frames <= 0 {
		return 0, 0
	}
	if frames > r.capacity {
		dropped += r.count
		frames = r.capacity
		r.readPos = 0
		r.count = frames
		for ch := range r.data {
			clear(r.data[ch])
		}
		return frames, dropped
	}
	if overflow := r.count + frames - r.capacity; overflow > 0 {
		r.readPos = (r.readPos + overflow) % r.capacity
		r.count -= overflow
		dropped += overflow
	}
	writePos := (r.readPos + r.count) % r.capacity
	first := frames
	if writePos+first > r.capacity {
		first = r.capacity - writePos
	}
	second := frames - first
	for ch := range r.data {
		clear(r.data[ch][writePos : writePos+first])
		if second > 0 {
			clear(r.data[ch][:second])
		}
	}
	r.count += frames
	return frames, dropped
}

// readFlat copies up to frames from the ring into channel-major planar dst
// (channel stride dstStride) and returns the number of frames copied. Remaining
// destinations are left untouched; callers that need silence zero them.
func (r *audioRing) readFlat(dst []float32, dstStride, frames int) int {
	if r == nil || r.channels == 0 || r.count == 0 || frames <= 0 {
		return 0
	}
	n := frames
	if n > r.count {
		n = r.count
	}
	readPos := r.readPos
	for ch := 0; ch < r.channels; ch++ {
		start := ch * dstStride
		r.readChannel(ch, readPos, dst[start:start+n], n)
	}
	r.readPos = (r.readPos + n) % r.capacity
	r.count -= n
	return n
}

// readChannels copies up to frames from the ring into per-channel slices.
func (r *audioRing) readChannels(dst [][]float32, frames int) int {
	if r == nil || r.channels == 0 || r.count == 0 || frames <= 0 || len(dst) != r.channels {
		return 0
	}
	n := frames
	if n > r.count {
		n = r.count
	}
	readPos := r.readPos
	for ch := 0; ch < r.channels; ch++ {
		r.readChannel(ch, readPos, dst[ch][:n], n)
	}
	r.readPos = (r.readPos + n) % r.capacity
	r.count -= n
	return n
}
