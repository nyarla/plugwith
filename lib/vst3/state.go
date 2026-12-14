package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import "unsafe"

// State is the complete host-visible state of an instance. Component is the
// IComponent state and Controller is the IEditController state. Either half
// may be empty when the plugin has no controller or returns kNotImplemented.
type State struct {
	Component  []byte
	Controller []byte
}

// State reads both halves of the plugin state. It stops at the first error so
// a caller can report which side failed.
func (i *Instance) State() (State, error) {
	component, err := i.ComponentState()
	if err != nil {
		return State{}, err
	}
	if !i.HasController() {
		return State{Component: component}, nil
	}
	controller, err := i.ControllerState()
	if err != nil {
		return State{}, err
	}
	return State{Component: component, Controller: controller}, nil
}

// SetState restores both halves of the plugin state. The component is
// restored first, then the controller. If no controller exists the controller
// half is ignored. A restore invalidates automation queued before it, so a
// failed restore also discards that automation instead of letting it reach
// the component on the next process call. The half setters keep their own
// contract and do not clear the queue.
func (i *Instance) SetState(state State) error {
	defer i.ClearPendingParameters()
	if err := i.SetComponentState(state.Component); err != nil {
		return err
	}
	if len(state.Controller) == 0 && !i.HasController() {
		return nil
	}
	if err := i.SetControllerState(state.Controller); err != nil {
		return err
	}
	return nil
}

// ComponentState returns the IComponent state as a byte copy. A plugin that
// returns kNotImplemented is treated as having no state and yields an empty
// byte slice.
func (i *Instance) ComponentState() ([]byte, error) {
	if i == nil {
		return nil, &Error{Op: "component state", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil, &Error{Op: "component state", Message: "closed", Kind: ErrClosed}
	}
	var data *C.uint8_t
	var size C.int32_t
	var outErr *C.char
	if C.pwvst3_instance_get_component_state(i.ptr, &data, &size, &outErr) == 0 {
		return nil, withPath(takeCStringError(outErr, "failed to read component state"), i.path, "component state")
	}
	return copyCData(data, size), nil
}

// SetComponentState restores the IComponent state. An empty slice calls the
// plugin with an empty stream.
func (i *Instance) SetComponentState(data []byte) error {
	if i == nil {
		return &Error{Op: "set component state", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return &Error{Op: "set component state", Message: "closed", Kind: ErrClosed}
	}
	return i.setCState(data, false)
}

// ControllerState returns the IEditController state as a byte copy.
func (i *Instance) ControllerState() ([]byte, error) {
	if i == nil {
		return nil, &Error{Op: "controller state", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return nil, &Error{Op: "controller state", Message: "closed", Kind: ErrClosed}
	}
	var data *C.uint8_t
	var size C.int32_t
	var outErr *C.char
	if C.pwvst3_instance_get_controller_state(i.ptr, &data, &size, &outErr) == 0 {
		return nil, withPath(takeCStringError(outErr, "failed to read controller state"), i.path, "controller state")
	}
	return copyCData(data, size), nil
}

// SetControllerState restores the IEditController state.
func (i *Instance) SetControllerState(data []byte) error {
	if i == nil {
		return &Error{Op: "set controller state", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return &Error{Op: "set controller state", Message: "closed", Kind: ErrClosed}
	}
	return i.setCState(data, true)
}

func (i *Instance) setCState(data []byte, controller bool) error {
	var ptr *C.uint8_t
	if len(data) > 0 {
		ptr = (*C.uint8_t)(unsafe.Pointer(&data[0]))
	}
	var outErr *C.char
	var ok C.int
	if controller {
		ok = C.pwvst3_instance_set_controller_state(i.ptr, ptr, C.int32_t(len(data)), &outErr)
	} else {
		ok = C.pwvst3_instance_set_component_state(i.ptr, ptr, C.int32_t(len(data)), &outErr)
	}
	if ok == 0 {
		op := "set component state"
		if controller {
			op = "set controller state"
		}
		return withPath(takeCStringError(outErr, "failed to write state"), i.path, op)
	}
	return nil
}

func copyCData(data *C.uint8_t, size C.int32_t) []byte {
	if data == nil || size <= 0 {
		return []byte{}
	}
	defer C.free(unsafe.Pointer(data))
	out := C.GoBytes(unsafe.Pointer(data), C.int(size))
	return out
}
