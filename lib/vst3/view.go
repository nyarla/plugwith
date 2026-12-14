package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

// HasController reports whether the plugin has an edit controller. A
// controller may exist without being able to create an X11 view; use
// HasEditorView for that question (X-26).
func (i *Instance) HasController() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return !i.closed && i.ptr != nil && C.pwvst3_instance_has_editor(i.ptr) != 0
}

// HasEditor is an alias of HasController kept for the existing callers. The
// format adapter uses HasEditorView for the "an X11 view can be created"
// question.
func (i *Instance) HasEditor() bool { return i.HasController() }

// HasEditorView reports whether createView("editor") returns a view that
// supports X11 embedding. The probe runs once and is cached; a later
// CreateView failure clears the result. The first call must run on the
// plugin's main thread.
func (i *Instance) HasEditorView() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return !i.closed && i.ptr != nil && C.pwvst3_instance_has_editor_view(i.ptr) != 0
}

// CreateView creates the plugin editor view and checks that it supports X11
// embedding. It must be called on the plugin's main thread and before
// AttachView.
func (i *Instance) CreateView() error {
	if i == nil {
		return &Error{Op: "create view", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return &Error{Op: "create view", Message: "closed", Kind: ErrClosed}
	}
	var outErr *C.char
	if C.pwvst3_instance_create_view(i.ptr, &outErr) == 0 {
		return withPath(takeCStringError(outErr, "failed to create the VST3 editor view"), i.path, "create view")
	}
	return nil
}

// DestroyView removes and releases the plugin editor view. It is safe to call
// when no view was created. It must run on the plugin's main thread and before
// the X11 parent window is destroyed.
func (i *Instance) DestroyView() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_destroy_view(i.ptr)
}

// ViewSize returns the size the plugin reports for its editor.
func (i *Instance) ViewSize() (width, height int, ok bool) {
	if i == nil {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, 0, false
	}
	var w, h C.int32_t
	if C.pwvst3_instance_view_size(i.ptr, &w, &h) == 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// ViewCanResize reports whether the plugin allows the user to resize the
// editor.
func (i *Instance) ViewCanResize() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return !i.closed && i.ptr != nil && C.pwvst3_instance_view_can_resize(i.ptr) != 0
}

// CheckViewSize asks the plugin to adjust a requested editor size to the
// nearest size it supports.
func (i *Instance) CheckViewSize(width, height int) (int, int, bool) {
	if i == nil || width <= 0 || height <= 0 {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, 0, false
	}
	w := C.int32_t(width)
	h := C.int32_t(height)
	if C.pwvst3_instance_view_check_size(i.ptr, &w, &h) == 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// AttachView embeds the editor view into an X11 window. window is the X11
// Window ID (an XID), not a pointer.
func (i *Instance) AttachView(window uintptr) error {
	if i == nil {
		return &Error{Op: "attach view", Message: "nil instance", Kind: ErrClosed}
	}
	if window == 0 {
		return &Error{Op: "attach view", Message: "invalid X11 window ID 0"}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return &Error{Op: "attach view", Message: "closed", Kind: ErrClosed}
	}
	var outErr *C.char
	if C.pwvst3_instance_view_attach(i.ptr, C.uint64_t(window), &outErr) == 0 {
		return withPath(takeCStringError(outErr, "failed to attach the VST3 editor view"), i.path, "attach view")
	}
	return nil
}

// DetachView removes the editor view from its X11 parent without destroying
// it.
func (i *Instance) DetachView() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	C.pwvst3_instance_view_detach(i.ptr)
}

// OnViewSize tells the plugin that its platform view was resized.
func (i *Instance) OnViewSize(width, height int) error {
	if i == nil {
		return &Error{Op: "resize view", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return &Error{Op: "resize view", Message: "closed", Kind: ErrClosed}
	}
	var outErr *C.char
	if C.pwvst3_instance_view_on_size(i.ptr, C.int32_t(width), C.int32_t(height), &outErr) == 0 {
		return withPath(takeCStringError(outErr, "failed to resize the VST3 editor view"), i.path, "resize view")
	}
	return nil
}

// SetViewFocus tells the plugin whether its editor has the input focus.
func (i *Instance) SetViewFocus(focused bool) {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return
	}
	value := C.int(0)
	if focused {
		value = 1
	}
	C.pwvst3_instance_view_focus(i.ptr, value)
}

// TakeViewResize returns and clears a size requested by the plugin through
// IPlugFrame::resizeView.
func (i *Instance) TakeViewResize() (width, height int, ok bool) {
	if i == nil {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, 0, false
	}
	var w, h C.int32_t
	if C.pwvst3_instance_take_view_resize(i.ptr, &w, &h) == 0 {
		return 0, 0, false
	}
	return int(w), int(h), true
}
