package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// GUIApiX11 is the CLAP windowing API name for X11.
const GUIApiX11 = "x11"

// GUIRequests reports the GUI requests a plugin sent to the host since the
// last call. The host applies them on the main thread.
type GUIRequests struct {
	Resize       bool
	Width        uint32
	Height       uint32
	Show         bool
	Hide         bool
	Closed       bool
	WasDestroyed bool
}

// HasGUI reports whether the plugin implements the clap.gui extension.
func (i *Instance) HasGUI() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return false
	}
	return C.pw_gui_available(i.plugin) != 0
}

// GUIPreferredAPI returns the windowing API and floating mode the plugin
// prefers. The second result is false when the plugin has no preference.
func (i *Instance) GUIPreferredAPI() (api string, floating bool, ok bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return "", false, false
	}
	var capi *C.char
	var cfloating C.bool
	if !C.pw_gui_get_preferred_api(i.plugin, &capi, &cfloating) || capi == nil {
		return "", false, false
	}
	return C.GoString(capi), bool(cfloating), true
}

// GUISupported reports whether the plugin supports the given windowing API,
// either embedded or as a floating window.
func (i *Instance) GUISupported(api string, floating bool) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || api == "" {
		return false
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	return bool(C.pw_gui_is_api_supported(i.plugin, capi, C.bool(floating)))
}

// CreateGUI creates the plugin GUI for the given windowing API.
func (i *Instance) CreateGUI(api string, floating bool) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	if api == "" {
		return errors.New("empty CLAP GUI API")
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	if i.guiCreated {
		return errors.New("clap plugin GUI is already created")
	}
	if !C.pw_gui_create(i.plugin, capi, C.bool(floating)) {
		return errors.New("clap plugin could not create its GUI")
	}
	i.guiCreated = true
	return nil
}

// DestroyGUI frees the plugin GUI. It is safe to call when no GUI was
// created.
func (i *Instance) DestroyGUI() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin != nil && !i.closed && i.guiCreated {
		C.pw_gui_destroy(i.plugin)
		i.guiCreated = false
	}
}

// SetGUIScale sets the GUI scaling factor. It is ignored by plugins that
// derive scaling from the windowing system.
func (i *Instance) SetGUIScale(scale float64) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || scale <= 0 {
		return false
	}
	return bool(C.pw_gui_set_scale(i.plugin, C.double(scale)))
}

// GUISize returns the current size of the plugin GUI.
func (i *Instance) GUISize() (width, height int, ok bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0, 0, false
	}
	var w, h C.uint32_t
	if !C.pw_gui_get_size(i.plugin, &w, &h) {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// CanResizeGUI reports whether the plugin allows the user to resize an
// embedded GUI.
func (i *Instance) CanResizeGUI() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return false
	}
	return bool(C.pw_gui_can_resize(i.plugin))
}

// AdjustGUISize asks the plugin for the closest usable size.
func (i *Instance) AdjustGUISize(width, height int) (int, int, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || width <= 0 || height <= 0 {
		return 0, 0, false
	}
	w := C.uint32_t(width)
	h := C.uint32_t(height)
	if !C.pw_gui_adjust_size(i.plugin, &w, &h) {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// SetGUISize resizes an embedded GUI.
func (i *Instance) SetGUISize(width, height int) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	if width <= 0 || height <= 0 {
		return errors.New("invalid CLAP GUI size")
	}
	if !C.pw_gui_set_size(i.plugin, C.uint32_t(width), C.uint32_t(height)) {
		return errors.New("clap plugin rejected the GUI size")
	}
	return nil
}

// SetGUIParent embeds the plugin GUI into an X11 window.
func (i *Instance) SetGUIParent(api string, window uintptr) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	if !C.pw_gui_set_parent(i.plugin, capi, C.clap_xwnd(window)) {
		return errors.New("clap plugin could not attach to the X11 window")
	}
	return nil
}

// SetGUITransient keeps the floating plugin window above an X11 window.
func (i *Instance) SetGUITransient(api string, window uintptr) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	if !C.pw_gui_set_transient(i.plugin, capi, C.clap_xwnd(window)) {
		return errors.New("clap plugin could not set the transient window")
	}
	return nil
}

// SuggestGUITitle tells a floating plugin GUI which title to use.
func (i *Instance) SuggestGUITitle(title string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || title == "" {
		return
	}
	ctitle := C.CString(title)
	defer C.free(unsafe.Pointer(ctitle))
	C.pw_gui_suggest_title(i.plugin, ctitle)
}

// ShowGUI shows the plugin GUI.
func (i *Instance) ShowGUI() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	if !C.pw_gui_show(i.plugin) {
		return errors.New("clap plugin could not show its GUI")
	}
	return nil
}

// HideGUI hides the plugin GUI.
func (i *Instance) HideGUI() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return errors.New("clap plugin is closed")
	}
	if !C.pw_gui_hide(i.plugin) {
		return errors.New("clap plugin could not hide its GUI")
	}
	return nil
}

// TakeGUIRequests returns and clears the pending GUI requests.
func (i *Instance) TakeGUIRequests() GUIRequests {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.host == nil || i.closed {
		return GUIRequests{}
	}

	var requests GUIRequests
	var destroyed C.bool
	if C.pw_host_take_gui_closed(i.host, &destroyed) != 0 {
		requests.Closed = true
		requests.WasDestroyed = bool(destroyed)
	}
	if C.pw_host_take_gui_show(i.host) != 0 {
		requests.Show = true
	}
	if C.pw_host_take_gui_hide(i.host) != 0 {
		requests.Hide = true
	}
	var width, height C.uint32_t
	if C.pw_host_take_gui_resize(i.host, &width, &height) != 0 {
		requests.Resize = true
		requests.Width = uint32(width)
		requests.Height = uint32(height)
	}
	return requests
}
