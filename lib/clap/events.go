package clap

/*
#include <stdlib.h>
#include <string.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"fmt"
	"sort"
	"unsafe"
)

// EventType is a CLAP core event type. The numeric values match the
// CLAP_EVENT_* constants in clap/events.h.
type EventType uint16

const (
	EventNoteOn            EventType = 0
	EventNoteOff           EventType = 1
	EventNoteChoke         EventType = 2
	EventNoteEnd           EventType = 3
	EventNoteExpression    EventType = 4
	EventParamValue        EventType = 5
	EventParamMod          EventType = 6
	EventParamGestureBegin EventType = 7
	EventParamGestureEnd   EventType = 8
	EventTransport         EventType = 9
	EventMIDI              EventType = 10
	EventMIDISysEx         EventType = 11
	EventMIDI2             EventType = 12
)

// String returns the CLAP event name.
func (t EventType) String() string {
	switch t {
	case EventNoteOn:
		return "note-on"
	case EventNoteOff:
		return "note-off"
	case EventNoteChoke:
		return "note-choke"
	case EventNoteEnd:
		return "note-end"
	case EventNoteExpression:
		return "note-expression"
	case EventParamValue:
		return "param-value"
	case EventParamMod:
		return "param-mod"
	case EventParamGestureBegin:
		return "param-gesture-begin"
	case EventParamGestureEnd:
		return "param-gesture-end"
	case EventTransport:
		return "transport"
	case EventMIDI:
		return "midi"
	case EventMIDISysEx:
		return "midi-sysex"
	case EventMIDI2:
		return "midi2"
	default:
		return "event"
	}
}

// Event flag constants from clap/events.h.
const (
	EventIsLive     uint32 = 1 << 0
	EventDontRecord uint32 = 1 << 1
)

// Note expression IDs from clap/events.h.
const (
	NoteExpressionVolume     int32 = 0
	NoteExpressionPan        int32 = 1
	NoteExpressionTuning     int32 = 2
	NoteExpressionVibrato    int32 = 3
	NoteExpressionExpression int32 = 4
	NoteExpressionBrightness int32 = 5
	NoteExpressionPressure   int32 = 6
)

// Transport flags from clap/events.h.
const (
	TransportHasTempo           uint32 = 1 << 0
	TransportHasBeatsTimeline   uint32 = 1 << 1
	TransportHasSecondsTimeline uint32 = 1 << 2
	TransportHasTimeSignature   uint32 = 1 << 3
	TransportIsPlaying          uint32 = 1 << 4
	TransportIsRecording        uint32 = 1 << 5
	TransportIsLoopActive       uint32 = 1 << 6
	TransportIsWithinPreRoll    uint32 = 1 << 7
)

// MaxEventsPerBlock bounds one input or output event list. Process splits a
// block larger than the activated maximum into several plugin calls, so the
// limit applies per chunk. FlushParameters combines caller events with pending
// parameter changes into one list. An input list over the limit fails before
// the plugin call for that chunk, and pending changes are kept. Output events
// beyond the limit are discarded by the plugin-side try_push callback.
const MaxEventsPerBlock = 4096

// Event is one CLAP event. Type selects which fields are meaningful:
//
//   - note on/off/choke/end: NoteID, Port, Channel, Key, Velocity
//   - note expression: NoteID, Port, Channel, Key, ExpressionID, Value
//   - param value/mod: ParamID, NoteID, Port, Channel, Key, Value
//   - param gesture: ParamID
//   - MIDI: Data (1..3 bytes), Port
//   - MIDI SysEx: Data, Port
//   - MIDI2: MIDI2, Port
//   - transport: Transport
//
// Port, Channel, Key and NoteID are copied as-is. CLAP uses -1 for a wildcard
// note/parameter target, so callers that want a wildcard must set the field to
// -1; the zero value addresses port 0, channel 0, key 0.
type Event struct {
	Type         EventType
	Time         uint32
	Flags        uint32
	NoteID       int32
	Port         int16
	Channel      int16
	Key          int16
	ExpressionID int32
	ParamID      uint32
	Velocity     float64
	Value        float64
	MIDI2        [4]uint32
	Data         []byte
	Transport    *ProcessContext
}

// ProcessContext mirrors clap_event_transport_t and is supplied to the plugin
// through clap_process.transport. Positions use the CLAP fixed-point factors
// (CLAP_BEATTIME_FACTOR and CLAP_SECTIME_FACTOR, both 1<<31).
type ProcessContext struct {
	Flags              uint32
	SongPosBeats       int64
	SongPosSeconds     int64
	Tempo              float64
	TempoInc           float64
	LoopStartBeats     int64
	LoopEndBeats       int64
	LoopStartSeconds   int64
	LoopEndSeconds     int64
	BarStart           int64
	BarNumber          int32
	TimeSigNumerator   uint16
	TimeSigDenominator uint16
}

func processContextFromC(c C.pwclap_transport) ProcessContext {
	return ProcessContext{
		Flags:              uint32(c.flags),
		SongPosBeats:       int64(c.song_pos_beats),
		SongPosSeconds:     int64(c.song_pos_seconds),
		Tempo:              float64(c.tempo),
		TempoInc:           float64(c.tempo_inc),
		LoopStartBeats:     int64(c.loop_start_beats),
		LoopEndBeats:       int64(c.loop_end_beats),
		LoopStartSeconds:   int64(c.loop_start_seconds),
		LoopEndSeconds:     int64(c.loop_end_seconds),
		BarStart:           int64(c.bar_start),
		BarNumber:          int32(c.bar_number),
		TimeSigNumerator:   uint16(c.tsig_num),
		TimeSigDenominator: uint16(c.tsig_denom),
	}
}

func (c ProcessContext) toC() C.pwclap_transport {
	return C.pwclap_transport{
		flags:              C.uint32_t(c.Flags),
		song_pos_beats:     C.int64_t(c.SongPosBeats),
		song_pos_seconds:   C.int64_t(c.SongPosSeconds),
		tempo:              C.double(c.Tempo),
		tempo_inc:          C.double(c.TempoInc),
		loop_start_beats:   C.int64_t(c.LoopStartBeats),
		loop_end_beats:     C.int64_t(c.LoopEndBeats),
		loop_start_seconds: C.int64_t(c.LoopStartSeconds),
		loop_end_seconds:   C.int64_t(c.LoopEndSeconds),
		bar_start:          C.int64_t(c.BarStart),
		bar_number:         C.int32_t(c.BarNumber),
		tsig_num:           C.uint16_t(c.TimeSigNumerator),
		tsig_denom:         C.uint16_t(c.TimeSigDenominator),
	}
}

func (e Event) toC() (C.pwclap_event_info, []byte, error) {
	var info C.pwclap_event_info
	info.time = C.uint32_t(e.Time)
	info.event_type = C.uint16_t(e.Type)
	info.flags = C.uint32_t(e.Flags)
	info.space_id = 0
	info.note_id = C.int32_t(e.NoteID)
	info.port_index = C.int16_t(e.Port)
	info.channel = C.int16_t(e.Channel)
	info.key = C.int16_t(e.Key)
	info.expression_id = C.int32_t(e.ExpressionID)
	info.param_id = C.uint32_t(e.ParamID)
	info.value = C.double(e.Value)

	switch e.Type {
	case EventNoteOn, EventNoteOff, EventNoteChoke, EventNoteEnd:
		info.value = C.double(e.Velocity)
	case EventNoteExpression, EventParamValue, EventParamMod:
		info.value = C.double(e.Value)
	case EventParamGestureBegin, EventParamGestureEnd:
		// No value.
	case EventMIDI, EventMIDISysEx:
		if len(e.Data) == 0 {
			return info, nil, fmt.Errorf("clap: event type %d has no MIDI data", e.Type)
		}
		if e.Type == EventMIDI && len(e.Data) > 3 {
			return info, nil, fmt.Errorf("clap: MIDI event has %d bytes, want at most 3", len(e.Data))
		}
		if e.Type == EventMIDISysEx && e.Data[0] != 0xF0 {
			return info, nil, errors.New("clap: SysEx event does not start with 0xF0")
		}
		info.data_size = C.uint32_t(len(e.Data))
		return info, e.Data, nil
	case EventMIDI2:
		for index, word := range e.MIDI2 {
			info.midi2[index] = C.uint32_t(word)
		}
	case EventTransport:
		if e.Transport == nil {
			return info, nil, errors.New("clap: transport event has no ProcessContext")
		}
		info.transport = e.Transport.toC()
	default:
		return info, nil, fmt.Errorf("clap: unsupported event type %d", e.Type)
	}
	return info, nil, nil
}

// String returns the numeric type and time for diagnostics.
func (e Event) String() string {
	return fmt.Sprintf("event(type=%d time=%d port=%d)", e.Type, e.Time, e.Port)
}

// eventList owns a fixed-capacity C event list.
type eventList struct {
	ptr      *C.pwclap_event_list
	capacity int
	in       *C.clap_input_events_t
	out      *C.clap_output_events_t
}

func newEventList(capacity int) (*eventList, error) {
	if capacity <= 0 {
		capacity = 1
	}
	ptr := C.pwclap_event_list_new(C.uint32_t(capacity))
	if ptr == nil {
		return nil, errors.New("clap: cannot allocate the event list")
	}
	return &eventList{
		ptr:      ptr,
		capacity: capacity,
		in:       C.pwclap_event_list_input(ptr),
		out:      C.pwclap_event_list_output(ptr),
	}, nil
}

func (l *eventList) free() {
	if l.ptr != nil {
		C.pwclap_event_list_free(l.ptr)
		l.ptr = nil
		l.in = nil
		l.out = nil
	}
}

func (l *eventList) clear() {
	if l.ptr != nil {
		C.pwclap_event_list_clear(l.ptr)
	}
}

func (l *eventList) size() int {
	if l.ptr == nil {
		return 0
	}
	return int(C.pwclap_event_list_size(l.ptr))
}

// push appends one event. The event time is used as-is.
func (l *eventList) push(event Event) bool {
	if l.ptr == nil {
		return false
	}
	info, data, err := event.toC()
	if err != nil {
		return false
	}
	var dataPtr *C.uint8_t
	if len(data) > 0 {
		dataPtr = (*C.uint8_t)(unsafe.Pointer(&data[0]))
	}
	return C.pwclap_event_list_push(l.ptr, &info, dataPtr, C.uint32_t(len(data))) != 0
}

// pushAll appends events in time order, adjusting each timestamp by offset.
// Events that cannot be represented are skipped; the first error is returned
// after all events have been attempted.
func (l *eventList) pushAll(events []Event, offset uint32) error {
	if len(events) == 0 {
		return nil
	}
	// Process builds the event list in a reusable scratch slice, so sorting
	// in place avoids a copy on every block (X-06). The unsorted order is not
	// part of the caller's contract.
	sort.SliceStable(events, func(a, b int) bool { return events[a].Time < events[b].Time })
	var firstErr error
	for _, event := range events {
		event.Time += offset
		if !l.push(event) && firstErr == nil {
			firstErr = fmt.Errorf("clap: cannot queue %s", event)
		}
	}
	return firstErr
}

func (l *eventList) events(offset uint32) []Event {
	if l.ptr == nil {
		return nil
	}
	count := l.size()
	if count == 0 {
		return nil
	}
	return l.appendEvents(make([]Event, 0, count), offset)
}

// appendEvents appends the output events to dst. Process calls it with a
// reusable scratch slice so a normal block only copies the event payloads.
func (l *eventList) appendEvents(events []Event, offset uint32) []Event {
	if l.ptr == nil {
		return events
	}
	count := l.size()
	for index := 0; index < count; index++ {
		var info C.pwclap_event_info
		if C.pwclap_event_list_get_info(l.ptr, C.uint32_t(index), &info) == 0 {
			continue
		}
		event := Event{
			Type:         EventType(info.event_type),
			Time:         uint32(info.time) + offset,
			Flags:        uint32(info.flags),
			NoteID:       int32(info.note_id),
			Port:         int16(info.port_index),
			Channel:      int16(info.channel),
			Key:          int16(info.key),
			ExpressionID: int32(info.expression_id),
			ParamID:      uint32(info.param_id),
			Value:        float64(info.value),
			MIDI2:        [4]uint32{uint32(info.midi2[0]), uint32(info.midi2[1]), uint32(info.midi2[2]), uint32(info.midi2[3])},
		}
		if event.Type == EventNoteOn || event.Type == EventNoteOff || event.Type == EventNoteChoke || event.Type == EventNoteEnd {
			event.Velocity = float64(info.value)
		}
		if event.Type == EventTransport {
			context := processContextFromC(info.transport)
			event.Transport = &context
		}
		size := int(info.data_size)
		if size > 0 {
			data := make([]byte, size)
			written := int(C.pwclap_event_list_get_data(l.ptr, C.uint32_t(index),
				(*C.uint8_t)(unsafe.Pointer(&data[0])), C.uint32_t(size)))
			if written > 0 {
				if written > size {
					written = size
				}
				event.Data = data[:written]
			}
		}
		events = append(events, event)
	}
	return events
}

func (i *Instance) newEventLists() (*eventList, *eventList, error) {
	in, err := newEventList(MaxEventsPerBlock)
	if err != nil {
		return nil, nil, err
	}
	out, err := newEventList(MaxEventsPerBlock)
	if err != nil {
		in.free()
		return nil, nil, err
	}
	return in, out, nil
}

func (i *Instance) freeEventLists(in, out *eventList) {
	if in != nil {
		in.free()
	}
	if out != nil {
		out.free()
	}
}

// NoteEvent builds a note on/off/choke/end event. Pass -1 for an unspecified
// note ID.
func NoteEvent(eventType EventType, time uint32, port int16, channel int16, key int16, velocity float64) Event {
	return Event{
		Type:     eventType,
		Time:     time,
		NoteID:   -1,
		Port:     port,
		Channel:  channel,
		Key:      key,
		Velocity: velocity,
	}
}

// ParamValueEvent builds a parameter value event with wildcard voice fields,
// suitable for passing to Process or FlushParameters.
func ParamValueEvent(id uint32, value float64) Event {
	return Event{
		Type:    EventParamValue,
		ParamID: id,
		NoteID:  -1,
		Port:    -1,
		Channel: -1,
		Key:     -1,
		Value:   value,
	}
}

// MIDIEvent builds a raw MIDI 1.0 event.
func MIDIEvent(time uint32, port int16, data []byte) Event {
	return Event{Type: EventMIDI, Time: time, Port: port, Data: append([]byte(nil), data...)}
}

// SysExEvent builds a MIDI SysEx event. The message must include the leading
// 0xF0 byte.
func SysExEvent(time uint32, port int16, data []byte) Event {
	return Event{Type: EventMIDISysEx, Time: time, Port: port, Data: append([]byte(nil), data...)}
}
