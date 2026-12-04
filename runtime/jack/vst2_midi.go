package jack

import (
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

		length := midiMessageLength(event.Buffer[0])
		if length <= 0 {
			continue
		}
		if length > len(event.Buffer) {
			length = len(event.Buffer)
		}
		if length > 3 {
			length = 3
		}
		midi := &vst2.MIDIEvent{DeltaFrames: delta}
		copy(midi.Data[:], event.Buffer[:length])
		vstEvents = append(vstEvents, midi)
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
	length := midiMessageLength(event.Data[0])
	if length <= 0 {
		return nil
	}
	if length > len(event.Data) {
		length = len(event.Data)
	}
	return event.Data[:length]
}

func midiMessageLength(status byte) int {
	switch {
	case status >= 0xF8:
		return 1
	case status == 0xF6 || status == 0xF7 || status == 0xF9 || status == 0xFD:
		return 1
	case status == 0xF1 || status == 0xF3:
		return 2
	case status == 0xF2:
		return 3
	case status >= 0xF0:
		return 1
	case status >= 0xE0:
		return 3
	case status >= 0xD0:
		return 2
	case status >= 0xC0:
		return 2
	case status >= 0x80:
		return 3
	default:
		return 0
	}
}
