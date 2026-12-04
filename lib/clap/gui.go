package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"math"
	"unsafe"
)

// Window API names defined by clap/ext/gui.h.
const (
	GUIApiWin32   = "win32"
	GUIApiCocoa   = "cocoa"
	GUIApiUIKit   = "uikit"
	GUIApiX11     = "x11"
	GUIApiWayland = "wayland"
)

// GUIResizeHints mirrors clap_gui_resize_hints_t.
type GUIResizeHints struct {
	CanResizeHorizontally bool
	CanResizeVertically   bool
	PreserveAspectRatio   bool
	AspectRatioWidth      uint32
	AspectRatioHeight     uint32
}

// GUIRequests reports the GUI requests a plugin sent to the host since the
// last call. The host applies them on the main thread.
type GUIRequests struct {
	ResizeHintsChanged bool
	Resize             bool
	Width              uint32
	Height             uint32
	Show               bool
	Hide               bool
	Closed             bool
	WasDestroyed       bool
}

// HasGUI reports whether the plugin implements the clap.gui extension.
func (i *Instance) HasGUI() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.plugin != nil && !i.closed && C.pwclap_gui_available(i.plugin) != 0
}

// HasEditor is an alias for HasGUI, matching the vocabulary of the VST2 and
// VST3 libraries. It does not imply that X11 is supported.
func (i *Instance) HasEditor() bool { return i.HasGUI() }

// GUIPreferredAPI returns the windowing API and floating mode the plugin
// prefers. The third result is false when the plugin has no preference.
func (i *Instance) GUIPreferredAPI() (api string, floating bool, ok bool) {
	if i == nil {
		return "", false, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return "", false, false
	}
	var capi *C.char
	var cfloating C.bool
	if !cBool(C.pwclap_gui_get_preferred_api(i.plugin, &capi, &cfloating)) || capi == nil {
		return "", false, false
	}
	return C.GoString(capi), bool(cfloating), true
}

// GUISupported reports whether the plugin supports the given windowing API,
// either embedded or as a floating window.
func (i *Instance) GUISupported(api string, floating bool) bool {
	if i == nil || api == "" {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return false
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	return cBool(C.pwclap_gui_is_api_supported(i.plugin, capi, C.bool(floating)))
}

// CreateGUI creates the plugin GUI for the given windowing API.
func (i *Instance) CreateGUI(api string, floating bool) error {
	if i == nil {
		return &Error{Op: "create gui", Message: "nil instance", Kind: ErrClosed}
	}
	if api == "" {
		return &Error{Op: "create gui", Message: "empty CLAP GUI API"}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: "create gui", Message: "closed", Kind: ErrClosed}
	}
	if i.guiCreated {
		return &Error{Op: "create gui", Message: "GUI is already created"}
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	if !cBool(C.pwclap_gui_create(i.plugin, capi, C.bool(floating))) {
		return &Error{Op: "create gui", Message: "plugin could not create its GUI"}
	}
	i.guiCreated = true
	i.guiFloating = floating
	return nil
}

// DestroyGUI frees the plugin GUI. It is safe to call when no GUI was created.
func (i *Instance) DestroyGUI() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.destroyGUILocked()
}

func (i *Instance) destroyGUILocked() {
	if i.plugin != nil && !i.closed && i.guiCreated {
		C.pwclap_gui_destroy(i.plugin)
		i.guiCreated = false
		i.guiFloating = false
	}
}

// GUIIsCreated reports whether CreateGUI succeeded and DestroyGUI has not run.
func (i *Instance) GUIIsCreated() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.guiCreated
}

// SetGUIScale sets the GUI scaling factor. It is ignored by plugins that derive
// scaling from the windowing system.
func (i *Instance) SetGUIScale(scale float64) bool {
	if i == nil || scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || !i.guiCreated {
		return false
	}
	return cBool(C.pwclap_gui_set_scale(i.plugin, C.double(scale)))
}

