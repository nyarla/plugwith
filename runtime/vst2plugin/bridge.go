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

	"github.com/nyarla/plugwith/internal/panicguard"
	"github.com/nyarla/plugwith/logging"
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

// reportExportPanic writes a recovered panic to the wrapper log. It does not
// call back into the plugin or take any plugin lock: the panic may have left
// code holding one, and the report must still be delivered.
func reportExportPanic() panicguard.Report {
	return func(message string) {
		logFallbackError(message)
	}
}

func pluginPanicReport(plugin *Plugin) panicguard.Report {
	if plugin == nil {
		return reportExportPanic()
	}
	return func(message string) {
		if plugin.logger == nil {
			logFallbackError(message)
			return
		}
		// The panic may have left plugin locks held, so write without taking
		// p.mu or entering report's deduplication path.
		plugin.logf(logging.LevelError, "%s", message)
	}
}

//export plugwithVST2Main
func plugwithVST2Main(audioMaster unsafe.Pointer) unsafe.Pointer {
	return panicguard.Value("plugwithVST2Main", reportExportPanic(), func() unsafe.Pointer {
		return createPlugin(uintptr(audioMaster))
	})
}

// dispatchWithRecovery is the testable core of goVST2Dispatch. Keeping the
// panic guard here means the cgo export is only pointer bookkeeping and the
// recovery path can be exercised without cgo in tests.
func dispatchWithRecovery(plugin *Plugin, opcode, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
	result := panicguard.Value("goVST2Dispatch", pluginPanicReport(plugin), func() int64 {
		return plugin.dispatch(opcode, index, value, ptr, opt)
	})
	// setChunk records a display change under p.mu; notify the host only
	// after dispatch returns so the callback can not re-enter the wrapper
	// while the lock is held (V2-07).
	plugin.flushPendingDisplay()
	return result
}

func processFloatWithRecovery(plugin *Plugin, inputs, outputs unsafe.Pointer, frames int) {
	panicguard.Void("goVST2ProcessFloat", pluginPanicReport(plugin), func() {
		plugin.processFloatRaw(inputs, outputs, frames)
	})
}

func processDoubleWithRecovery(plugin *Plugin, inputs, outputs unsafe.Pointer, frames int) {
	panicguard.Void("goVST2ProcessDouble", pluginPanicReport(plugin), func() {
		plugin.processDoubleRaw(inputs, outputs, frames)
	})
}

func setParameterWithRecovery(plugin *Plugin, index int32, value float32) {
	panicguard.Void("goVST2SetParameter", pluginPanicReport(plugin), func() {
		plugin.setParam(index, value)
	})
}

func getParameterWithRecovery(plugin *Plugin, index int32) float32 {
	return panicguard.Value("goVST2GetParameter", pluginPanicReport(plugin), func() float32 {
		return plugin.getParam(index)
	})
}

//export goVST2Dispatch
func goVST2Dispatch(effect *C.AEffect, opcode C.int32_t, index C.int32_t, value C.intptr_t, ptr unsafe.Pointer, opt C.float) C.int64_t {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return 0
	}
	return C.int64_t(dispatchWithRecovery(plugin, int32(opcode), int32(index), int64(value), ptr, float32(opt)))
}

//export goVST2ProcessFloat
func goVST2ProcessFloat(effect *C.AEffect, inputs **C.float, outputs **C.float, frames C.int32_t) {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return
	}
	processFloatWithRecovery(plugin, unsafe.Pointer(inputs), unsafe.Pointer(outputs), int(frames))
}

//export goVST2ProcessDouble
func goVST2ProcessDouble(effect *C.AEffect, inputs **C.double, outputs **C.double, frames C.int32_t) {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return
	}
	processDoubleWithRecovery(plugin, unsafe.Pointer(inputs), unsafe.Pointer(outputs), int(frames))
}

//export goVST2SetParameter
func goVST2SetParameter(effect *C.AEffect, index C.int32_t, parameter C.float) {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return
	}
	setParameterWithRecovery(plugin, int32(index), float32(parameter))
}

//export goVST2GetParameter
func goVST2GetParameter(effect *C.AEffect, index C.int32_t) C.float {
	plugin := lookupPlugin(effect)
	if plugin == nil {
		return 0
	}
	return C.float(getParameterWithRecovery(plugin, int32(index)))
}
