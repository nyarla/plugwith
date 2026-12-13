package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/include
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"math"
	"unsafe"
)

// VST3 parameter flags from ParameterInfo::ParameterFlags.
const (
	ParameterCanAutomate   int32 = 1 << 0
	ParameterReadOnly      int32 = 1 << 1
	ParameterWrapAround    int32 = 1 << 2
	ParameterIsList        int32 = 1 << 3
	ParameterHidden        int32 = 1 << 4
	ParameterProgramChange int32 = 1 << 15
	ParameterIsBypass      int32 = 1 << 16
)

// IComponentHandler::restartComponent flags.
const (
	RestartReloadComponent            int32 = 1 << 0
	RestartIOChanged                  int32 = 1 << 1
	RestartParamValuesChanged         int32 = 1 << 2
	RestartLatencyChanged             int32 = 1 << 3
	RestartParamTitlesChanged         int32 = 1 << 4
	RestartMIDICCAssignmentChanged    int32 = 1 << 5
	RestartNoteExpressionChanged      int32 = 1 << 6
	RestartIOTitlesChanged            int32 = 1 << 7
	RestartPrefetchableSupportChanged int32 = 1 << 8
	RestartRoutingInfoChanged         int32 = 1 << 9
	RestartKeyswitchChanged           int32 = 1 << 10
	RestartParamIDMappingChanged      int32 = 1 << 11
)

// Parameter describes one parameter of the edit controller.
type Parameter struct {
	// Index is the controller index, not the stable parameter ID.
	Index     int
	ID        uint32
	Name      string
	ShortName string
	Unit      string
	// Value is the normalized value in [0, 1] read when Parameter was
	// called. Plain and Display are not part of the descriptor; use
	// ParameterString for a value-specific display string.
	Value        float64
	StepCount    int32
	DefaultValue float64
	Flags        int32
	// UnitID is the IUnitInfo unit the parameter belongs to. It is used to
	// associate a program change parameter with a program list.
	UnitID int32
}

// CanAutomate reports whether the parameter can be automated.
func (p Parameter) CanAutomate() bool { return p.Flags&ParameterCanAutomate != 0 }

// ReadOnly reports whether the parameter can only be changed by the plugin.
func (p Parameter) ReadOnly() bool { return p.Flags&ParameterReadOnly != 0 }

// WrapAround reports whether out-of-range values wrap around.
func (p Parameter) WrapAround() bool { return p.Flags&ParameterWrapAround != 0 }

// IsList reports whether the parameter should be displayed as a list.
func (p Parameter) IsList() bool { return p.Flags&ParameterIsList != 0 }

// IsHidden reports whether the parameter is hidden from the host.
func (p Parameter) IsHidden() bool { return p.Flags&ParameterHidden != 0 }

// IsProgramChange reports whether the parameter is a program change.
func (p Parameter) IsProgramChange() bool { return p.Flags&ParameterProgramChange != 0 }

// IsBypass reports whether the parameter is the plugin bypass switch.
func (p Parameter) IsBypass() bool { return p.Flags&ParameterIsBypass != 0 }

// FlagNames returns the names of the set parameter flags.
func (p Parameter) FlagNames() []string {
	var names []string
	table := []struct {
		flag int32
		name string
	}{
		{ParameterCanAutomate, "canAutomate"},
		{ParameterReadOnly, "readOnly"},
		{ParameterWrapAround, "wrapAround"},
		{ParameterIsList, "list"},
		{ParameterHidden, "hidden"},
		{ParameterProgramChange, "programChange"},
		{ParameterIsBypass, "bypass"},
	}
	for _, entry := range table {
		if p.Flags&entry.flag != 0 {
			names = append(names, entry.name)
		}
	}
	return names
}

// ParameterCount returns the number of parameters exposed by the edit
// controller. It returns 0 when the instance has no controller.
func (i *Instance) ParameterCount() int {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0
	}
	count := int(C.pwvst3_instance_parameter_count(i.ptr))
	if count < 0 {
		return 0
	}
	return count
}

