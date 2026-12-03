package vst3

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// HasEditor reports whether the plugin has an edit controller that can create
// an editor view. It does not create the view.
func (i *Instance) HasEditor() bool {
	if i == nil || i.handle == nil {
		return false
	}
	return C.pw_vst3_instance_has_editor(i.handle) != 0
}

// CreateView creates the plugin editor view and checks that it supports X11
// embedding. It must be called on the plugin's main thread and before
// AttachView.
func (i *Instance) CreateView() error {
	if i == nil || i.handle == nil {
		return errors.New("VST3 instance is closed")
	}
	var outErr *C.char
	ok := C.pw_vst3_instance_create_view(i.handle, &outErr)
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return errors.New(C.GoString(outErr))
		}
		return errors.New("failed to create the VST3 editor view")
	}
	return nil
}

// DestroyView removes and releases the plugin editor view. It is safe to call
// when no view was created. It must run on the plugin's main thread and before
// the X11 parent window is destroyed.
func (i *Instance) DestroyView() {
	if i == nil || i.handle == nil {
		return
	}
	C.pw_vst3_instance_destroy_view(i.handle)
}

// ViewSize returns the size the plugin reports for its editor.
func (i *Instance) ViewSize() (width, height int, ok bool) {
	if i == nil || i.handle == nil {
		return 0, 0, false
	}
	var w, h C.int32_t
	if C.pw_vst3_instance_view_size(i.handle, &w, &h) == 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// ViewCanResize reports whether the plugin allows the user to resize the
// editor.
func (i *Instance) ViewCanResize() bool {
	if i == nil || i.handle == nil {
		return false
	}
	return C.pw_vst3_instance_view_can_resize(i.handle) != 0
}

// CheckViewSize asks the plugin to adjust a requested editor size to the
// nearest size it supports.
func (i *Instance) CheckViewSize(width, height int) (int, int, bool) {
	if i == nil || i.handle == nil || width <= 0 || height <= 0 {
		return 0, 0, false
	}
	w := C.int32_t(width)
	h := C.int32_t(height)
	if C.pw_vst3_instance_view_check_size(i.handle, &w, &h) == 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// AttachView embeds the editor view into an X11 window.
func (i *Instance) AttachView(window uintptr) error {
	if i == nil || i.handle == nil {
		return errors.New("VST3 instance is closed")
	}
	var outErr *C.char
	ok := C.pw_vst3_instance_view_attach(i.handle, C.uint64_t(window), &outErr)
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return errors.New(C.GoString(outErr))
		}
		return errors.New("failed to attach the VST3 editor view")
	}
	return nil
}

// DetachView removes the editor view from its X11 parent without destroying
// it.
func (i *Instance) DetachView() {
	if i == nil || i.handle == nil {
		return
	}
	C.pw_vst3_instance_view_detach(i.handle)
}

// OnViewSize tells the plugin that its platform view was resized.
func (i *Instance) OnViewSize(width, height int) error {
	if i == nil || i.handle == nil {
		return errors.New("VST3 instance is closed")
	}
	var outErr *C.char
	ok := C.pw_vst3_instance_view_on_size(i.handle, C.int32_t(width), C.int32_t(height), &outErr)
	defer C.free(unsafe.Pointer(outErr))
	if ok == 0 {
		if outErr != nil {
			return errors.New(C.GoString(outErr))
		}
		return errors.New("failed to resize the VST3 editor view")
	}
	return nil
}

// SetViewFocus tells the plugin whether its editor has the input focus.
func (i *Instance) SetViewFocus(focused bool) {
	if i == nil || i.handle == nil {
		return
	}
	value := C.int(0)
	if focused {
		value = 1
	}
	C.pw_vst3_instance_view_focus(i.handle, value)
}

// TakeViewResize returns and clears a size requested by the plugin through
// IPlugFrame::resizeView.
func (i *Instance) TakeViewResize() (width, height int, ok bool) {
	if i == nil || i.handle == nil {
		return 0, 0, false
	}
	var w, h C.int32_t
	if C.pw_vst3_instance_take_view_resize(i.handle, &w, &h) == 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// RunLoopFDs returns the file descriptors registered with the Linux IRunLoop.
func (i *Instance) RunLoopFDs() []int {
	if i == nil || i.handle == nil {
		return nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		count := int(C.pw_vst3_instance_runloop_fd_count(i.handle))
		if count <= 0 {
			return nil
		}
		fds := make([]C.int32_t, count)
		total := int(C.pw_vst3_instance_runloop_fds(i.handle, &fds[0], C.int32_t(count)))
		if total <= count {
			out := make([]int, 0, total)
			for _, fd := range fds[:total] {
				out = append(out, int(fd))
			}
			return out
		}
		// A handler was registered between the two calls; retry with the
		// new count.
	}
	return nil
}

// DispatchRunLoopFD calls the IRunLoop handlers registered for fd.
func (i *Instance) DispatchRunLoopFD(fd int) {
	if i == nil || i.handle == nil || fd < 0 {
		return
	}
	C.pw_vst3_instance_runloop_dispatch_fd(i.handle, C.int32_t(fd))
}

// PumpRunLoopTimers calls the IRunLoop timers whose interval elapsed.
func (i *Instance) PumpRunLoopTimers() {
	if i == nil || i.handle == nil {
		return
	}
	C.pw_vst3_instance_runloop_pump_timers(i.handle)
}
