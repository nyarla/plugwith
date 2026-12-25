package clap

import (
	"errors"
	"math"
	"strings"
	"testing"

	core "github.com/nyarla/plugwith/lib/clap"
)

func TestOpenOptionsWithDefaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   OpenOptions
		want OpenOptions
	}{
		{
			name: "zero values",
			want: OpenOptions{SampleRate: defaultOpenSampleRate, MinFrames: defaultMinFrames, MaxFrames: defaultMaxFrames},
		},
		{
			name: "explicit values",
			in:   OpenOptions{SampleRate: 48000, MinFrames: 128, MaxFrames: 256},
			want: OpenOptions{SampleRate: 48000, MinFrames: 128, MaxFrames: 256},
		},
		{
			name: "negative sample rate",
			in:   OpenOptions{SampleRate: -1},
			want: OpenOptions{SampleRate: defaultOpenSampleRate, MinFrames: defaultMinFrames, MaxFrames: defaultMaxFrames},
		},
		{
			name: "min above max",
			in:   OpenOptions{MinFrames: 512, MaxFrames: 64},
			want: OpenOptions{SampleRate: defaultOpenSampleRate, MinFrames: 64, MaxFrames: 64},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := test.in.withDefaults()
			if got.SampleRate != test.want.SampleRate ||
				got.MinFrames != test.want.MinFrames ||
				got.MaxFrames != test.want.MaxFrames {
				t.Errorf("withDefaults = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestActivateLimits(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if err := inst.Activate(48000, 1, core.MaxBlockFrames+1); err == nil {
		t.Fatal("Activate accepted more than MaxBlockFrames")
	}
	// minFrames > maxFrames is clamped by lib/clap instead of rejected.
	if err := inst.Activate(48000, 128, 64); err != nil {
		t.Fatalf("Activate with min > max: %v", err)
	}
	inst.Deactivate()
}

func TestActivateInvalidSampleRates(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	for _, rate := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0, -48000} {
		if err := inst.Activate(rate, 1, 64); err != nil {
			t.Fatalf("Activate(%v): %v", rate, err)
		}
		if got := inst.SampleRate(); got != defaultOpenSampleRate {
			t.Errorf("Activate(%v) sample rate = %v, want %v", rate, got, defaultOpenSampleRate)
		}
		inst.Deactivate()
	}
}

func TestProcessInputEventLimit(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	events := make([]MIDIEvent, core.MaxEventsPerBlock+1)
	for index := range events {
		events[index] = MIDIEvent{Frame: 0, Data: []byte{0x90, 60, 1}}
	}
	_, err = inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
		Events:  events,
	})
	if err == nil || !strings.Contains(err.Error(), "event limit") {
		t.Fatalf("over-limit process error = %v", err)
	}
	// The next, smaller batch must still work; a failed push must not leave
	// the event list in a permanently broken state.
	if _, err := inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
		Events:  []MIDIEvent{{Frame: 0, Data: []byte{0x90, 60, 1}}},
	}); err != nil {
		t.Fatalf("Process after over-limit batch: %v", err)
	}
}

func TestPendingParameterLimit(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	for index := 0; index < core.MaxParameters+8; index++ {
		inst.QueueParameter(1, 1)
	}
	if got := inst.PendingParameterCount(); got != core.MaxParameters {
		t.Fatalf("PendingParameterCount = %d, want %d", got, core.MaxParameters)
	}
	inst.QueueParameter(1, math.Inf(1))
	inst.QueueParameter(1, math.NaN())
	if got := inst.PendingParameterCount(); got != core.MaxParameters {
		t.Errorf("invalid values changed pending count to %d", got)
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if _, err := inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
	}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if got := inst.PendingParameterCount(); got != 0 {
		t.Errorf("PendingParameterCount after Process = %d", got)
	}
	if value, ok := inst.ParameterValue(1); !ok || value != 1 {
		t.Errorf("ParameterValue(1) = %v (%v)", value, ok)
	}
}

func TestProcessPartialError(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-process-error-after"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 16); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 48
	inputs := makeChannels(2, frames)
	outputs := makeChannels(2, frames)
	for channel := range inputs {
		for i := range inputs[channel] {
			inputs[channel][i] = 1
		}
	}
	result, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  inputs,
		Outputs: outputs,
	})
	if !errors.Is(err, core.ErrProcessFailed) {
		t.Fatalf("error = %v, want ErrProcessFailed", err)
	}
	if result.Status != int32(core.ProcessError) {
		t.Errorf("Status = %d, want process error", result.Status)
	}
	for channel := range outputs {
		for frame := 0; frame < 16; frame++ {
			if outputs[channel][frame] != 1 {
				t.Errorf("processed frame [%d][%d] = %v, want 1", channel, frame, outputs[channel][frame])
			}
		}
		for frame := 16; frame < frames; frame++ {
			if outputs[channel][frame] != 0 {
				t.Errorf("unprocessed frame [%d][%d] = %v, want 0", channel, frame, outputs[channel][frame])
			}
		}
	}
}

func TestProcessInputEventFrameBoundaries(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 16); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 32
	result, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  makeChannels(2, frames),
		Outputs: makeChannels(2, frames),
		Events: []MIDIEvent{
			{Frame: 15, Data: []byte{0x90, 60, 1}}, // last frame of block 0
			{Frame: 16, Data: []byte{0x90, 61, 1}}, // first frame of block 1
			{Frame: 31, Data: []byte{0x90, 62, 1}}, // last frame overall
		},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if len(result.Events) != 3 {
		t.Fatalf("events = %+v", result.Events)
	}
	for index, want := range []uint32{15, 16, 31} {
		if result.Events[index].Frame != want {
			t.Errorf("event %d frame = %d, want %d", index, result.Events[index].Frame, want)
		}
	}
}
