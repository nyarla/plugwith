package clap

// ParameterCount returns the number of parameters exposed by clap.params.
func (i *Instance) ParameterCount() int {
	if i == nil || i.core == nil {
		return 0
	}
	return i.core.ParameterCount()
}

// ParameterInfo returns the descriptor of one parameter.
func (i *Instance) ParameterInfo(index int) (ParamInfo, bool) {
	if i == nil || i.core == nil {
		return ParamInfo{}, false
	}
	return i.core.Parameter(index)
}

// ParameterValue returns the current plain value of a parameter.
func (i *Instance) ParameterValue(id uint32) (float64, bool) {
	if i == nil || i.core == nil {
		return 0, false
	}
	return i.core.ParameterValue(id)
}

// ParameterText formats a plain parameter value using the plugin's
// value_to_text implementation.
func (i *Instance) ParameterText(id uint32, value float64) string {
	if i == nil || i.core == nil {
		return ""
	}
	return i.core.ParameterText(id, value)
}

// PendingParameterCount returns the number of parameter changes queued for
// the next Process call. It is primarily useful to bound automation batches.
func (i *Instance) PendingParameterCount() int {
	if i == nil || i.core == nil {
		return 0
	}
	return i.core.PendingParameterCount()
}
