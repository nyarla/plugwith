package clap

import (
	"bytes"
	"math"
	"testing"

	"github.com/nyarla/plugwith/internal/midi"
	core "github.com/nyarla/plugwith/lib/clap"
)

func TestCoreEventsConvertsMIDI(t *testing.T) {
	t.Parallel()
	events := coreEvents([]MIDIEvent{
		{Frame: 10, Data: []byte{0x90, 60, 100}},
		{},
		{Frame: 20, Data: []byte{0x90, 60, 100, 1, 2}},
		{Frame: 30, Data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
	})
	if len(events) != 3 {
		t.Fatalf("events = %+v, want 3", events)
	}
	if events[0].Type != core.EventMIDI || events[0].Time != 10 {
		t.Errorf("event 0 = %+v", events[0])
	}
	if !bytes.Equal(events[0].Data, []byte{0x90, 60, 100}) {
		t.Errorf("event 0 data = %v", events[0].Data)
	}
	if events[1].Type != core.EventMIDI || !bytes.Equal(events[1].Data, []byte{0x90, 60, 100}) {
		t.Errorf("event 1 = %+v", events[1])
	}
	if events[2].Type != core.EventMIDISysEx || events[2].Time != 30 {
		t.Errorf("event 2 = %+v", events[2])
	}
	if !bytes.Equal(events[2].Data, []byte{0xF0, 0x7D, 0x01, 0xF7}) {
		t.Errorf("sysex data = %v", events[2].Data)
	}
	if events := coreEvents(nil); events != nil {
		t.Errorf("coreEvents(nil) = %+v", events)
	}
}

func TestCoreEventsCopyData(t *testing.T) {
	t.Parallel()
	midi := []byte{0x90, 60, 100}
	sysex := []byte{0xF0, 0x7D, 0xF7}
	events := coreEvents([]MIDIEvent{
		{Frame: 1, Data: midi},
		{Frame: 2, Data: sysex},
	})
	midi[0] = 0x80
	sysex[1] = 0
	if events[0].Data[0] != 0x90 {
		t.Errorf("core MIDI event aliases the caller slice: %v", events[0].Data)
	}
	if events[1].Data[1] != 0x7D {
		t.Errorf("core SysEx event aliases the caller slice: %v", events[1].Data)
	}
}

func TestMIDIEventsFromCore(t *testing.T) {
	t.Parallel()
	sysex := []byte{0xF0, 0x7D, 0x01, 0xF7}
	events := []core.Event{
		{Type: core.EventMIDI, Time: 10, Data: []byte{0x90, 60, 100, 1}},
		{Type: core.EventMIDI, Time: 11, Data: []byte{0xC0, 5, 99}},
		{Type: core.EventMIDI, Time: 12, Data: []byte{0xF8, 0}},
		{Type: core.EventMIDI, Time: 13, Data: nil},
		{Type: core.EventMIDI, Time: 14, Data: []byte{0x01}},
		{Type: core.EventMIDISysEx, Time: 20, Data: sysex},
		{Type: core.EventNoteOn, Time: 30, Channel: -1, Key: 60, Velocity: 1.0},
		{Type: core.EventNoteOff, Time: 31, Channel: 15, Key: 127, Velocity: 0.5},
		{Type: core.EventNoteOn, Time: 32, Channel: 16, Key: 60, Velocity: 1},
		{Type: core.EventNoteOn, Time: 33, Channel: 0, Key: -1, Velocity: 1},
		{Type: core.EventNoteOn, Time: 34, Channel: 0, Key: 128, Velocity: 1},
		{Type: core.EventNoteOn, Time: 35, Channel: 0, Key: 60, Velocity: -0.5},
		{Type: core.EventNoteOn, Time: 36, Channel: 0, Key: 60, Velocity: 1.5},
		{Type: core.EventNoteOn, Time: 37, Channel: 0, Key: 60, Velocity: math.NaN()},
		{Type: core.EventNoteChoke, Time: 38, Channel: 0, Key: 60},
		{Type: core.EventNoteEnd, Time: 39, Channel: 0, Key: 60},
		{Type: core.EventParamValue, Time: 40, ParamID: 1, Value: 0.5},
		{Type: core.EventTransport, Time: 41},
		{Type: core.EventMIDI2, Time: 42},
		{Type: core.EventMIDISysEx, Time: 43, Data: nil},
	}

	got := midiEventsFromCore(events)
	want := []MIDIEvent{
		{Frame: 10, Data: []byte{0x90, 60, 100}},
		{Frame: 11, Data: []byte{0xC0, 5}},
		{Frame: 12, Data: []byte{0xF8}},
		{Frame: 20, Data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
		{Frame: 30, Data: []byte{0x90, 60, 127}},
		{Frame: 31, Data: []byte{0x8F, 127, 0}},
		{Frame: 35, Data: []byte{0x90, 60, 0}},
		{Frame: 36, Data: []byte{0x90, 60, 127}},
		{Frame: 37, Data: []byte{0x90, 60, 0}},
	}
	if len(got) != len(want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
	for index := range want {
		if got[index].Frame != want[index].Frame || !bytes.Equal(got[index].Data, want[index].Data) {
			t.Errorf("event %d = %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestMIDIEventsFromCoreCopiesData(t *testing.T) {
	t.Parallel()
	data := []byte{0xF0, 1, 2, 0xF7}
	events := midiEventsFromCore([]core.Event{{Type: core.EventMIDISysEx, Data: data}})
	data[1] = 9
	if events[0].Data[1] != 1 {
		t.Errorf("SysEx output aliases the core event: %v", events[0].Data)
	}
}

func TestMIDIEventsFromCoreEmpty(t *testing.T) {
	t.Parallel()
	if events := midiEventsFromCore(nil); events != nil {
		t.Errorf("nil = %+v", events)
	}
	if events := midiEventsFromCore([]core.Event{{Type: core.EventParamValue}}); events != nil {
		t.Errorf("non-MIDI = %+v", events)
	}
}

func TestMIDIMessageLength(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status byte
		want   int
	}{
		{0x80, 3}, {0x90, 3}, {0xA0, 3}, {0xB0, 3}, {0xE0, 3},
		{0xC0, 2}, {0xD0, 2},
		{0xF0, 0}, {0xF1, 2}, {0xF2, 3}, {0xF3, 2},
		{0xF6, 1}, {0xF7, 1}, {0xF8, 1}, {0xFA, 1}, {0xFE, 1}, {0xFF, 1},
		{0x00, 0}, {0x7F, 0},
	}
	for _, test := range tests {
		if got := midi.MessageLength(test.status); got != test.want {
			t.Errorf("midi.MessageLength(%#02x) = %d, want %d", test.status, got, test.want)
		}
	}
}

func TestChooseNoteInputModeUsesThePortThatAcceptsTheDialect(t *testing.T) {
	t.Parallel()
	inputs := []NotePort{
		{SupportedDialects: NoteDialectCLAP},
		{SupportedDialects: NoteDialectMIDI},
	}
	mode := chooseNoteInputMode(inputs)
	if mode.convertNotes || mode.port != 1 {
		t.Fatalf("mode = %+v, want raw MIDI on port 1", mode)
	}
	events := coreEventsOnPort([]MIDIEvent{{Frame: 3, Data: []byte{0x90, 60, 1}}}, mode.port)
	if len(events) != 1 || events[0].Port != 1 {
		t.Fatalf("events = %+v, want port 1", events)
	}

	clapOnly := []NotePort{{SupportedDialects: NoteDialectMIDI2}, {SupportedDialects: NoteDialectCLAP}}
	mode = chooseNoteInputMode(clapOnly)
	if !mode.convertNotes || mode.port != 1 {
		t.Fatalf("mode = %+v, want converted notes on port 1", mode)
	}
}
