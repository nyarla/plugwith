package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"unsafe"
)

// MaxStateSize is the largest plugin state this package will load or save.
// It protects the host from a plugin that reports an unbounded stream.
const MaxStateSize = 64 << 20

// State is the opaque plugin state returned by clap.state.
type State struct {
	Data []byte
}

// HasState reports whether the plugin implements the clap.state extension.
func (i *Instance) HasState() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.plugin != nil && !i.closed && C.pwclap_plugin_has_state(i.plugin) != 0
}

// State saves the plugin state through clap.state. It returns ErrUnsupported
// when the plugin has no state extension.
func (i *Instance) State() (State, error) {
	data, err := i.StateData()
	if err != nil {
		return State{}, err
	}
	return State{Data: data}, nil
}

// StateData is State without the wrapper.
func (i *Instance) StateData() ([]byte, error) {
	if i == nil {
		return nil, &Error{Op: "save state", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return nil, &Error{Op: "save state", Message: "closed", Kind: ErrClosed}
	}
	if C.pwclap_plugin_has_state(i.plugin) == 0 {
		return nil, &Error{Op: "save state", Message: "plugin has no clap.state extension", Kind: ErrUnsupported}
	}
	var data *C.uint8_t
	var size C.size_t
	if C.pwclap_plugin_state_save(i.plugin, &data, &size) == 0 {
		return nil, &Error{Op: "save state", Message: "plugin rejected the state save"}
	}
	if data == nil {
		return nil, &Error{Op: "save state", Message: "plugin returned an empty state buffer"}
	}
	defer C.free(unsafe.Pointer(data))
	if uint64(size) > MaxStateSize {
		return nil, &Error{Op: "save state", Message: "plugin state exceeds the size limit"}
	}
	if size == 0 {
		return []byte{}, nil
	}
	return C.GoBytes(unsafe.Pointer(data), C.int(size)), nil
}

// SetState restores plugin state through clap.state.
func (i *Instance) SetState(state State) error {
	return i.SetStateData(state.Data)
}

// SetStateData is SetState without the wrapper. A nil or empty slice is passed
// to the plugin as a zero-length stream.
func (i *Instance) SetStateData(data []byte) error {
	if i == nil {
		return &Error{Op: "load state", Message: "nil instance", Kind: ErrClosed}
	}
	if len(data) > MaxStateSize {
		return &Error{Op: "load state", Message: "plugin state exceeds the size limit"}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return &Error{Op: "load state", Message: "closed", Kind: ErrClosed}
	}
	if C.pwclap_plugin_has_state(i.plugin) == 0 {
		return &Error{Op: "load state", Message: "plugin has no clap.state extension", Kind: ErrUnsupported}
	}
	var ptr *C.uint8_t
	if len(data) > 0 {
		ptr = (*C.uint8_t)(unsafe.Pointer(&data[0]))
	}
	if C.pwclap_plugin_state_load(i.plugin, ptr, C.size_t(len(data))) == 0 {
		return &Error{Op: "load state", Message: "plugin rejected the state load"}
	}
	return nil
}
