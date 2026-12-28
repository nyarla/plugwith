package pwnetpluginhost

import (
	"sync"
	"time"
)

// instanceFrameClock is the single sample-position clock shared by the
// streams of one plugin instance (PWN-001). The first stream starts at 0 and
// subsequent streams observe the next unprocessed sample position so audio
// and MIDI streams can share one timeline. PWN-307 allows one audio and one
// MIDI stream to coexist; PWN-308 will unify their processing pump against
// this clock.
type instanceFrameClock struct {
	mu            sync.Mutex
	initialized   bool
	nextSamplePos uint64
}

func newInstanceFrameClock() *instanceFrameClock {
	return &instanceFrameClock{}
}

// StartStream returns the sample position at which a new stream begins.
func (c *instanceFrameClock) StartStream() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.initialized {
		c.initialized = true
		c.nextSamplePos = 0
	}
	return c.nextSamplePos
}

// Advance moves the shared clock forward after a processed block.
func (c *instanceFrameClock) Advance(frames uint64) {
	if c == nil || frames == 0 {
		return
	}
	c.mu.Lock()
	c.nextSamplePos += frames
	c.mu.Unlock()
}

// Current returns the next unprocessed sample position without starting the
// clock.
func (c *instanceFrameClock) Current() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nextSamplePos
}

// streamTimer is the timer surface used by the continuous processing pump.
// It is injectable so tests can drive the pump with a deterministic clock.
type streamTimer interface {
	C() <-chan time.Time
	Stop() bool
	// ResetAt arms the timer for an absolute deadline. Using an absolute
	// deadline avoids losing a tick when the clock advances between reading
	// Now and rearming a reusable timer.
	ResetAt(deadline time.Time) bool
}

// streamClock is the monotonic clock and timer factory used by a stream pump.
type streamClock interface {
	Now() time.Time
	NewTimer(d time.Duration) streamTimer
}

type realStreamClock struct{}

func (realStreamClock) Now() time.Time {
	return time.Now()
}

func (realStreamClock) NewTimer(d time.Duration) streamTimer {
	if d < 0 {
		d = 0
	}
	return &realStreamTimer{timer: time.NewTimer(d)}
}

type realStreamTimer struct {
	timer *time.Timer
}

func (t *realStreamTimer) C() <-chan time.Time {
	return t.timer.C
}

func (t *realStreamTimer) Stop() bool {
	return t.timer.Stop()
}

func (t *realStreamTimer) ResetAt(deadline time.Time) bool {
	d := time.Until(deadline)
	if d < 0 {
		d = 0
	}
	if !t.timer.Stop() {
		select {
		case <-t.timer.C:
		default:
		}
	}
	return t.timer.Reset(d)
}

func resolveStreamClock(clock streamClock) streamClock {
	if clock == nil {
		return realStreamClock{}
	}
	return clock
}
