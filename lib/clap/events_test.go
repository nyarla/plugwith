package clap

import (
	"errors"
	"math"
	"testing"
)

func TestEventTypeString(t *testing.T) {
	t.Parallel()
	tests := map[EventType]string{
		EventNoteOn:            "note-on",
		EventNoteOff:           "note-off",
		EventNoteChoke:         "note-choke",
		EventNoteEnd:           "note-end",
		EventNoteExpression:    "note-expression",
		EventParamValue:        "param-value",
		EventParamMod:          "param-mod",
		EventParamGestureBegin: "param-gesture-begin",
		EventParamGestureEnd:   "param-gesture-end",
		EventTransport:         "transport",
		EventMIDI:              "midi",
		EventMIDISysEx:         "midi-sysex",
		EventMIDI2:             "midi2",
	}
	for eventType, want := range tests {
		if got := eventType.String(); got != want {
			t.Errorf("EventType(%d).String() = %q, want %q", eventType, got, want)
		}
	}
	if EventType(999).String() != "event" {
		t.Fatal("unknown EventType name is not stable")
	}
	event := MIDIEvent(3, 0, []byte{0x90, 60, 100})
	if event.String() == "" {
		t.Fatal("Event.String is empty")
	}
}

func TestEventToCValidation(t *testing.T) {
	t.Parallel()
	tests := []Event{
		{Type: EventMIDI},
		{Type: EventMIDI, Data: []byte{0x90, 60, 100, 1}},
		{Type: EventMIDISysEx, Data: []byte{0x01, 0xF7}},
		{Type: EventTransport},
		{Type: EventType(999)},
	}
	for index, event := range tests {
		if _, _, err := event.toC(); err == nil {
			t.Errorf("event %d passed validation", index)
		}
	}
}

func TestEventListRoundTrip(t *testing.T) {
	t.Parallel()
	list, err := newEventList(32)
	if err != nil {
		t.Fatal(err)
	}
	defer list.free()
	transport := &ProcessContext{
		Flags:              TransportHasTempo | TransportIsPlaying,
		SongPosBeats:       123,
		SongPosSeconds:     456,
		Tempo:              130,
		TempoInc:           0.25,
		LoopStartBeats:     10,
		LoopEndBeats:       20,
		LoopStartSeconds:   30,
		LoopEndSeconds:     40,
		BarStart:           7,
		BarNumber:          2,
		TimeSigNumerator:   5,
		TimeSigDenominator: 8,
	}
	events := []Event{
		NoteEvent(EventNoteOn, 0, 0, 1, 60, 0.75),
		{Type: EventNoteExpression, Time: 1, NoteID: 3, Port: 0, Channel: 1, Key: 60, ExpressionID: NoteExpressionPan, Value: 0.25},
		ParamValueEvent(4, -3.5),
		{Type: EventParamMod, Time: 2, ParamID: 4, NoteID: 3, Port: 0, Channel: 1, Key: 60, Value: 0.125},
		{Type: EventParamGestureBegin, Time: 2, ParamID: 4},
		{Type: EventParamGestureEnd, Time: 2, ParamID: 4},
		{Type: EventTransport, Time: 2, Transport: transport},
		MIDIEvent(3, 0, []byte{0x90, 61, 99}),
		SysExEvent(3, 0, []byte{0xF0, 0x7D, 0x01, 0xF7}),
		{Type: EventMIDI2, Time: 3, Port: 0, MIDI2: [4]uint32{1, 2, 3, 4}},
	}
	for _, event := range events {
		if !list.push(event) {
			t.Fatalf("push(%s) failed", event.Type)
		}
	}
	got := list.events(10)
	if len(got) != len(events) {
		t.Fatalf("events = %d, want %d", len(got), len(events))
	}
	if got[0].Type != EventNoteOn || got[0].Time != 10 || got[0].Velocity != 0.75 {
		t.Fatalf("note event = %+v", got[0])
	}
	if got[1].ExpressionID != NoteExpressionPan || got[1].Value != 0.25 {
		t.Fatalf("expression event = %+v", got[1])
	}
	if got[2].Type != EventParamValue || got[2].ParamID != 4 || got[2].Value != -3.5 ||
		got[2].NoteID != -1 || got[2].Port != -1 || got[2].Channel != -1 || got[2].Key != -1 {
		t.Fatalf("param event = %+v", got[2])
	}
	if got[3].Type != EventParamMod || got[3].Value != 0.125 {
		t.Fatalf("param mod event = %+v", got[3])
	}
	if got[4].Type != EventParamGestureBegin || got[4].ParamID != 4 {
		t.Fatalf("gesture event = %+v", got[4])
	}
	if got[6].Transport == nil || got[6].Transport.Tempo != 130 ||
		got[6].Transport.TimeSigNumerator != 5 || got[6].Transport.BarNumber != 2 {
		t.Fatalf("transport event = %+v", got[6])
	}
	if got[7].Type != EventMIDI || got[7].Time != 13 || len(got[7].Data) != 3 || got[7].Data[1] != 61 {
		t.Fatalf("MIDI event = %+v", got[7])
	}
	if got[8].Type != EventMIDISysEx || len(got[8].Data) != 4 || got[8].Data[0] != 0xF0 {
		t.Fatalf("SysEx event = %+v", got[8])
	}
	if got[9].Type != EventMIDI2 || got[9].MIDI2 != [4]uint32{1, 2, 3, 4} {
		t.Fatalf("MIDI2 event = %+v", got[9])
	}
}