// GUISize returns the current size of the plugin GUI. CreateGUI must have run.
func (i *Instance) GUISize() (width, height int, ok bool) {
	if i == nil {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || !i.guiCreated {
		return 0, 0, false
	}
	var w, h C.uint32_t
	if !cBool(C.pwclap_gui_get_size(i.plugin, &w, &h)) {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// CanResizeGUI reports whether the plugin allows the user to resize an
// embedded GUI. It is meaningful only after CreateGUI and for an embedded GUI.
func (i *Instance) CanResizeGUI() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || !i.guiCreated || i.guiFloating {
		return false
	}
	return cBool(C.pwclap_gui_can_resize(i.plugin))
}

// GUIGetResizeHints asks the plugin for resize hints. It returns ErrUnsupported
// for a floating GUI or when the plugin does not implement the callback.
func (i *Instance) GUIGetResizeHints() (GUIResizeHints, error) {
	if i == nil {
		return GUIResizeHints{}, &Error{Op: "gui resize hints", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return GUIResizeHints{}, &Error{Op: "gui resize hints", Message: "closed", Kind: ErrClosed}
	}
	if !i.guiCreated {
		return GUIResizeHints{}, &Error{Op: "gui resize hints", Message: "GUI is not created"}
	}
	if i.guiFloating {
		return GUIResizeHints{}, &Error{Op: "gui resize hints", Message: "floating GUI has no resize hints", Kind: ErrUnsupported}
	}
	var hints C.pwclap_gui_resize_hints
	if !cBool(C.pwclap_gui_get_resize_hints(i.plugin, &hints)) {
		return GUIResizeHints{}, &Error{Op: "gui resize hints", Message: "plugin does not provide resize hints", Kind: ErrUnsupported}
	}
	return GUIResizeHints{
		CanResizeHorizontally: bool(hints.can_resize_horizontally),
		CanResizeVertically:   bool(hints.can_resize_vertically),
		PreserveAspectRatio:   bool(hints.preserve_aspect_ratio),
		AspectRatioWidth:      uint32(hints.aspect_ratio_width),
		AspectRatioHeight:     uint32(hints.aspect_ratio_height),
	}, nil
}

// AdjustGUISize asks the plugin for the closest usable size.
func (i *Instance) AdjustGUISize(width, height int) (int, int, bool) {
	if i == nil || width <= 0 || height <= 0 {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || !i.guiCreated || i.guiFloating {
		return 0, 0, false
	}
	w := C.uint32_t(width)
	h := C.uint32_t(height)
	if !cBool(C.pwclap_gui_adjust_size(i.plugin, &w, &h)) {
		return 0, 0, false
	}
	return int(w), int(h), true
}

// SetGUISize resizes an embedded GUI.
func (i *Instance) SetGUISize(width, height int) error {
	if i == nil {
		return &Error{Op: "set gui size", Message: "nil instance", Kind: ErrClosed}
	}
	if width <= 0 || height <= 0 {
		return &Error{Op: "set gui size", Message: "invalid size"}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: "set gui size", Message: "closed", Kind: ErrClosed}
	}
	if !i.guiCreated {
		return &Error{Op: "set gui size", Message: "GUI is not created"}
	}
	if i.guiFloating {
		return &Error{Op: "set gui size", Message: "floating GUI cannot be sized by the host", Kind: ErrUnsupported}
	}
	if !cBool(C.pwclap_gui_set_size(i.plugin, C.uint32_t(width), C.uint32_t(height))) {
		return &Error{Op: "set gui size", Message: "plugin rejected the GUI size"}
	}
	return nil
}

// SetGUIParent embeds the plugin GUI into an X11 window.
func (i *Instance) SetGUIParent(api string, window uintptr) error {
	if i == nil {
		return &Error{Op: "set gui parent", Message: "nil instance", Kind: ErrClosed}
	}
	if api != GUIApiX11 {
		return &Error{Op: "set gui parent", Message: "only the X11 window API is supported", Kind: ErrUnsupported}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: "set gui parent", Message: "closed", Kind: ErrClosed}
	}
	if !i.guiCreated {
		return &Error{Op: "set gui parent", Message: "GUI is not created"}
	}
	if i.guiFloating {
		return &Error{Op: "set gui parent", Message: "floating GUI has no parent", Kind: ErrUnsupported}
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	if !cBool(C.pwclap_gui_set_parent(i.plugin, capi, C.clap_xwnd(window))) {
		return &Error{Op: "set gui parent", Message: "plugin could not attach to the window"}
	}
	return nil
}

// SetGUITransient keeps the floating plugin window above an X11 window.
func (i *Instance) SetGUITransient(api string, window uintptr) error {
	if i == nil {
		return &Error{Op: "set gui transient", Message: "nil instance", Kind: ErrClosed}
	}
	if api != GUIApiX11 {
		return &Error{Op: "set gui transient", Message: "only the X11 window API is supported", Kind: ErrUnsupported}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: "set gui transient", Message: "closed", Kind: ErrClosed}
	}
	if !i.guiCreated {
		return &Error{Op: "set gui transient", Message: "GUI is not created"}
	}
	if !i.guiFloating {
		return &Error{Op: "set gui transient", Message: "embedded GUI has no transient window", Kind: ErrUnsupported}
	}
	capi := C.CString(api)
	defer C.free(unsafe.Pointer(capi))
	if !cBool(C.pwclap_gui_set_transient(i.plugin, capi, C.clap_xwnd(window))) {
		return &Error{Op: "set gui transient", Message: "plugin could not set the transient window"}
	}
	return nil
}

// SuggestGUITitle tells a floating plugin GUI which title to use. Other
// combinations are ignored, as the CLAP GUI specification requires.
func (i *Instance) SuggestGUITitle(title string) {
	if i == nil || title == "" {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed || !i.guiCreated || !i.guiFloating {
		return
	}
	ctitle := C.CString(title)
	defer C.free(unsafe.Pointer(ctitle))
	C.pwclap_gui_suggest_title(i.plugin, ctitle)
}

// ShowGUI shows the plugin GUI.
func (i *Instance) ShowGUI() error {
	return i.guiShowHide(true)
}

// HideGUI hides the plugin GUI.
func (i *Instance) HideGUI() error {
	return i.guiShowHide(false)
}

func (i *Instance) guiShowHide(show bool) error {
	op := "hide gui"
	if show {
		op = "show gui"
	}
	if i == nil {
		return &Error{Op: op, Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: op, Message: "closed", Kind: ErrClosed}
	}
	if !i.guiCreated {
		return &Error{Op: op, Message: "GUI is not created"}
	}
	var ok bool
	if show {
		ok = cBool(C.pwclap_gui_show(i.plugin))
	} else {
		ok = cBool(C.pwclap_gui_hide(i.plugin))
	}
	if !ok {
		return &Error{Op: op, Message: "plugin rejected the request"}
	}
	return nil
}

// TakeGUIRequests returns and clears the pending GUI requests.
func (i *Instance) TakeGUIRequests() GUIRequests {
	if i == nil {
		return GUIRequests{}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.host == nil || i.closed {
		return GUIRequests{}
	}

	var requests GUIRequests
	var destroyed C.bool
	if C.pwclap_host_take_gui_closed(i.host, &destroyed) != 0 {
		requests.Closed = true
		requests.WasDestroyed = bool(destroyed)
	}
	if C.pwclap_host_take_gui_show(i.host) != 0 {
		requests.Show = true
	}
	if C.pwclap_host_take_gui_hide(i.host) != 0 {
		requests.Hide = true
	}
	if C.pwclap_host_take_gui_resize_hints(i.host) != 0 {
		requests.ResizeHintsChanged = true
	}
	var width, height C.uint32_t
	if C.pwclap_host_take_gui_resize(i.host, &width, &height) != 0 {
		requests.Resize = true
		requests.Width = uint32(width)
		requests.Height = uint32(height)
	}
	return requests
}
