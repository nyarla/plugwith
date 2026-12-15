package pluginhost

import (
	"github.com/nyarla/plugwith/internal/reactivate"
)

// reactivation describes one deactivate/re-activate cycle. SetSettings rolls
// both the sample rate and block size so a failed activation can restore the
// previous setup exactly once.
type reactivation struct {
	format      string
	oldRate     float64
	oldBlock    int
	newRate     float64
	newBlock    int
	deactivate  func()
	setSettings func(rate float64, block int)
	activate    func() error
	fail        func(error)
	logf        func(format string, args ...any)
}

// reconfigureActive adapts the pluginhost plan to the shared reactivation
// helper used by both the wrappers and the JACK runtimes (X-09).
func reconfigureActive(r reactivation) {
	reactivate.Run(reactivate.Plan{
		Format:      r.format,
		OldRate:     r.oldRate,
		OldBlock:    r.oldBlock,
		NewRate:     r.newRate,
		NewBlock:    r.newBlock,
		Deactivate:  r.deactivate,
		SetSettings: r.setSettings,
		Activate:    r.activate,
		Fail:        r.fail,
		Logf:        r.logf,
	})
}

// convertMIDIEvents clamps negative frames and drops empty events while
// converting the wrapper's generic MIDI events to a format-specific type.
func convertMIDIEvents[T any](events []MIDIEvent, convert func(frame uint32, data []byte) T) []T {
	if len(events) == 0 {
		return nil
	}
	out := make([]T, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		frame := event.Frame
		if frame < 0 {
			frame = 0
		}
		out = append(out, convert(uint32(frame), event.Data))
	}
	return out
}
