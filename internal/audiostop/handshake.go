// Package audiostop coordinates a main thread asking an audio thread to run a
// stop callback before deactivation. CLAP requires stop_processing on the
// audio thread; the JACK client and the wrapper adapters share this handshake.
package audiostop

import (
	"sync"
	"sync/atomic"
	"time"
)

// Handshake tracks one pending stop request and the channel used to wake the
// waiting main thread. It is safe for concurrent use and does not allocate on
// the audio path after the request is created by the main thread.
type Handshake struct {
	requested atomic.Bool

	mu   sync.Mutex
	done chan struct{}
}

// Begin records a stop request and prepares the completion channel. Calling
// Begin while a request is already pending keeps the existing channel, so a
// second request waits for the same completion. The channel is published
// before the request flag is set so the audio thread can never complete a
// request before its completion channel exists.
func (h *Handshake) Begin() {
	h.mu.Lock()
	if h.done == nil {
		h.done = make(chan struct{})
	}
	h.requested.Store(true)
	h.mu.Unlock()
}

// TakeRequest reports whether a stop was requested and clears the request
// flag. The audio thread calls this lazily on its next process callback.
func (h *Handshake) TakeRequest() bool {
	return h.requested.Swap(false)
}

// Complete clears the pending channel and wakes a thread waiting in Wait. It is
// safe to call when no request is pending.
func (h *Handshake) Complete() {
	h.mu.Lock()
	h.requested.Store(false)
	done := h.done
	h.done = nil
	h.mu.Unlock()
	if done != nil {
		close(done)
	}
}

// Cancel drops a pending request without waking Wait. It is used after Wait
// has already timed out and the caller delivered the stop callback itself.
func (h *Handshake) Cancel() {
	h.mu.Lock()
	h.requested.Store(false)
	h.done = nil
	h.mu.Unlock()
}

// Wait waits up to timeout for Complete. It returns true when no request is
// pending or the request was completed, and false on timeout.
func (h *Handshake) Wait(timeout time.Duration) bool {
	h.mu.Lock()
	done := h.done
	h.mu.Unlock()
	if done == nil {
		return true
	}
	if timeout <= 0 {
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}
