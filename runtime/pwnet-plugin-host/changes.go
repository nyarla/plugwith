package pwnetpluginhost

import (
	"math"
	"sync"
	"sync/atomic"

	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

// DefaultParamChangeQueueSize is the fixed capacity of the audio-to-IPC
// plugin parameter change queue. When a different parameter arrives while the
// queue is full, the oldest queued change is dropped.
const DefaultParamChangeQueueSize = 64

// ParamChangeStats reports plugin-originated parameter change handling counts.
// Invalid changes had an unknown index/ID or an invalid normalized value;
// suppressed changes matched the last known value (for example immediately
// after a host param.set); dropped changes overflowed the queue, were
// discarded on stop, or arrived after event delivery was disabled.
type ParamChangeStats struct {
	Queued     uint64
	Coalesced  uint64
	Dropped    uint64
	Suppressed uint64
	Invalid    uint64
	Sent       uint64
	SendFailed uint64
}

type paramChange struct {
	parameterID string
	value       float64
	index       int
}

// paramChangeQueue is a fixed-capacity FIFO shared between the audio thread
// (the single producer) and the pluginHost event dispatcher goroutine. The
// critical section only scans at most cap entries; it never allocates or does
// I/O.
type paramChangeQueue struct {
	mu       sync.Mutex
	entries  []paramChange
	head     int
	count    int
	disabled bool
	wake     chan struct{}

	queued     atomic.Uint64
	coalesced  atomic.Uint64
	dropped    atomic.Uint64
	suppressed atomic.Uint64
	invalid    atomic.Uint64
	sent       atomic.Uint64
	sendFailed atomic.Uint64
}

func newParamChangeQueue(capacity int) *paramChangeQueue {
	if capacity <= 0 {
		capacity = DefaultParamChangeQueueSize
	}
	return &paramChangeQueue{
		entries: make([]paramChange, capacity),
		wake:    make(chan struct{}, 1),
	}
}

func (q *paramChangeQueue) enqueue(change paramChange) {
	if q == nil {
		return
	}
	q.mu.Lock()
	if q.disabled {
		q.mu.Unlock()
		q.dropped.Add(1)
		return
	}
	for i := 0; i < q.count; i++ {
		index := (q.head + i) % len(q.entries)
		if q.entries[index].parameterID == change.parameterID {
			q.entries[index].value = change.value
			q.entries[index].index = change.index
			q.mu.Unlock()
			q.coalesced.Add(1)
			return
		}
	}
	if q.count == len(q.entries) {
		q.head = (q.head + 1) % len(q.entries)
		q.count--
		q.dropped.Add(1)
	}
	tail := (q.head + q.count) % len(q.entries)
	q.entries[tail] = change
	q.count++
	q.mu.Unlock()
	q.queued.Add(1)
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *paramChangeQueue) pop() (paramChange, bool) {
	if q == nil {
		return paramChange{}, false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.count == 0 {
		return paramChange{}, false
	}
	change := q.entries[q.head]
	q.entries[q.head] = paramChange{}
	q.head = (q.head + 1) % len(q.entries)
	q.count--
	return change, true
}

func (q *paramChangeQueue) discardAll() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	discarded := q.count
	q.clearLocked()
	q.mu.Unlock()
	if discarded > 0 {
		q.dropped.Add(uint64(discarded))
	}
	return discarded
}

func (q *paramChangeQueue) disable() int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	q.disabled = true
	discarded := q.count
	q.clearLocked()
	q.mu.Unlock()
	if discarded > 0 {
		q.dropped.Add(uint64(discarded))
	}
	return discarded
}

func (q *paramChangeQueue) clearLocked() {
	q.head = 0
	q.count = 0
	for i := range q.entries {
		q.entries[i] = paramChange{}
	}
}

func (q *paramChangeQueue) recordInvalid(n uint64) {
	if q != nil && n > 0 {
		q.invalid.Add(n)
	}
}

func (q *paramChangeQueue) recordSuppressed() {
	if q != nil {
		q.suppressed.Add(1)
	}
}

func (q *paramChangeQueue) recordDropped(n uint64) {
	if q != nil && n > 0 {
		q.dropped.Add(n)
	}
}

func (q *paramChangeQueue) recordSent() {
	if q != nil {
		q.sent.Add(1)
	}
}

func (q *paramChangeQueue) recordSendFailure() {
	if q != nil {
		q.sendFailed.Add(1)
	}
}

func (q *paramChangeQueue) stats() ParamChangeStats {
	if q == nil {
		return ParamChangeStats{}
	}
	return ParamChangeStats{
		Queued:     q.queued.Load(),
		Coalesced:  q.coalesced.Load(),
		Dropped:    q.dropped.Load(),
		Suppressed: q.suppressed.Load(),
		Invalid:    q.invalid.Load(),
		Sent:       q.sent.Load(),
		SendFailed: q.sendFailed.Load(),
	}
}

// paramKnownValue stores the last known normalized value bits for one
// parameter. The audio thread compares and updates it without waiting on the
// plugin main thread.
type paramKnownValue struct {
	bits  atomic.Uint32
	known atomic.Bool
}

// paramSnapshot is an immutable parameter table for the audio thread. The
// per-parameter last-known cells are preserved across table refresh so a
// rescan cannot re-enable duplicate notifications for an unchanged value.
type paramSnapshot struct {
	infos []pluginhost.ParamInfo
	ids   []string
	last  []*paramKnownValue
}

// ParamChangeStats returns a snapshot of plugin-originated parameter change
// statistics for this instance.
func (p *PluginInstance) ParamChangeStats() ParamChangeStats {
	if p == nil {
		return ParamChangeStats{}
	}
	return p.changes.stats()
}

