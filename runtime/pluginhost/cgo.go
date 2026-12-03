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

func freeCPointer(ptr unsafe.Pointer) {
	if ptr != nil {
		C.free(ptr)
	}
}

func goBytes(ptr unsafe.Pointer, size int) []byte {
	if ptr == nil || size <= 0 {
		return nil
	}
	return C.GoBytes(ptr, C.int(size))
}

func pointerFromUintptr(value uintptr) unsafe.Pointer {
	return C.pw_uintptr_to_ptr(C.uintptr_t(value))
}
