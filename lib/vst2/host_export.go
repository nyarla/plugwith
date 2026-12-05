package vst2

/*
#include "shim.h"
*/
import "C"

import (
	"log"
	"sync"
	"unsafe"

	"github.com/nyarla/plugwith/internal/panicguard"
)

const (
	// hostVersion is the VST version reported when a plugin asks during
	// VSTPluginMain, before its pointer is known to the callback registry.
	hostVersion = 2400
)

// callbacks maps an AEffect pointer to the host callback of its instance. The
// registry is keyed by the pointer, so a VST2 entry point that returns the same
// pointer for two instances is not supported: the second registration replaces
// the first, and closing either instance removes the entry.
var callbacks = struct {
	sync.RWMutex
	mapping map[unsafe.Pointer]HostCallbackFunc
}{
	mapping: make(map[unsafe.Pointer]HostCallbackFunc),
}

//export plugwithHostCallbackBridge
func plugwithHostCallbackBridge(plugin *C.CPlugin, opcode int32, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
	// A panic must never cross the cgo boundary. A misbehaving host callback
	// is reported as "not supported" instead of aborting the process.
	return panicguard.Value("plugwithHostCallbackBridge", func(message string) {
		log.Print(message)
	}, func() int64 {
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
	})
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
