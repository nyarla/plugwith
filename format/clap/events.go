package clap

import (
	"math"

	core "github.com/nyarla/plugwith/lib/clap"
)

// coreEvents converts the adapter's raw MIDI events to lib/clap events. The
// first byte selects between MIDI 1.0 and SysEx, matching the old C shim.
// Non-SysEx messages are truncated to the three bytes a CLAP MIDI event can
// carry.
func coreEvents(events []MIDIEvent) []core.Event {
	if len(events) == 0 {
		return nil
	}
	out := make([]core.Event, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		if event.Data[0] == 0xF0 {
			out = append(out, core.SysExEvent(event.Frame, 0, event.Data))
			continue
		}
		data := event.Data
		if len(data) > 3 {
			data = data[:3]
		}
		out = append(out, core.MIDIEvent(event.Frame, 0, data))
	}
	return out
}

// midiEventsFromCore converts the events a plugin produced to raw MIDI. Note
// on/off events are encoded as MIDI 1.0, as the old C shim did. Events with no
// MIDI encoding (note expressions, parameter changes, transport, MIDI2) are
// omitted.
func midiEventsFromCore(events []core.Event) []MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]MIDIEvent, 0, len(events))
	for _, event := range events {
		if converted, ok := midiEventFromCore(event); ok {
			out = append(out, converted)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func midiEventFromCore(event core.Event) (MIDIEvent, bool) {
	switch event.Type {
	case core.EventMIDI:
		if len(event.Data) == 0 {
			return MIDIEvent{}, false
		}
		size := midiMessageLength(event.Data[0])
		if size <= 0 {
			return MIDIEvent{}, false
		}
		data := make([]byte, size)
		copy(data, event.Data)
		return MIDIEvent{Frame: event.Time, Data: data}, true
	case core.EventMIDISysEx:
		if len(event.Data) == 0 {
			return MIDIEvent{}, false
		}
		return MIDIEvent{Frame: event.Time, Data: append([]byte(nil), event.Data...)}, true
	case core.EventNoteOn, core.EventNoteOff:
		data, ok := noteEventMIDI(event)
		if !ok {
			return MIDIEvent{}, false
		}
		return MIDIEvent{Frame: event.Time, Data: data}, true
	default:
		return MIDIEvent{}, false
	}
}

// noteEventMIDI encodes a note on/off as a three byte MIDI 1.0 message. The
// encoder follows the old C shim: a negative channel means channel 0, a
// channel or key outside MIDI 1.0 is dropped, and velocity is clamped to
// [0, 1].
func noteEventMIDI(event core.Event) ([]byte, bool) {
	channel := int(event.Channel)
	if channel < 0 {
		channel = 0
	}
	if channel > 15 || event.Key < 0 || event.Key > 127 {
		return nil, false
	}
	status := byte(0x80)
	if event.Type == core.EventNoteOn {
		status = 0x90
	}
	out := []byte{status | byte(channel), byte(event.Key), 0}
	if event.Type == core.EventNoteOn {
		velocity := event.Velocity
		if math.IsNaN(velocity) || velocity < 0 {
			velocity = 0
		}
		if velocity > 1 {
			velocity = 1
		}
		out[2] = byte(velocity*127.0 + 0.5)
	}
	return out, true
}

// midiMessageLength returns the number of bytes in a MIDI 1.0 message from
// its status byte. It mirrors pw_midi_length in the retired shim.
func midiMessageLength(status byte) int {
	switch status {
	case 0xF6, 0xF7, 0xF8, 0xF9, 0xFA, 0xFB, 0xFC, 0xFD, 0xFE, 0xFF:
		return 1
	case 0xF1, 0xF3:
		return 2
	case 0xF2:
		return 3
	}
	if status >= 0x80 && status <= 0xEF {
		switch status & 0xF0 {
		case 0xC0, 0xD0:
			return 2
		default:
			return 3
		}
	}
	return 0
}

// parameterChangesFromCore extracts output parameter values from the events a
// plugin emitted. Gesture, note-expression and transport events are not value
// changes and are left to the format-specific consumers.
func parameterChangesFromCore(events []core.Event) []ParameterChange {
	if len(events) == 0 {
		return nil
	}
	out := make([]ParameterChange, 0, len(events))
	for _, event := range events {
		switch event.Type {
		case core.EventParamValue:
			out = append(out, ParameterChange{
				ID:    event.ParamID,
				Frame: event.Time,
				Value: event.Value,
			})
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
