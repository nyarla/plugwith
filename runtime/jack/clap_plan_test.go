package jack

import (
	"reflect"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
)

func TestMakeCLAPPortPlan(t *testing.T) {
	plan, err := makeCLAPPortPlan(
		[]clap.AudioPort{{ChannelCount: 2}},
		[]clap.AudioPort{{ChannelCount: 2}},
		[]clap.NotePort{{ID: 1}},
		nil,
	)
	if err != nil {
		t.Fatalf("makeCLAPPortPlan: %v", err)
	}
	want := portPlan{audioIn: 2, audioOut: 2, midiIn: true, midiOut: false}
	if !reflect.DeepEqual(plan, want) {
		t.Errorf("plan = %+v, want %+v", plan, want)
	}
}

func TestMakeCLAPPortPlanMIDIOnly(t *testing.T) {
	plan, err := makeCLAPPortPlan(nil, nil, nil, []clap.NotePort{{ID: 1}})
	if err != nil {
		t.Fatalf("makeCLAPPortPlan: %v", err)
	}
	if !plan.midiOut || plan.audioIn != 0 || plan.audioOut != 0 {
		t.Errorf("plan = %+v", plan)
	}
}

func TestMakeCLAPPortPlanEmpty(t *testing.T) {
	if _, err := makeCLAPPortPlan(nil, nil, nil, nil); err == nil {
		t.Fatal("makeCLAPPortPlan accepted a plugin without ports")
	}
}
