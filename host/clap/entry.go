package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"
)

// pluginFactoryID is the factory that every CLAP plugin library is expected
// to provide (see clap/factory/plugin-factory.h).
const pluginFactoryID = "clap.plugin-factory"

// entry owns a loaded CLAP library and its entry point. The entry must be
// initialized before the factory is used and deinitialized before the
// library is unloaded.
type entry struct {
	handle unsafe.Pointer
	ptr    *C.clap_plugin_entry_t
	path   string

	initialized bool
}

// openEntry loads the shared library at path and locates its clap_entry
// symbol. It does not initialize the library yet.
func openEntry(path string) (*entry, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	handle := C.pw_dlopen(cpath)
	if handle == nil {
		return nil, fmt.Errorf("failed to load CLAP plugin %s", path)
	}
	ptr := C.pw_entry_from_handle(handle)
	if ptr == nil {
		C.pw_dlclose(handle)
		return nil, fmt.Errorf("%s: missing clap_entry symbol", path)
	}
	return &entry{handle: handle, ptr: ptr, path: path}, nil
}

// version returns the CLAP version the library was built against.
func (e *entry) version() Version {
	v := e.ptr.clap_version
	return Version{
		Major:    uint32(v.major),
		Minor:    uint32(v.minor),
		Revision: uint32(v.revision),
	}
}

// init initializes the library. The plugin path is what the plugin sees in
// the entry's init callback.
func (e *entry) init() error {
	cpath := C.CString(e.path)
	defer C.free(unsafe.Pointer(cpath))

	if C.pw_entry_init(e.ptr, cpath) == 0 {
		return errors.New("clap_entry init failed")
	}
	e.initialized = true
	return nil
}

// close deinitializes the library and unloads it. It is safe to call more
// than once, and safe to call after a failed init.
func (e *entry) close() {
	if e.initialized {
		C.pw_entry_deinit(e.ptr)
		e.initialized = false
	}
	if e.handle != nil {
		C.pw_dlclose(e.handle)
		e.handle = nil
	}
}

// factory returns the plugin factory of the library.
func (e *entry) factory() (*pluginFactory, error) {
	cid := C.CString(pluginFactoryID)
	defer C.free(unsafe.Pointer(cid))

	ptr := C.pw_entry_factory(e.ptr, cid)
	if ptr == nil {
		return nil, fmt.Errorf("plugin does not provide the %s factory", pluginFactoryID)
	}
	return &pluginFactory{ptr: ptr}, nil
}
