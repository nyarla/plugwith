package vst2plugin

import (
	"io"
	"log"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

type outputChangeHosted struct {
	pluginhost.Hosted
	changes []pluginhost.ParamChange
	taken   int
}

func (h *outputChangeHosted) NumParams() int { return 4 }

func (h *outputChangeHosted) ProcessFloat(int, [][]float32, [][]float32, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	return nil, nil
}

func (h *outputChangeHosted) ProcessDouble(int, [][]float64, [][]float64, []pluginhost.MIDIEvent) ([]pluginhost.MIDIEvent, error) {
	return nil, nil
}

func (h *outputChangeHosted) TakeOutputParameterChanges() []pluginhost.ParamChange {
	h.taken++
	changes := h.changes
	h.changes = nil
	return changes
}

func TestPluginDrainsOutputParameterChanges(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"float", "double"} {
		t.Run(mode, func(t *testing.T) {
			host := &outputChangeHosted{changes: []pluginhost.ParamChange{
				{Index: 1, Frame: 0, Value: 0.5},
				{Index: -1, Frame: 1, Value: 0.25},
				{Index: 9, Frame: 2, Value: 0.75},
			}}
			plugin := &Plugin{
				host:   host,
				active: true,
				logger: log.New(io.Discard, "", 0),
			}
			if mode == "float" {
				plugin.processFloatPointers(nil, nil, 64)
			} else {
				plugin.processDoublePointers(nil, nil, 64)
			}
			if host.taken != 1 {
				t.Errorf("TakeOutputParameterChanges calls = %d, want 1", host.taken)
			}
			if host.changes != nil {
				t.Errorf("output changes were not consumed: %+v", host.changes)
			}
		})
	}
}