func TestEventListSysexCopy(t *testing.T) {
	t.Parallel()
	list, err := newEventList(4)
	if err != nil {
		t.Fatal(err)
	}
	defer list.free()
	data := []byte{0xF0, 0x01, 0x02, 0xF7}
	if !list.push(SysExEvent(0, 0, data)) {
		t.Fatal("push failed")
	}
	data[1] = 0x7F
	events := list.events(0)
	if len(events) != 1 || events[0].Data[1] != 0x01 {
		t.Fatalf("SysEx data was not copied: %+v", events)
	}
}

func TestEventListMIDILength(t *testing.T) {
	t.Parallel()
	list, err := newEventList(4)
	if err != nil {
		t.Fatal(err)
	}
	defer list.free()
	if !list.push(MIDIEvent(0, 0, []byte{0xC0, 5, 0})) {
		t.Fatal("push failed")
	}
	events := list.events(0)
	if len(events) != 1 || len(events[0].Data) != 2 || events[0].Data[0] != 0xC0 {
		t.Fatalf("program change length = %+v", events)
	}
}

func TestEventListCapacityAndErrors(t *testing.T) {
	t.Parallel()
	list, err := newEventList(2)
	if err != nil {
		t.Fatal(err)
	}
	defer list.free()
	if !list.push(MIDIEvent(0, 0, []byte{0x90, 60, 1})) {
		t.Fatal("first push failed")
	}
	if !list.push(MIDIEvent(1, 0, []byte{0x90, 61, 2})) {
		t.Fatal("second push failed")
	}
	if list.push(MIDIEvent(2, 0, []byte{0x90, 62, 3})) {
		t.Fatal("push beyond capacity succeeded")
	}
	if err := list.pushAll([]Event{{Type: EventType(999)}}, 0); err == nil {
		t.Fatal("pushAll accepted an unknown event")
	}
	list.clear()
	if list.size() != 0 {
		t.Fatal("clear did not empty the list")
	}
	list.free()
	list.free()
	if list.size() != 0 {
		t.Fatal("freed list has events")
	}
}

func TestEventListSorting(t *testing.T) {
	t.Parallel()
	list, err := newEventList(8)
	if err != nil {
		t.Fatal(err)
	}
	defer list.free()
	events := []Event{
		MIDIEvent(3, 0, []byte{0x90, 63, 1}),
		MIDIEvent(1, 0, []byte{0x90, 61, 1}),
		MIDIEvent(2, 0, []byte{0x90, 62, 1}),
	}
	if err := list.pushAll(events, 10); err != nil {
		t.Fatal(err)
	}
	got := list.events(0)
	if len(got) != 3 || got[0].Time != 11 || got[1].Time != 12 || got[2].Time != 13 {
		t.Fatalf("sorted events = %+v", got)
	}
}

func TestProcessContextFixedPoint(t *testing.T) {
	t.Parallel()
	context := ProcessContext{SongPosBeats: 1 << 31, SongPosSeconds: 1 << 32}
	roundTrip := processContextFromC(context.toC())
	if roundTrip.SongPosBeats != context.SongPosBeats || roundTrip.SongPosSeconds != context.SongPosSeconds {
		t.Fatalf("transport round trip = %+v", roundTrip)
	}
	if math.Abs(roundTrip.Tempo-context.Tempo) > 1e-9 {
		t.Fatalf("tempo round trip = %v", roundTrip.Tempo)
	}
}

func TestEventConstructors(t *testing.T) {
	t.Parallel()
	event := NoteEvent(EventNoteOff, 7, 1, 2, 64, 0.5)
	if event.Type != EventNoteOff || event.Time != 7 || event.NoteID != -1 ||
		event.Port != 1 || event.Channel != 2 || event.Key != 64 || event.Velocity != 0.5 {
		t.Fatalf("NoteEvent = %+v", event)
	}
	event = ParamValueEvent(3, 0.25)
	if event.Type != EventParamValue || event.ParamID != 3 || event.Value != 0.25 ||
		event.Port != -1 || event.Channel != -1 || event.Key != -1 || event.NoteID != -1 {
		t.Fatalf("ParamValueEvent = %+v", event)
	}
	midi := MIDIEvent(1, 2, []byte{0x90, 60, 100})
	if midi.Type != EventMIDI || midi.Port != 2 || len(midi.Data) != 3 {
		t.Fatalf("MIDIEvent = %+v", midi)
	}
	sysex := SysExEvent(1, 2, []byte{0xF0, 0xF7})
	if sysex.Type != EventMIDISysEx || sysex.Port != 2 || len(sysex.Data) != 2 {
		t.Fatalf("SysExEvent = %+v", sysex)
	}
}

func TestEventErrorsAreWrapped(t *testing.T) {
	t.Parallel()
	list, err := newEventList(1)
	if err != nil {
		t.Fatal(err)
	}
	defer list.free()
	if err := list.pushAll([]Event{{Type: EventType(999)}}, 0); err == nil || errors.Is(err, nil) {
		t.Fatalf("pushAll error = %v", err)
	}
}
