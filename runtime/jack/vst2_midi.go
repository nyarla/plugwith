package jack

import (
	"github.com/nyarla/plugwith/internal/midi"
	"github.com/nyarla/plugwith/lib/vst2"
	jacklib "github.com/xthexder/go-jack"
)

// midiToVST2 converts JACK MIDI events to a VST2 event container. The caller
// must free the returned container and the SysEx data values.
func midiToVST2(events []*jacklib.MidiData, frames int) (*vst2.EventsPtr, []vst2.SysExDataPtr) {
	vstEvents := make([]vst2.Event, 0, len(events))
	var sysex []vst2.SysExDataPtr
	for _, event := range events {
		if event == nil || len(event.Buffer) == 0 {
			continue
		}
		delta := int32(event.Time)
		if delta < 0 {
			delta = 0
		}
		if frames > 0 && int(delta) >= frames {
			delta = int32(frames - 1)
		}

		if event.Buffer[0] == 0xF0 {
			data := vst2.SysExData(event.Buffer)
			sysex = append(sysex, data)
			vstEvents = append(vstEvents, &vst2.SysExMIDIEvent{
				DeltaFrames: delta,
				SysExDump:   data,
			})
			continue
		}

		data := midi.ClampData(event.Buffer)
		if data == nil {
			continue
		}
		if len(data) > 3 {
			data = data[:3]
		}
		eventOut := &vst2.MIDIEvent{DeltaFrames: delta}
		copy(eventOut.Data[:], data)
		vstEvents = append(vstEvents, eventOut)
	}
	if len(vstEvents) == 0 {
		return nil, sysex
	}
	return vst2.Events(vstEvents...), sysex
}

// vst2MIDIBytes returns the meaningful bytes of a VST2 MIDI event. The event
// stores a fixed three byte array, so the status byte decides the length.
func vst2MIDIBytes(event *vst2.MIDIEvent) []byte {
	if event == nil || event.Data[0] == 0 {
		return nil
	}
	return midi.ClampData(event.Data[:])
}
