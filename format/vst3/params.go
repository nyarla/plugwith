package vst3

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import "unsafe"

// ParameterCount returns the number of parameters exposed by the edit
// controller. It returns 0 when the instance has no controller.
func (i *Instance) ParameterCount() int {
	if i == nil || i.handle == nil {
		return 0
	}
	return int(C.pw_vst3_instance_param_count(i.handle))
}

// Parameter returns the information and current normalized value of one
// parameter. The parameter index is the controller index, not the stable
// parameter ID. The second result is false when the index is out of range.
func (i *Instance) Parameter(index int) (Parameter, bool) {
	var parameter Parameter
	if i == nil || i.handle == nil || index < 0 {
		return parameter, false
	}
	var info C.pw_vst3_param_info
	if C.pw_vst3_instance_param_info(i.handle, C.int32_t(index), &info) == 0 {
		return parameter, false
	}
	parameter = Parameter{
		Index:        index,
		ID:           uint32(info.id),
		Name:         C.GoString(&info.name[0]),
		ShortName:    C.GoString(&info.short_name[0]),
		Unit:         C.GoString(&info.unit[0]),
		StepCount:    int32(info.step_count),
		DefaultValue: float64(info.default_normalized),
		Flags:        int32(info.flags),
		FlagNames:    parameterFlagNames(int32(info.flags)),
	}
	if value, ok := i.ParameterValue(parameter.ID); ok {
		parameter.Value = value
		parameter.Display = i.ParameterString(parameter.ID, value)
	}
	return parameter, true
}

// ParameterValue returns the current normalized value of a parameter.
func (i *Instance) ParameterValue(id uint32) (float64, bool) {
	if i == nil || i.handle == nil {
		return 0, false
	}
	var value C.double
	if C.pw_vst3_instance_param_value(i.handle, C.uint32_t(id), &value) == 0 {
		return 0, false
	}
	return float64(value), true
}

// SetParameterValue sets a parameter using its normalized value. The value is
// queued for the next process call so the audio processor observes it as a
// host automation change. It must run on the instance's main thread.
func (i *Instance) SetParameterValue(id uint32, value float64) bool {
	if i == nil || i.handle == nil {
		return false
	}
	return C.pw_vst3_instance_param_set(i.handle, C.uint32_t(id), C.double(value)) != 0
}

// ParameterString formats a normalized parameter value using the edit
// controller's display conversion.
func (i *Instance) ParameterString(id uint32, value float64) string {
	if i == nil || i.handle == nil {
		return ""
	}
	buf := make([]byte, 256)
	if C.pw_vst3_instance_param_to_string(i.handle, C.uint32_t(id), C.double(value),
		(*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf))) == 0 {
		return ""
	}
	for idx, c := range buf {
		if c == 0 {
			return string(buf[:idx])
		}
	}
	return string(buf)
}
