package vst3

import (
	core "github.com/nyarla/plugwith/lib/vst3"
)

// parameterFromCore converts one lib/vst3 parameter into the richer format
// vst3 shape. The instance is used to query the plain value and the display
// string that the edit controller would show; both calls are only valid while
// the instance is open.
func parameterFromCore(inst *core.Instance, parameter core.Parameter) Parameter {
	out := Parameter{
		Index:        parameter.Index,
		ID:           parameter.ID,
		Name:         parameter.Name,
		ShortName:    parameter.ShortName,
		Unit:         parameter.Unit,
		Value:        parameter.Value,
		StepCount:    parameter.StepCount,
		DefaultValue: parameter.DefaultValue,
		Flags:        parameter.Flags,
		FlagNames:    parameter.FlagNames(),
	}
	if plain, ok := inst.ParameterToPlain(parameter.ID, parameter.Value); ok {
		out.Plain = plain
	}
	out.Display = inst.ParameterString(parameter.ID, parameter.Value)
	return out
}

// parametersFromCore converts a full parameter list. Instances describe at
// most lib/vst3.MaxParameters parameters, so the allocation is already
// bounded.
func parametersFromCore(inst *core.Instance, parameters []core.Parameter) []Parameter {
	if len(parameters) == 0 {
		return nil
	}
	out := make([]Parameter, 0, len(parameters))
	for _, parameter := range parameters {
		out = append(out, parameterFromCore(inst, parameter))
	}
	return out
}

// CanAutomate reports whether the parameter can be automated.
func (p Parameter) CanAutomate() bool {
	return core.Parameter{Flags: p.Flags}.CanAutomate()
}

// ReadOnly reports whether the parameter can only be changed by the plugin.
func (p Parameter) ReadOnly() bool {
	return core.Parameter{Flags: p.Flags}.ReadOnly()
}

// WrapAround reports whether out-of-range values wrap around.
func (p Parameter) WrapAround() bool {
	return core.Parameter{Flags: p.Flags}.WrapAround()
}

// IsList reports whether the parameter should be displayed as a list.
func (p Parameter) IsList() bool {
	return core.Parameter{Flags: p.Flags}.IsList()
}

// IsHidden reports whether the parameter is hidden from the host.
func (p Parameter) IsHidden() bool {
	return core.Parameter{Flags: p.Flags}.IsHidden()
}

// IsProgramChange reports whether the parameter is a program change.
func (p Parameter) IsProgramChange() bool {
	return core.Parameter{Flags: p.Flags}.IsProgramChange()
}

// IsBypass reports whether the parameter is the plugin bypass switch.
func (p Parameter) IsBypass() bool {
	return core.Parameter{Flags: p.Flags}.IsBypass()
}

// ParameterCount returns the number of parameters exposed by the edit
// controller. It returns 0 when the instance has no controller or is closed.
func (i *Instance) ParameterCount() int {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0
	}
	return i.core.ParameterCount()
}

// Parameter returns the information and current normalized value of one
// parameter. The parameter index is the controller index, not the stable
// parameter ID. Plain and Display are the plugin's unit value and display
// string for the current value. The second result is false when the index is
// out of range or the instance is closed.
func (i *Instance) Parameter(index int) (Parameter, bool) {
	if i == nil || index < 0 {
		return Parameter{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return Parameter{}, false
	}
	parameter, ok := i.core.Parameter(index)
	if !ok {
		return Parameter{}, false
	}
	return parameterFromCore(i.core, parameter), true
}

// ParameterValue returns the current normalized value of a parameter.
func (i *Instance) ParameterValue(id uint32) (float64, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return 0, false
	}
	return i.core.ParameterValue(id)
}

// SetParameterValue sets a parameter using its normalized value. The value is
// clamped to [0, 1] and queued for the next process call so the audio
// processor observes it as host automation. It must run on the instance's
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
	if i.core == nil {
		return false
	}
	return i.core.SetParameterValue(id, value)
}

// ParameterString formats a normalized parameter value using the edit
// controller's display conversion.
func (i *Instance) ParameterString(id uint32, value float64) string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return ""
	}
	return i.core.ParameterString(id, value)
}

// IComponentHandler::restartComponent flags from
// pluginterfaces/vst/ivsteditcontroller.h. They are aliases of the lib/vst3
// values so hosts and adapters can compare the flag word without importing
// the library package.
const (
	RestartReloadComponent            = core.RestartReloadComponent
	RestartIOChanged                  = core.RestartIOChanged
	RestartParamValuesChanged         = core.RestartParamValuesChanged
	RestartLatencyChanged             = core.RestartLatencyChanged
	RestartParamTitlesChanged         = core.RestartParamTitlesChanged
	RestartMIDICCAssignmentChanged    = core.RestartMIDICCAssignmentChanged
	RestartNoteExpressionChanged      = core.RestartNoteExpressionChanged
	RestartIOTitlesChanged            = core.RestartIOTitlesChanged
	RestartPrefetchableSupportChanged = core.RestartPrefetchableSupportChanged
	RestartRoutingInfoChanged         = core.RestartRoutingInfoChanged
	RestartKeyswitchChanged           = core.RestartKeyswitchChanged
	RestartParamIDMappingChanged      = core.RestartParamIDMappingChanged
)
