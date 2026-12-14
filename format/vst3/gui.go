package vst3

// HasEditor reports whether the plugin can create an X11 editor view. It is
// the cached result of the probe performed by Open, so a class that has an
// edit controller but no X11 view reports false (V3-01). A failed CreateView
// also clears it.
func (i *Instance) HasEditor() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.core != nil && i.Info.HasEditor
}

// CreateView creates the plugin editor view and checks that it supports X11
// embedding. It must be called on the plugin's main thread and before
// AttachView.
func (i *Instance) CreateView() error {
	if i == nil {
		return closedError("create view")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("create view")
	}
	if err := i.core.CreateView(); err != nil {
		i.Info.HasEditor = false
		return err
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
	if i.core != nil {
		i.core.DestroyView()
	}
}

// ViewSize returns the size the plugin reports for its editor.
func (i *Instance) ViewSize() (width, height int, ok bool) {
	if i == nil {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0, 0, false
	}
	return i.core.ViewSize()
}

// ViewCanResize reports whether the plugin allows the user to resize the
// editor.
func (i *Instance) ViewCanResize() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.core != nil && i.core.ViewCanResize()
}

// CheckViewSize asks the plugin to adjust a requested editor size to the
// nearest size it supports.
func (i *Instance) CheckViewSize(width, height int) (int, int, bool) {
	if i == nil || width <= 0 || height <= 0 {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0, 0, false
	}
	return i.core.CheckViewSize(width, height)
}

// AttachView embeds the editor view into an X11 window. window is the X11
// Window ID (an XID), not a pointer.
func (i *Instance) AttachView(window uintptr) error {
	if i == nil {
		return closedError("attach view")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("attach view")
	}
	return i.core.AttachView(window)
}

// DetachView removes the editor view from its X11 parent without destroying
// it.
func (i *Instance) DetachView() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core != nil {
		i.core.DetachView()
	}
}

// OnViewSize tells the plugin that its platform view was resized.
func (i *Instance) OnViewSize(width, height int) error {
	if i == nil {
		return closedError("resize view")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("resize view")
	}
	return i.core.OnViewSize(width, height)
}

// SetViewFocus tells the plugin whether its editor has the input focus.
func (i *Instance) SetViewFocus(focused bool) {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core != nil {
		i.core.SetViewFocus(focused)
	}
}

// TakeViewResize returns and clears a size requested by the plugin through
// IPlugFrame::resizeView.
func (i *Instance) TakeViewResize() (width, height int, ok bool) {
	if i == nil {
		return 0, 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0, 0, false
	}
	return i.core.TakeViewResize()
}

// RunLoopFDs returns the file descriptors registered with the Linux IRunLoop
// by the plugin editor. The host polls them and calls DispatchRunLoopFD when
// one becomes readable. It returns nil when no descriptor is registered or
// the instance is closed.
func (i *Instance) RunLoopFDs() []int {
	if i == nil {
		return nil
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return nil
	}
	fds, ok := i.core.RunLoopFDs()
	if !ok || len(fds) == 0 {
		return nil
	}
	return fds
}

// DispatchRunLoopFD calls the IRunLoop handlers registered for fd.
func (i *Instance) DispatchRunLoopFD(fd int) {
	if i == nil || fd < 0 {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core != nil {
		i.core.DispatchRunLoopFD(fd)
	}
}

// PumpRunLoopTimers calls the IRunLoop timers whose interval elapsed.
func (i *Instance) PumpRunLoopTimers() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core != nil {
		i.core.PumpRunLoopTimers()
	}
}
