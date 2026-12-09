package vst3

import (
	core "github.com/nyarla/plugwith/lib/vst3"
)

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
// controller. The instance must not be processing while this runs.
func (i *Instance) SetState(state State) error {
	if i == nil {
		return closedError("set state")
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.core == nil {
		return closedError("set state")
	}
	return i.core.SetState(core.State{
		Component:  state.Component,
		Controller: state.Controller,
	})
}
