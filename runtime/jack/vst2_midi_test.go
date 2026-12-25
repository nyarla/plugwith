package jack

import (
	"testing"

	jacklib "github.com/xthexder/go-jack"

	"github.com/nyarla/plugwith/lib/vst2"
)

func freeVST2Events(events *vst2.EventsPtr, sysex []vst2.SysExDataPtr) {
	if events != nil {
		events.Free()
	}
	for _, data := range sysex {
		data.Free()
	}
}

func TestMIDIToVST2(t *testing.T) {
	t.Parallel()
	events, sysex := midiToVST2([]*jacklib.MidiData{
		{Time: 0, Buffer: []byte{0x90, 60, 100}},
		{Time: 5, Buffer: []byte{0xC0, 5}},
		{Time: 64, Buffer: []byte{0x80, 60, 0}},
		{Time: 2, Buffer: []byte{0xF0, 0x7d, 0x01, 0xF7}},
		{Time: 3, Buffer: []byte{0x00, 0x01, 0x02}},
		nil,
		{Time: 1},
	}, 16)
	if events == nil {
		t.Fatal("midiToVST2 returned nil events")
	}
	defer freeVST2Events(events, sysex)

	if got := events.NumEvents(); got != 4 {
		t.Fatalf("NumEvents = %d, want 4 (invalid and empty messages are skipped)", got)
	}

	first, ok := events.Event(0).(*vst2.MIDIEvent)
	if !ok {
		t.Fatalf("event 0 type = %T, want *vst2.MIDIEvent", events.Event(0))
	}
	if first.DeltaFrames != 0 || first.Data != [3]byte{0x90, 60, 100} {
		t.Errorf("event 0 = %+v", first)
	}

	program, ok := events.Event(1).(*vst2.MIDIEvent)
	if !ok {
		t.Fatalf("event 1 type = %T, want *vst2.MIDIEvent", events.Event(1))
	}
	if program.DeltaFrames != 5 || program.Data != [3]byte{0xC0, 5, 0} {
		t.Errorf("event 1 = %+v", program)
	}

	clamped, ok := events.Event(2).(*vst2.MIDIEvent)
	if !ok {
		t.Fatalf("event 2 type = %T, want *vst2.MIDIEvent", events.Event(2))
	}
	if clamped.DeltaFrames != 15 {
		t.Errorf("event 2 delta = %d, want 15 (last frame)", clamped.DeltaFrames)
	}
	if clamped.Data != [3]byte{0x80, 60, 0} {
		t.Errorf("event 2 data = %v", clamped.Data)
	}

	sysexEvent, ok := events.Event(3).(*vst2.SysExMIDIEvent)
	if !ok {
		t.Fatalf("event 3 type = %T, want *vst2.SysExMIDIEvent", events.Event(3))
	}
	if sysexEvent.DeltaFrames != 2 {
		t.Errorf("sysex delta = %d, want 2", sysexEvent.DeltaFrames)
	}
	gotSysex := sysexEvent.SysExDump.Bytes()
	wantSysex := []byte{0xF0, 0x7d, 0x01, 0xF7}
	if len(gotSysex) != len(wantSysex) {
		t.Fatalf("sysex bytes = %v, want %v", gotSysex, wantSysex)
	}
	for i := range wantSysex {
		if gotSysex[i] != wantSysex[i] {
			t.Fatalf("sysex bytes = %v, want %v", gotSysex, wantSysex)
		}
	}
	if len(sysex) != 1 {
		t.Fatalf("sysex allocation count = %d, want 1", len(sysex))
	}
}

func TestMIDIToVST2DoesNotClampWithoutFrames(t *testing.T) {
	t.Parallel()
	events, sysex := midiToVST2([]*jacklib.MidiData{
		{Time: 99, Buffer: []byte{0x90, 1, 2}},
	}, 0)
	if events == nil {
		t.Fatal("midiToVST2 returned nil events")
	}
	defer freeVST2Events(events, sysex)
	event, ok := events.Event(0).(*vst2.MIDIEvent)
	if !ok {
		t.Fatalf("event type = %T", events.Event(0))
	}
	if event.DeltaFrames != 99 {
		t.Errorf("delta = %d, want 99", event.DeltaFrames)
	}
}

func TestMIDIToVST2Empty(t *testing.T) {
	t.Parallel()
	events, sysex := midiToVST2([]*jacklib.MidiData{
		nil,
		{Buffer: nil},
		{Buffer: []byte{0x00}},
	}, 16)
	if events != nil {
		events.Free()
		t.Fatal("midiToVST2 returned events for an empty input")
	}
	if len(sysex) != 0 {
		t.Fatalf("sysex = %d, want 0", len(sysex))
	}
}

func TestVST2MIDIBytes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		event *vst2.MIDIEvent
		want  []byte
	}{
		{
			name:  "note on",
			event: &vst2.MIDIEvent{Data: [3]byte{0x90, 60, 100}},
			want:  []byte{0x90, 60, 100},
		},
		{
			name:  "program change",
			event: &vst2.MIDIEvent{Data: [3]byte{0xC0, 5, 99}},
			want:  []byte{0xC0, 5},
		},
		{
			name:  "clock",
			event: &vst2.MIDIEvent{Data: [3]byte{0xF8, 1, 2}},
			want:  []byte{0xF8},
		},
		{
			name:  "invalid status",
			event: &vst2.MIDIEvent{Data: [3]byte{0x00, 1, 2}},
			want:  nil,
		},
		{
			name:  "nil event",
			event: nil,
			want:  nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := vst2MIDIBytes(tc.event)
			if len(got) != len(tc.want) {
				t.Fatalf("bytes = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("bytes = %v, want %v", got, tc.want)
				}
			}
		})
	}
}
