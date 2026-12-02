package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// eventList owns a fixed size C event list. It is used both for the input
// events handed to the plugin and for the events the plugin pushes back.
type eventList struct {
	ptr *C.pw_event_list
}

func newEventList(capacity int) (*eventList, error) {
	if capacity <= 0 {
		capacity = 1
	}
	ptr := C.pw_event_list_new(C.uint32_t(capacity))
	if ptr == nil {
		return nil, errors.New("cannot allocate the CLAP event list")
	}
	return &eventList{ptr: ptr}, nil
}

func (l *eventList) free() {
	if l.ptr != nil {
		C.pw_event_list_free(l.ptr)
		l.ptr = nil
	}
}

func (l *eventList) clear() {
	if l.ptr != nil {
		C.pw_event_list_clear(l.ptr)
	}
}

// pushMIDI appends one raw MIDI message to the list. It reports false when the
// list is full or the message is empty.
func (l *eventList) pushMIDI(frame uint32, data []byte) bool {
	if l.ptr == nil || len(data) == 0 {
		return false
	}
	return C.pw_event_list_push_midi(
		l.ptr,
		C.uint32_t(frame),
		0,
		(*C.uint8_t)(unsafe.Pointer(&data[0])),
		C.uint32_t(len(data)),
	) != 0
}

// midiEvents converts the events in the list to MIDI messages. Events that
// have no MIDI encoding (note expressions, parameter changes, ...) are
// skipped. The sample offset of every event is increased by offset.
func (l *eventList) midiEvents(offset uint32) []MIDIEvent {
	if l.ptr == nil {
		return nil
	}
	count := int(C.pw_event_list_size(l.ptr))
	if count <= 0 {
		return nil
	}
	events := make([]MIDIEvent, 0, count)
	for index := 0; index < count; index++ {
		event := C.pw_event_list_get(l.ptr, C.uint32_t(index))
		if event == nil {
			continue
		}
		size := int(C.pw_event_midi_size(event))
		if size <= 0 {
			continue
		}
		data := make([]byte, size)
		written := int(C.pw_event_to_midi(
			event,
			(*C.uint8_t)(unsafe.Pointer(&data[0])),
			C.uint32_t(size),
		))
		if written <= 0 {
			continue
		}
		events = append(events, MIDIEvent{
			Frame: uint32(event.time) + offset,
			Data:  data[:written],
		})
	}
	return events
}