// rebuildParamSnapshotLocked refreshes the audio-thread parameter table from
// the Hosted cache. Callers hold paramMu or are still constructing the
// instance before it is shared.
func (p *PluginInstance) rebuildParamSnapshotLocked() *paramSnapshot {
	if p == nil || p.host == nil {
		return nil
	}
	count := p.host.NumParams()
	if count < 0 {
		count = 0
	}
	old := p.paramState.Load()
	var oldByID map[string]*paramKnownValue
	if old != nil {
		oldByID = make(map[string]*paramKnownValue, len(old.ids))
		for index, id := range old.ids {
			if index < len(old.last) && old.last[index] != nil {
				oldByID[id] = old.last[index]
			}
		}
	}
	snapshot := &paramSnapshot{
		infos: make([]pluginhost.ParamInfo, count),
		ids:   make([]string, count),
		last:  make([]*paramKnownValue, count),
	}
	for index := 0; index < count; index++ {
		info := p.host.ParamInfo(index)
		snapshot.infos[index] = info
		snapshot.ids[index] = p.parameterIDLocked(index, info)
		known := oldByID[snapshot.ids[index]]
		if known == nil {
			known = &paramKnownValue{}
			known.bits.Store(math.Float32bits(p.host.ParamValue(index)))
			known.known.Store(true)
		}
		snapshot.last[index] = known
	}
	p.paramState.Store(snapshot)
	return snapshot
}

// collectOutputParameterChanges drains Hosted output parameter changes after
// a process call, converts them to stable parameter IDs, suppresses unchanged
// values, and enqueues non-blocking notifications for the dispatcher goroutine.
// It runs on the audio processing thread and does not call into IPC or logging.
func (p *PluginInstance) collectOutputParameterChanges() {
	if p == nil || p.host == nil {
		return
	}
	snapshot := p.paramState.Load()
	changes := p.host.TakeOutputParameterChanges()
	if len(changes) == 0 {
		return
	}
	p.processOutputParamChanges(snapshot, changes)
}

func (p *PluginInstance) processOutputParamChanges(snapshot *paramSnapshot, changes []pluginhost.ParamChange) {
	if p == nil || p.changes == nil || len(changes) == 0 {
		return
	}
	if snapshot == nil {
		p.changes.recordInvalid(uint64(len(changes)))
		return
	}
	for _, change := range changes {
		if change.Index < 0 || change.Index >= len(snapshot.ids) {
			p.changes.recordInvalid(1)
			continue
		}
		info := snapshot.infos[change.Index]
		if p.format != netpluginhost.PluginFormatVST2 && info.ID != change.ID {
			p.changes.recordInvalid(1)
			continue
		}
		value := float64(change.Value)
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
			p.changes.recordInvalid(1)
			continue
		}
		known := snapshot.last[change.Index]
		bits := math.Float32bits(change.Value)
		if known != nil && known.known.Load() && known.bits.Load() == bits {
			p.changes.recordSuppressed()
			continue
		}
		if known != nil {
			known.bits.Store(bits)
			known.known.Store(true)
		}
		p.changes.enqueue(paramChange{
			parameterID: snapshot.ids[change.Index],
			value:       value,
			index:       change.Index,
		})
	}
}

// startParamChangeDispatcher starts the dedicated non-audio goroutine that
// drains the instance's fixed queue and writes event.param_changed frames to
// the agent. It never runs plugin code and never blocks the audio thread.
func (r *runtimeState) startParamChangeDispatcher(instance *PluginInstance) {
	if r == nil || instance == nil || instance.changes == nil {
		return
	}
	r.stopParamChangeDispatcher()
	stop := make(chan struct{})
	done := make(chan struct{})
	r.paramStop = stop
	r.paramDone = done
	queue := instance.changes
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				discarded := queue.discardAll()
				stats := queue.stats()
				if discarded > 0 || stats.Dropped > 0 || stats.SendFailed > 0 {
					r.logDebugf("parameter change dispatcher stopped: discarded=%d stats=%+v", discarded, stats)
				}
				return
			default:
			}
			change, ok := queue.pop()
			if !ok {
				select {
				case <-queue.wake:
					continue
				case <-stop:
					discarded := queue.discardAll()
					stats := queue.stats()
					if discarded > 0 || stats.Dropped > 0 || stats.SendFailed > 0 {
						r.logDebugf("parameter change dispatcher stopped: discarded=%d stats=%+v", discarded, stats)
					}
					return
				}
			}
			select {
			case <-stop:
				queue.recordDropped(1)
				discarded := queue.discardAll()
				stats := queue.stats()
				r.logDebugf("parameter change dispatcher stopped: discarded=%d stats=%+v", discarded+1, stats)
				return
			default:
			}
			index := change.index
			event := &netpluginhost.EventParamChanged{
				ParameterID: change.parameterID,
				Value:       change.value,
				Index:       &index,
			}
			if err := r.writeEvent(netpluginhost.TypeEventParamChanged, event); err != nil {
				queue.recordSendFailure()
				discarded := queue.disable()
				stats := queue.stats()
				r.logWarnf("failed to send event.param_changed: parameter=%s value=%v discarded=%d stats=%+v: %v",
					change.parameterID, change.value, discarded, stats, err)
				return
			}
			queue.recordSent()
		}
	}()
}

// stopParamChangeDispatcher stops and waits for the parameter change
// dispatcher, discarding any unsent changes. It is idempotent and called only
// from the pluginHost control loop.
func (r *runtimeState) stopParamChangeDispatcher() {
	if r == nil || r.paramStop == nil {
		return
	}
	stop := r.paramStop
	done := r.paramDone
	r.paramStop = nil
	r.paramDone = nil
	close(stop)
	<-done
}
