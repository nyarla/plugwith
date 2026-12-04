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
