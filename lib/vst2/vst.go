package vst2

/*
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"sync"
	"unsafe"
)

// pluginMain is the VSTPluginMain entry point returned by dlsym/GetProcAddress.
type pluginMain C.EntryPoint

// OpenOptions controls how a VST2 library is loaded.
type OpenOptions struct {
	// KeepLoaded leaves the library mapped after VST.Close. The VST2 ABI has
	// no per-library shutdown callback, so only the dlclose is skipped. It is
	// intended for hosts that run until process exit and for plugins whose
	// helper threads are still running when the host closes them (X-22).
	KeepLoaded bool
}

// VST is a loaded VST2 module. It owns the dynamic library handle, while each
// Plugin owns one AEffect instance created by VST.Plugin.
//
// Close is idempotent. The library is unloaded only after every Plugin created
// by the VST has been closed; otherwise Close returns an error wrapping
// ErrPluginsOpen and keeps the library loaded. This makes it impossible for a
// concurrent Close to unload code that a Plugin still uses, which is undefined
// behaviour in VST2.
type VST struct {
	mu     sync.Mutex
	main   pluginMain
	handle unsafe.Pointer
	path   string
	closed bool
	live   int

	keepLoaded bool

	// Name is the human readable file name without the platform extension.
	Name string
}

// Path returns the absolute path passed to Open.
func (v *VST) Path() string {
	if v == nil {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.path
}

// Plugin creates a new plugin instance with the provided host callback. It
// does not call PlugOpen; Start does that, matching pipelined.dev/audio/vst2.
// A nil callback or a closed VST returns nil.
func (v *VST) Plugin(callback HostCallbackFunc) *Plugin {
	if v == nil || callback == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.main == nil {
		return nil
	}
	// The lock is held across the entry point call so that a concurrent
	// Close cannot unload the library while VSTPluginMain is running.
	//
	// The callback is registered only after the entry point returns. A host
	// callback invoked from VSTPluginMain therefore finds no user callback
	// and cannot re-enter VST.Plugin or VST.Close while v.mu is held. Keep
	// this order if the bridge ever reports host state during instantiation.
	p := (*C.CPlugin)(C.plugwithLoadPluginHostBridge(v.main))
	if p == nil {
		return nil
	}
	registerCallback(unsafe.Pointer(p), callback)
	v.live++
	return &Plugin{
		p:        p,
		callback: callback,
		owner:    v,
	}
}

// releaseInstance drops one open plugin instance from the VST's bookkeeping.
// It is called once per Plugin, when the plugin is closed.
func (v *VST) releaseInstance() {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.live > 0 {
		v.live--
	}
}

// Close unloads the shared library. It is safe to call more than once. When
// plugins created by the VST are still open, Close does not unload the library
// and returns an error wrapping ErrPluginsOpen; close the plugins and call
// Close again. A plugin that is never closed keeps the library loaded, so
// Close keeps returning that error until the instance is closed. A VST loaded
// with OpenOptions.KeepLoaded leaves the library mapped and returns nil.
func (v *VST) Close() error {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	if v.live > 0 {
		return fmt.Errorf("vst2: close %s: %w", v.path, ErrPluginsOpen)
	}
	v.closed = true
	if v.handle == nil {
		v.main = nil
		return nil
	}
	handle := v.handle
	v.handle = nil
	v.main = nil
	if v.keepLoaded {
		return nil
	}
	if err := closePluginLibrary(handle); err != nil {
		return &LoadError{Path: v.path, Op: "dlclose", Message: fmt.Sprint(err)}
	}
	return nil
}
