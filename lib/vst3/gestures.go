package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

// BeginEditCount returns how many IComponentHandler::beginEdit calls the host
// has received. The wrapper's periodic main-thread service delivers inner
// plugin gestures even when no editor is open, so this counter lets a host
// verify the delivery without opening one (X-20).
func (i *Instance) BeginEditCount() int32 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0
	}
	return int32(C.pwvst3_instance_begin_edit_count(i.ptr))
}

// EndEditCount returns how many IComponentHandler::endEdit calls the host has
// received.
func (i *Instance) EndEditCount() int32 {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0
	}
	return int32(C.pwvst3_instance_end_edit_count(i.ptr))
}
