package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

// RunLoopFDs returns the file descriptors registered with the Linux IRunLoop
// by the plugin editor. The host polls them and calls DispatchRunLoopFD when
// one becomes readable. The returned slice is a snapshot.
//
// The second result is false when no consistent snapshot could be taken: the
// instance is closed, or a plugin kept registering handlers while the count
// and fetch calls were being made. An empty, true result means the plugin
// currently has no descriptors.
func (i *Instance) RunLoopFDs() ([]int, bool) {
	if i == nil {
		return nil, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil, false
	}
	for attempt := 0; attempt < 2; attempt++ {
		count := int(C.pwvst3_instance_runloop_fd_count(i.ptr))
		if count <= 0 {
			return []int{}, true
		}
		fds := make([]C.int32_t, count)
		total := int(C.pwvst3_instance_runloop_fds(i.ptr, &fds[0], C.int32_t(count)))
		if total < 0 {
			return nil, false
		}
		if total <= count {
			out := make([]int, 0, total)
			for _, fd := range fds[:total] {
				out = append(out, int(fd))
			}
			return out, true
		}
	}
	return nil, false
}

// DispatchRunLoopFD calls the IRunLoop handlers registered for fd.
func (i *Instance) DispatchRunLoopFD(fd int) {
	if i == nil || fd < 0 {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_runloop_dispatch_fd(i.ptr, C.int32_t(fd))
}

// PumpRunLoopTimers calls the IRunLoop timers whose interval elapsed.
func (i *Instance) PumpRunLoopTimers() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_runloop_pump_timers(i.ptr)
}
