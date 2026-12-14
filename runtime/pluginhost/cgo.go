package pluginhost

/*
#include <stdint.h>
#include <stdlib.h>

static void* pw_uintptr_to_ptr(uintptr_t value) {
	return (void*)value;
}
*/
import "C"

import "unsafe"

func pointerFromUintptr(value uintptr) unsafe.Pointer {
	return C.pw_uintptr_to_ptr(C.uintptr_t(value))
}

// Getenv reads the process environment through libc instead of the Go
// runtime's cached environment. A Go c-shared library loaded into an already
// running Go process can otherwise miss variables changed by os.Setenv or
// setenv in the host. Both wrappers use this helper so VST2 and VST3 see the
// same environment (X-28).
func Getenv(name string) string {
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	value := C.getenv(cname)
	if value == nil {
		return ""
	}
	return C.GoString(value)
}
