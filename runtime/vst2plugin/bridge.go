package vst2plugin

/*
#cgo LDFLAGS: -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"sync"
	"unsafe"
)

var pluginMap sync.Map

// Link makes sure the package and its C shim are linked into a c-shared
// library. The command package calls it from init.
func Link() {
	C.pw_vst2_link()
}

func registerPlugin(effect *C.AEffect, plugin *Plugin) {
	pluginMap.Store(uintptr(unsafe.Pointer(effect)), plugin)
}

func unregisterPlugin(effect *C.AEffect) {
	pluginMap.Delete(uintptr(unsafe.Pointer(effect)))
}

func lookupPlugin(effect *C.AEffect) *Plugin {
	if effect == nil {
		return nil
	}
	value, ok := pluginMap.Load(uintptr(unsafe.Pointer(effect)))
	if !ok {
		return nil
	}
	return value.(*Plugin)
}

func selfPath() (string, bool) {
	buf := make([]byte, 4096)
	if C.pw_vst2_self_path((*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf))) == 0 {
		return "", false
	}
	for index, c := range buf {
		if c == 0 {
			return string(buf[:index]), true
		}
	}
	return string(buf), true
}

func pointerFromUintptr(value uintptr) unsafe.Pointer {
	return C.pw_vst2_uintptr_to_ptr(C.uintptr_t(value))
}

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

//export plugwithVST2Main
func plugwithVST2Main(audioMaster unsafe.Pointer) (effect unsafe.Pointer) {
	defer func() {
		if recover() != nil {
			effect = nil
		}
	}()
	pointer := createPlugin(uintptr(audioMaster))
	return pointer
}

//export goVST2Dispatch
func goVST2Dispatch(effect *C.AEffect, opcode C.int32_t, index C.int32_t, value C.intptr_t, ptr unsafe.Pointer, opt C.float) C.int64_t {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return 0
	}
	return C.int64_t(plugin.dispatch(int32(opcode), int32(index), int64(value), ptr, float32(opt)))
}

//export goVST2ProcessFloat
func goVST2ProcessFloat(effect *C.AEffect, inputs **C.float, outputs **C.float, frames C.int32_t) {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			plugin.reportError("panic in float processing: %v", recovered)
		}
	}()
	plugin.processFloatPointers(inputs, outputs, int(frames))
}

//export goVST2ProcessDouble
func goVST2ProcessDouble(effect *C.AEffect, inputs **C.double, outputs **C.double, frames C.int32_t) {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			plugin.reportError("panic in double processing: %v", recovered)
		}
	}()
	plugin.processDoublePointers(inputs, outputs, int(frames))
}

//export goVST2SetParameter
func goVST2SetParameter(effect *C.AEffect, index C.int32_t, parameter C.float) {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return
	}
	plugin.setParam(int32(index), float32(parameter))
}

//export goVST2GetParameter
func goVST2GetParameter(effect *C.AEffect, index C.int32_t) C.float {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return 0
	}
	return C.float(plugin.getParam(int32(index)))
}
