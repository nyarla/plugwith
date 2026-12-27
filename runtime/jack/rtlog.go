package jack

import (
	"strconv"
	"sync/atomic"

	"github.com/nyarla/plugwith/logging"
)

const (
	// rtLogSlots bounds the messages that can wait for the non-realtime
	// drain. The JACK process callback is the only producer: JACK serializes
	// process calls per client, so a single writer index is enough.
	rtLogSlots = 64
	// rtLogMessageSize bounds one drained line. Messages are truncated
	// instead of allocating a larger buffer on the audio thread.
	rtLogMessageSize = 256
)

// rtLog is a bounded lock-free queue for messages produced on the JACK
// process callback. enqueue never locks, allocates or blocks: it claims a
// slot with a CAS, copies the text into the slot, and publishes it for the
// main-thread service loop. A full queue drops the new message and counts it.
type rtLog struct {
	slots   [rtLogSlots]rtLogSlot
	write   atomic.Uint64
	read    atomic.Uint64
	dropped atomic.Uint64
}

type rtLogSlot struct {
	// state is 0 when free, 1 while the producer is writing and 2 when the
	// text is ready to drain.
	state  atomic.Uint32
	length atomic.Uint32
	level  atomic.Int32
	data   [rtLogMessageSize]byte
}

// enqueueBytes copies text into the queue at level. It must be called from
// the single JACK process callback.
func (l *rtLog) enqueueBytes(level logging.Level, text []byte) {
	if l == nil {
		return
	}
	next := l.write.Load()
	slot := &l.slots[next%rtLogSlots]
	if !slot.state.CompareAndSwap(0, 1) {
		l.dropped.Add(1)
		return
	}
	length := len(text)
	if length > rtLogMessageSize {
		length = rtLogMessageSize
	}
	copy(slot.data[:length], text[:length])
	slot.length.Store(uint32(length))
	slot.level.Store(int32(level))
	slot.state.Store(2)
	l.write.Store(next + 1)
}

func (l *rtLog) enqueueString(level logging.Level, text string) {
	if l == nil {
		return
	}
	next := l.write.Load()
	slot := &l.slots[next%rtLogSlots]
	if !slot.state.CompareAndSwap(0, 1) {
		l.dropped.Add(1)
		return
	}
	length := len(text)
	if length > rtLogMessageSize {
		length = rtLogMessageSize
	}
	copy(slot.data[:length], text[:length])
	slot.length.Store(uint32(length))
	slot.level.Store(int32(level))
	slot.state.Store(2)
	l.write.Store(next + 1)
}

// logBufferGrowth reports a process block that exceeded the preallocated
// buffers. Only the first oversized block is reported by the caller's
// sizeWarning flag.
func (l *rtLog) logBufferGrowth(frames int) {
	if l == nil {
		return
	}
	var buffer [rtLogMessageSize]byte
	text := append(buffer[:0], "JACK buffer size grew to "...)
	text = strconv.AppendInt(text, int64(frames), 10)
	text = append(text, ", resizing plugin buffers"...)
	l.enqueueBytes(logging.LevelWarn, text)
}

// logProcessFailure reports an error returned by a plugin process call. The
// error text is already allocated by the plugin library; the queue only copies
// it into the slot.
func (l *rtLog) logProcessFailure(op, err error) {
	if l == nil {
		return
	}
	var buffer [rtLogMessageSize]byte
	n := copy(buffer[:], op.Error())
	if n < len(buffer) {
		n += copy(buffer[n:], ": ")
	}
	if n < len(buffer) {
		n += copy(buffer[n:], err.Error())
	}
	l.enqueueBytes(logging.LevelWarn, buffer[:n])
}

// drain emits the queued messages on a non-realtime thread at the level they
// were produced with. It never spins: an empty or still-being-written slot
// ends the drain and the next service tick retries.
func (l *rtLog) drain(logger *logging.Logger) {
	if l == nil {
		return
	}
	logger = orDiscardLogger(logger)
	for {
		next := l.read.Load()
		slot := &l.slots[next%rtLogSlots]
		if slot.state.Load() != 2 {
			return
		}
		length := int(slot.length.Load())
		message := string(slot.data[:length])
		level := logging.Level(slot.level.Load())
		slot.state.Store(0)
		l.read.Store(next + 1)
		logger.Log(level, message)
	}
}

// droppedCount returns the number of messages discarded because the queue was
// full. It is used by tests.
func (l *rtLog) droppedCount() uint64 {
	if l == nil {
		return 0
	}
	return l.dropped.Load()
}
