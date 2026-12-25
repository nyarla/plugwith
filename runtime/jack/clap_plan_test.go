package jack

import (
	"reflect"
	"testing"

	"github.com/nyarla/plugwith/format/clap"
)

func TestMakeCLAPPortPlan(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	plan, err := makeCLAPPortPlan(nil, nil, nil, []clap.NotePort{{ID: 1}})
	if err != nil {
		t.Fatalf("makeCLAPPortPlan: %v", err)
	}
	if !plan.midiOut || plan.audioIn != 0 || plan.audioOut != 0 {
		t.Errorf("plan = %+v", plan)
	}
}

func TestMakeCLAPPortPlanEmpty(t *testing.T) {
	t.Parallel()
	if _, err := makeCLAPPortPlan(nil, nil, nil, nil); err == nil {
		t.Fatal("makeCLAPPortPlan accepted a plugin without ports")
	}
}

func TestChooseCLAPProcessMode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		supportsDouble bool
		wantDouble     bool
		want           processMode
		fail           bool
	}{
		{name: "float", supportsDouble: false, wantDouble: false, want: processModeFloat},
		{name: "double available but not requested", supportsDouble: true, wantDouble: false, want: processModeFloat},
		{name: "double requested", supportsDouble: true, wantDouble: true, want: processModeDouble},
		{name: "double unsupported", supportsDouble: false, wantDouble: true, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := chooseCLAPProcessMode(tc.supportsDouble, tc.wantDouble)
			if tc.fail {
				if err == nil {
					t.Fatalf("chooseCLAPProcessMode = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("chooseCLAPProcessMode: %v", err)
			}
			if got != tc.want {
				t.Fatalf("mode = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCLAPRuntimeDoubleBuffers(t *testing.T) {
	t.Parallel()
	r := &clapRuntime{
		mode:        processModeDouble,
		inChannels:  2,
		outChannels: 1,
	}
	r.ensureBuffersLocked(32)
	if len(r.inDoubles) != 2 || len(r.outDoubles) != 1 {
		t.Fatalf("double buffers = %d/%d, want 2/1", len(r.inDoubles), len(r.outDoubles))
	}
	if len(r.inFloats) != 0 || len(r.outFloats) != 0 {
		t.Fatal("float buffers were allocated in double mode")
	}
	if got := len(r.clapDoubleInputs(16)); got != 2 {
		t.Errorf("clapDoubleInputs = %d channels, want 2", got)
	}
	if got := len(r.clapDoubleOutputs(16)); got != 1 {
		t.Errorf("clapDoubleOutputs = %d channels, want 1", got)
	}
	if len(r.clapDoubleInputs(16)[0]) != 16 {
		t.Errorf("clapDoubleInputs frame count = %d, want 16", len(r.clapDoubleInputs(16)[0]))
	}
}
