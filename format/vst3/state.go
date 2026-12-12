package vst3

// State is the complete host-visible state of an open VST3 instance.
// Component is the IComponent state and Controller is the IEditController
// state. Either half may be empty when the plugin has no controller or the
// plugin returns kNotImplemented for that half.
type State struct {
	Component  []byte
	Controller []byte
}

// State reads the component and controller state. A plugin without a
// controller returns only the component half. The call is serialized with the
// instance mutex, so it must not be made from inside a process or editor
// callback of the same instance.
func (i *Instance) State() (State, error) {
	if i == nil {
		return State{}, closedError("state")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return State{}, closedError("state")
	}
	state, err := i.core.State()
	if err != nil {
		return State{}, err
	}
	return State{
		Component:  state.Component,
		Controller: state.Controller,
	}, nil
}

// SetState restores the component state first and then the controller state.
// A state that only contains a component half is valid for a plugin without a
// controller. An empty half is skipped: passing an empty stream to a plugin
// that implements state can make it reject the restore. The instance must not
// be processing while this runs.
func (i *Instance) SetState(state State) error {
	if i == nil {
		return closedError("set state")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("set state")
	}
	// A restore invalidates automation queued before it, including a restore
	// that fails halfway. Otherwise the queued values would be applied to the
	// component on the next process call and leave it inconsistent with the
	// controller state.
	defer i.core.ClearPendingParameters()
	if len(state.Component) > 0 {
		if err := i.core.SetComponentState(state.Component); err != nil {
			return err
		}
	}
	if len(state.Controller) > 0 {
		if err := i.core.SetControllerState(state.Controller); err != nil {
			return err
		}
	}
	return nil
}

// SetComponentState restores only the IComponent state. An empty slice is
// rejected by lib/vst3; callers that have no component state should skip the
// call instead of passing nil. Unlike SetState, this does not discard
// automation queued for the next process call; call ClearPendingParameters
// explicitly when the restored state replaces queued automation.
func (i *Instance) SetComponentState(data []byte) error {
	if i == nil {
		return closedError("set component state")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("set component state")
	}
	return i.core.SetComponentState(data)
}

// SetControllerState restores only the IEditController state. An empty slice
// is rejected by lib/vst3; callers that have no controller state should skip
// the call instead of passing nil. Unlike SetState, this does not discard
// automation queued for the next process call; call ClearPendingParameters
// explicitly when the restored state replaces queued automation.
func (i *Instance) SetControllerState(data []byte) error {
	if i == nil {
		return closedError("set controller state")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("set controller state")
	}
	return i.core.SetControllerState(data)
}

// ClearPendingParameters discards host automation queued for the next process
// call. It is used after restoring a state that replaces the queued values.
func (i *Instance) ClearPendingParameters() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core != nil {
		i.core.ClearPendingParameters()
	}
}
