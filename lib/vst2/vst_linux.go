//go:build linux

package vst2

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"
)

// main is the VST2 entry point name on Linux.
const main = "VSTPluginMain"

// Open loads the VST2 shared library at path with the default options.
func Open(path string) (*VST, error) {
	return OpenWithOptions(path, OpenOptions{})
}

// OpenWithOptions loads the VST2 shared library at path. It never frees the
// pointer returned by dlerror(3); that is the difference from the upstream
// loader, which can corrupt the heap when dlopen or dlsym fails.
func OpenWithOptions(path string, opts OpenOptions) (*VST, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, &LoadError{Path: path, Op: "stat", Message: err.Error()}
	}
	st, err := os.Stat(absolute)
	if err != nil {
		return nil, &LoadError{Path: absolute, Op: "stat", Message: err.Error()}
	}
	if st.IsDir() {
		return nil, &LoadError{Path: absolute, Op: "dlopen", Message: "is a directory"}
	}

	cpath := C.CString(absolute)
	defer C.free(unsafe.Pointer(cpath))

	// Clear any error left over by earlier calls. dlerror is thread-local.
	C.dlerror()
	handle := C.dlopen(cpath, C.RTLD_LAZY)
	if handle == nil {
		return nil, &LoadError{Path: absolute, Op: "dlopen", Message: lastDLError()}
	}

	cname := C.CString(main)
	defer C.free(unsafe.Pointer(cname))

	C.dlerror()
	symbol := C.dlsym(handle, cname)
	if symbol == nil {
		message := lastDLError()
		_ = C.dlclose(handle)
		return nil, &LoadError{Path: absolute, Op: "dlsym", Message: message}
	}

	name := filepath.Base(absolute)
	name = name[:len(name)-len(filepath.Ext(name))]
	return &VST{
		main:       pluginMain(symbol),
		handle:     handle,
		path:       absolute,
		Name:       name,
		keepLoaded: opts.KeepLoaded,
	}, nil
}

func lastDLError() string {
	ptr := C.dlerror()
	if ptr == nil {
		return ""
	}
	// Do not free ptr: dlerror returns a pointer to thread-local storage.
	return C.GoString(ptr)
}

func closePluginLibrary(handle unsafe.Pointer) error {
	if handle == nil {
		return nil
	}
	if C.dlclose(handle) != 0 {
		return fmt.Errorf("%s", lastDLError())
	}
	return nil
}
