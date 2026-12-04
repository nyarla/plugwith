package vst2

/*
#include "shim.h"
*/
import "C"

import (
	"sync"
	"unsafe"
)

const (
	// hostVersion is the VST version reported when a plugin asks during
	// VSTPluginMain, before its pointer is known to the callback registry.
	hostVersion = 2400
)

var callbacks = struct {
	sync.RWMutex
	mapping map[unsafe.Pointer]HostCallbackFunc
}{
	mapping: make(map[unsafe.Pointer]HostCallbackFunc),
}

//export plugwithHostCallbackBridge
func plugwithHostCallbackBridge(plugin *C.CPlugin, opcode int32, index int32, value int64, ptr unsafe.Pointer, opt float32) (result int64) {
	// A panic must never cross the cgo boundary. A misbehaving host callback
	// is reported as "not supported" instead of aborting the process.
	defer func() {
		if recover() != nil {
			result = 0
		}
	}()

	key := unsafe.Pointer(plugin)
	callbacks.RLock()
	callback, ok := callbacks.mapping[key]
	callbacks.RUnlock()
	if !ok || callback == nil {
		if HostOpcode(opcode) == HostVersion {
			return hostVersion
		}
		return 0
	}
	return callback(HostOpcode(opcode), index, value, ptr, opt)
}

func registerCallback(plugin unsafe.Pointer, callback HostCallbackFunc) {
	callbacks.Lock()
	callbacks.mapping[plugin] = callback
	callbacks.Unlock()
}

func unregisterCallback(plugin unsafe.Pointer) {
	callbacks.Lock()
	delete(callbacks.mapping, plugin)
	callbacks.Unlock()
}

// callbackCount is used by tests to verify that Close removes its entry.
func callbackCount() int {
	callbacks.RLock()
	defer callbacks.RUnlock()
	return len(callbacks.mapping)
}
