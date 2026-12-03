package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"unsafe"
)

// Parameter flags from clap/ext/params.h.
const (
	ParamIsStepped     uint32 = 1 << 0
	ParamIsPeriodic    uint32 = 1 << 1
	ParamIsHidden      uint32 = 1 << 2
	ParamIsReadonly    uint32 = 1 << 3
	ParamIsBypass      uint32 = 1 << 4
	ParamIsAutomatable uint32 = 1 << 5
	ParamIsEnum        uint32 = 1 << 16
)

// ParamInfo describes one CLAP parameter. Values are plain values in the
// [Min, Max] range.
type ParamInfo struct {
	ID      uint32
	Flags   uint32
	Min     float64
	Max     float64
	Default float64
	Name    string
	Module  string
}

// Stepped reports whether the parameter only accepts integer values.
func (p ParamInfo) Stepped() bool { return p.Flags&ParamIsStepped != 0 }

// ReadOnly reports whether the host may change the parameter.
func (p ParamInfo) ReadOnly() bool { return p.Flags&ParamIsReadonly != 0 }

// Automatable reports whether the parameter exposes automation.
func (p ParamInfo) Automatable() bool { return p.Flags&ParamIsAutomatable != 0 }

// IsBypass reports whether the parameter is the plugin bypass switch.
func (p ParamInfo) IsBypass() bool { return p.Flags&ParamIsBypass != 0 }

// ParameterCount returns the number of parameters exposed by clap.params.
func (i *Instance) ParameterCount() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0
	}
	return int(C.pw_plugin_param_count(i.plugin))
}

// ParameterInfo returns the descriptor of one parameter.
func (i *Instance) ParameterInfo(index int) (ParamInfo, bool) {
	if index < 0 {
		return ParamInfo{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return ParamInfo{}, false
	}
	var info C.pw_clap_param_info
	if !C.pw_plugin_param_info(i.plugin, C.uint32_t(index), &info) {
		return ParamInfo{}, false
	}
	return ParamInfo{
		ID:      uint32(info.id),
		Flags:   uint32(info.flags),
		Min:     float64(info.min_value),
		Max:     float64(info.max_value),
		Default: float64(info.default_value),
		Name:    C.GoString(&info.name[0]),
		Module:  C.GoString(&info.module[0]),
	}, true
}

// ParameterValue returns the current plain value of a parameter.
func (i *Instance) ParameterValue(id uint32) (float64, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0, false
	}
	var value C.double
	if !C.pw_plugin_param_get_value(i.plugin, C.clap_id(id), &value) {
		return 0, false
	}
	return float64(value), true
}

// ParameterText formats a plain parameter value using the plugin's
// value_to_text implementation.
func (i *Instance) ParameterText(id uint32, value float64) string {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return ""
	}
	buf := make([]byte, 256)
	if !C.pw_plugin_param_value_to_text(i.plugin, C.clap_id(id), C.double(value),
		(*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf))) {
		return ""
	}
	for idx, c := range buf {
		if c == 0 {
			return string(buf[:idx])
		}
	}
	return string(buf)
}
