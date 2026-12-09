package clap

import "errors"

// HasGUI reports whether the plugin implements the clap.gui extension.
func (i *Instance) HasGUI() bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.HasGUI()
}

// GUIPreferredAPI returns the windowing API and floating mode the plugin
// prefers. The second result is false when the plugin has no preference.
func (i *Instance) GUIPreferredAPI() (api string, floating bool, ok bool) {
	if i == nil || i.core == nil {
		return "", false, false
	}
	return i.core.GUIPreferredAPI()
}

// GUISupported reports whether the plugin supports the given windowing API,
// either embedded or as a floating window.
func (i *Instance) GUISupported(api string, floating bool) bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.GUISupported(api, floating)
}

// CreateGUI creates the plugin GUI for the given windowing API.
func (i *Instance) CreateGUI(api string, floating bool) error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.CreateGUI(api, floating)
}

// GUIIsCreated reports whether CreateGUI succeeded and DestroyGUI has not
// run.
func (i *Instance) GUIIsCreated() bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.GUIIsCreated()
}

// DestroyGUI frees the plugin GUI. It is safe to call when no GUI was
// created.
func (i *Instance) DestroyGUI() {
	if i == nil || i.core == nil {
		return
	}
	i.core.DestroyGUI()
}

// SetGUIScale sets the GUI scaling factor. It is ignored by plugins that
// derive scaling from the windowing system and before the GUI is created.
func (i *Instance) SetGUIScale(scale float64) bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.SetGUIScale(scale)
}

// GUISize returns the current size of the plugin GUI.
func (i *Instance) GUISize() (width, height int, ok bool) {
	if i == nil || i.core == nil {
		return 0, 0, false
	}
	return i.core.GUISize()
}

// CanResizeGUI reports whether the plugin allows the user to resize an
// embedded GUI.
func (i *Instance) CanResizeGUI() bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.CanResizeGUI()
}

// AdjustGUISize asks the plugin for the closest usable size.
func (i *Instance) AdjustGUISize(width, height int) (int, int, bool) {
	if i == nil || i.core == nil {
		return 0, 0, false
	}
	return i.core.AdjustGUISize(width, height)
}

// SetGUISize resizes an embedded GUI.
func (i *Instance) SetGUISize(width, height int) error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.SetGUISize(width, height)
}

// SetGUIParent embeds the plugin GUI into an X11 window.
func (i *Instance) SetGUIParent(api string, window uintptr) error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.SetGUIParent(api, window)
}

// SetGUITransient keeps the floating plugin window above an X11 window.
func (i *Instance) SetGUITransient(api string, window uintptr) error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.SetGUITransient(api, window)
}

// SuggestGUITitle tells a floating plugin GUI which title to use.
func (i *Instance) SuggestGUITitle(title string) {
	if i == nil || i.core == nil {
		return
	}
	i.core.SuggestGUITitle(title)
}

// ShowGUI shows the plugin GUI.
func (i *Instance) ShowGUI() error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.ShowGUI()
}

// HideGUI hides the plugin GUI.
func (i *Instance) HideGUI() error {
	if i == nil || i.core == nil {
		return errors.New("clap plugin is closed")
	}
	return i.core.HideGUI()
}

// TakeGUIRequests returns and clears the pending GUI requests.
func (i *Instance) TakeGUIRequests() GUIRequests {
	if i == nil || i.core == nil {
		return GUIRequests{}
	}
	return i.core.TakeGUIRequests()
}