// Parameter returns the descriptor and current normalized value of one
// parameter. The second result is false when the index is out of range or the
// instance is closed.
func (i *Instance) Parameter(index int) (Parameter, bool) {
	if i == nil || index < 0 {
		return Parameter{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return Parameter{}, false
	}
	var info C.pwvst3_parameter_info
	if C.pwvst3_instance_parameter_info(i.ptr, C.int32_t(index), &info) == 0 {
		return Parameter{}, false
	}
	parameter := Parameter{
		Index:        index,
		ID:           uint32(info.id),
		Name:         C.GoString(&info.name[0]),
		ShortName:    C.GoString(&info.short_name[0]),
		Unit:         C.GoString(&info.unit[0]),
		StepCount:    int32(info.step_count),
		DefaultValue: float64(info.default_normalized),
		Flags:        int32(info.flags),
		UnitID:       int32(info.unit_id),
	}
	if value, ok := i.parameterValueLocked(parameter.ID); ok {
		parameter.Value = value
	}
	return parameter, true
}

// ParameterByID returns the descriptor with the stable parameter ID.
func (i *Instance) ParameterByID(id uint32) (Parameter, bool) {
	count := i.ParameterCount()
	for index := 0; index < count; index++ {
		parameter, ok := i.Parameter(index)
		if ok && parameter.ID == id {
			return parameter, true
		}
	}
	return Parameter{}, false
}

// ParameterValue returns the current normalized value of a parameter.
func (i *Instance) ParameterValue(id uint32) (float64, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, false
	}
	return i.parameterValueLocked(id)
}

func (i *Instance) parameterValueLocked(id uint32) (float64, bool) {
	var value C.double
	if C.pwvst3_instance_parameter_value(i.ptr, C.uint32_t(id), &value) == 0 {
		return 0, false
	}
	return float64(value), true
}

// SetParameterValue sets a parameter using its normalized value. The value is
// clamped to [0, 1] and queued for the next process call so the audio
// processor observes it as host automation. It should run on the instance's
// main thread.
//
// The return value reports whether the host accepted the request: false means
// the ID is unknown, the parameter is read-only, or the instance is closed.
// Once true is returned the value has been queued even if the plugin's
// IEditController::setParamNormalized returns a non-OK result; that plugin
// result is intentionally not exposed by this boolean API.
func (i *Instance) SetParameterValue(id uint32, value float64) bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return false
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	return C.pwvst3_instance_parameter_set(i.ptr, C.uint32_t(id), C.double(value)) != 0
}

// ParameterToPlain converts a normalized value to the plugin's plain unit.
func (i *Instance) ParameterToPlain(id uint32, normalized float64) (float64, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, false
	}
	var plain C.double
	if C.pwvst3_instance_parameter_to_plain(i.ptr, C.uint32_t(id), C.double(normalized), &plain) == 0 {
		return 0, false
	}
	return float64(plain), true
}

// ParameterFromPlain converts a plain value to the normalized range.
func (i *Instance) ParameterFromPlain(id uint32, plain float64) (float64, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return 0, false
	}
	var normalized C.double
	if C.pwvst3_instance_parameter_from_plain(i.ptr, C.uint32_t(id), C.double(plain), &normalized) == 0 {
		return 0, false
	}
	return float64(normalized), true
}

// ParameterString formats a normalized parameter value using the edit
// controller's display conversion.
func (i *Instance) ParameterString(id uint32, value float64) string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.closed || i.ptr == nil {
		return ""
	}
	buf := make([]byte, 512)
	if C.pwvst3_instance_parameter_string(i.ptr, C.uint32_t(id), C.double(value),
		(*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf))) == 0 {
		return ""
	}
	for index, b := range buf {
		if b == 0 {
			return string(buf[:index])
		}
	}
	return string(buf)
}
