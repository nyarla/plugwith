package vst3plugin

import "sync"

// maxPendingEditEvents bounds each wrapper edit queue. The VST3 host calls
// process and the editor (and its idle timer) concurrently, so the wrapper
// keeps two independent bounded queues instead of blocking an inner plugin
// callback or growing memory without limit.
const maxPendingEditEvents = 4096

// Parameter edit notifications raised by the inner plugin. The values match
// the switch in shim.cpp's controller flush.
const (
	editAutomate int32 = iota + 1
	editBeginEdit
	editEndEdit
	editUpdateDisplay
)

// editEvent is one parameter notification raised by the inner plugin.
type editEvent struct {
	kind  int32
	param int32
	value float32
}

// editQueue is a bounded FIFO ring buffer.
//
// The zero value is ready to use. push and pop are safe for concurrent use.
// A full queue keeps the events that are already queued and rejects new ones:
// overwriting unread events could lose a beginEdit/endEdit pair before the
// controller has forwarded it to the host, and a plugin callback must never
// block on the wrapper.
type editQueue struct {
	mu      sync.Mutex
	events  []editEvent
	head    int
	count   int
	dropped uint64
}

// push appends an event. accepted is false when the queue is full. firstDrop
// reports the first rejection so the caller can log an overflow only once
// instead of on every audio block.
func (q *editQueue) push(event editEvent) (accepted, firstDrop bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.events == nil {
		q.events = make([]editEvent, maxPendingEditEvents)
	}
	if q.count == len(q.events) {
		q.dropped++
		return false, q.dropped == 1
	}
	q.events[(q.head+q.count)%len(q.events)] = event
	q.count++
	return true, false
}

// pop removes the oldest event. It returns false when the queue is empty.
func (q *editQueue) pop() (editEvent, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.count == 0 {
		return editEvent{}, false
	}
	event := q.events[q.head]
	q.events[q.head] = editEvent{}
	q.head = (q.head + 1) % len(q.events)
	q.count--
	return event, true
}

// reset discards every queued event and the drop counters. It is used when the
// bridge is closed or when a state restore replaces the pending changes.
func (q *editQueue) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	clear(q.events)
	q.head = 0
	q.count = 0
	q.dropped = 0
}

// stats reports the number of queued events and the number of events rejected
// because the queue was full. It is used by tests and by diagnostics; the
// audio path does not call it.
func (q *editQueue) stats() (pending int, dropped uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.count, q.dropped
}
