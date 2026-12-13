package jack

import "sync"

// fatalError records an unrecoverable processing failure of a JACK runtime.
// The first error wins; the run loop turns it into the process exit status and
// the process callback keeps returning silence until the client is closed.
type fatalError struct {
	mu  sync.Mutex
	err error
}

// set records err as the first fatal error. A nil error is ignored.
func (f *fatalError) set(err error) {
	if err == nil {
		return
	}
	f.mu.Lock()
	if f.err == nil {
		f.err = err
	}
	f.mu.Unlock()
}

// load returns the recorded error, or nil when the runtime is healthy.
func (f *fatalError) load() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}
