package clap

import core "github.com/nyarla/plugwith/lib/clap"

// HasState reports whether the plugin implements the clap.state extension.
func (i *Instance) HasState() bool {
	if i == nil || i.core == nil {
		return false
	}
	return i.core.HasState()
}

// State saves the plugin state through clap.state. It returns an error when
// the plugin has no state extension or rejects the save.
func (i *Instance) State() ([]byte, error) {
	if i == nil || i.core == nil {
		return nil, &core.Error{Op: "save state", Message: "closed", Kind: core.ErrClosed}
	}
	return i.core.StateData()
}

// SetState restores plugin state through clap.state. A nil or empty slice is
// passed to the plugin as a zero-length stream. The instance must not be
// processing while this runs.
func (i *Instance) SetState(data []byte) error {
	if i == nil || i.core == nil {
		return &core.Error{Op: "load state", Message: "closed", Kind: core.ErrClosed}
	}
	if err := i.core.SetStateData(data); err != nil {
		return err
	}
	i.core.ClearPendingParameters()
	return nil
}
