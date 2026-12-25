package clap

import (
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	core "github.com/nyarla/plugwith/lib/clap"
)

func TestProcessCopiesAudioAndEvents(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{SampleRate: 48000, MaxFrames: 512})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 512); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 128
	inL := make([]float32, frames)
	inR := make([]float32, frames)
	outL := make([]float32, frames)
	outR := make([]float32, frames)
	for i := 0; i < frames; i++ {
		inL[i] = float32(i) / frames
		inR[i] = -float32(i) / frames
	}
	events := []MIDIEvent{
		{Frame: 10, Data: []byte{0x90, 60, 100}},
		{Frame: 20, Data: []byte{0xB0, 7, 64}},
		{Frame: 30, Data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
		{Frame: 40, Data: []byte{0xC0, 5}},
		{Frame: 50, Data: []byte{0x80, 60, 0}},
	}
	result, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  [][]float32{inL, inR},
		Outputs: [][]float32{outL, outR},
		Events:  events,
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if result.Status != int32(core.ProcessContinue) {
		t.Errorf("Status = %d", result.Status)
	}
	for i := 0; i < frames; i++ {
		if outL[i] != inL[i] || outR[i] != inR[i] {
			t.Fatalf("sample %d = %v/%v, want %v/%v", i, outL[i], outR[i], inL[i], inR[i])
		}
	}

	want := []MIDIEvent{
		{Frame: 10, Data: []byte{0x90, 60, 100}},
		{Frame: 20, Data: []byte{0xB0, 7, 64}},
		{Frame: 30, Data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
		{Frame: 40, Data: []byte{0xC0, 5}},
		{Frame: 50, Data: []byte{0x80, 60, 0}},
	}
	if len(result.Events) != len(want) {
		t.Fatalf("events = %v, want %v", result.Events, want)
	}
	for index := range want {
		if result.Events[index].Frame != want[index].Frame ||
			string(result.Events[index].Data) != string(want[index].Data) {
			t.Errorf("event %d = %+v, want %+v", index, result.Events[index], want[index])
		}
	}
}

func TestProcessSplitsLargeBlocks(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(44100, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 200
	const value = float32(0.25)
	inputs := makeChannels(2, frames)
	outputs := makeChannels(2, frames)
	for channel := range inputs {
		for i := range inputs[channel] {
			inputs[channel][i] = value
		}
	}
	result, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  inputs,
		Outputs: outputs,
		Events: []MIDIEvent{
			{Frame: 10, Data: []byte{0x90, 60, 100}},
			{Frame: 100, Data: []byte{0xB0, 7, 64}},
			{Frame: 130, Data: []byte{0x80, 60, 0}},
		},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	for channel := 0; channel < 2; channel++ {
		for i, sample := range outputs[channel] {
			if sample != value {
				t.Fatalf("out[%d][%d] = %v, want %v", channel, i, sample, value)
			}
		}
	}
	if result.Status != int32(core.ProcessContinue) {
		t.Errorf("Status = %d", result.Status)
	}
	wantFrames := []uint32{10, 100, 130}
	if len(result.Events) != len(wantFrames) {
		t.Fatalf("events = %+v", result.Events)
	}
	for index, frame := range wantFrames {
		if result.Events[index].Frame != frame {
			t.Errorf("event %d frame = %d, want %d", index, result.Events[index].Frame, frame)
		}
	}
	// The last plugin call starts at 192 frames, after three full 64-frame
	// chunks. The fixture exposes that steady_time through parameter 7.
	if value, ok := inst.ParameterValue(7); !ok || value != 192 {
		t.Errorf("steady time = %v (%v), want 192", value, ok)
	}
}

func TestProcessEventTimeFiltering(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(44100, 1, 32); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	result, err := inst.Process(ProcessFrame{
		Frames:  100,
		Inputs:  makeChannels(2, 100),
		Outputs: makeChannels(2, 100),
		Events: []MIDIEvent{
			{Frame: 0, Data: []byte{0x90, 60, 1}},
			{Frame: 99, Data: []byte{0x90, 61, 1}},
			{Frame: 100, Data: []byte{0x90, 62, 1}},
			{Frame: 500, Data: []byte{0x90, 63, 1}},
		},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if len(result.Events) != 2 {
		t.Fatalf("events = %+v, want the two in-range events", result.Events)
	}
	if result.Events[0].Frame != 0 || result.Events[1].Frame != 99 {
		t.Errorf("event frames = %d/%d", result.Events[0].Frame, result.Events[1].Frame)
	}
}

func TestProcessValidation(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	_, err = inst.Process(ProcessFrame{Frames: 8, Inputs: makeChannels(2, 8), Outputs: makeChannels(2, 8)})
	if !errors.Is(err, core.ErrNotActivated) {
		t.Errorf("process before activate = %v, want ErrNotActivated", err)
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	_, err = inst.Process(ProcessFrame{
		Frames:  8,
		Inputs:  makeChannels(1, 8),
		Outputs: makeChannels(2, 8),
	})
	if err == nil || !strings.Contains(err.Error(), "input channels") {
		t.Errorf("wrong input count = %v", err)
	}
	_, err = inst.Process(ProcessFrame{
		Frames:  8,
		Inputs:  makeChannels(2, 8),
		Outputs: makeChannels(1, 8),
	})
	if err == nil || !strings.Contains(err.Error(), "output channels") {
		t.Errorf("wrong output count = %v", err)
	}
	short := makeChannels(2, 8)
	short[0] = short[0][:7]
	_, err = inst.Process(ProcessFrame{
		Frames:  8,
		Inputs:  short,
		Outputs: makeChannels(2, 8),
	})
	if err == nil || !strings.Contains(err.Error(), "input channel 0") {
		t.Errorf("short input = %v", err)
	}
	outputs := makeChannels(2, 8)
	outputs[1] = outputs[1][:7]
	_, err = inst.Process(ProcessFrame{
		Frames:  8,
		Inputs:  makeChannels(2, 8),
		Outputs: outputs,
	})
	if err == nil || !strings.Contains(err.Error(), "output channel 1") {
		t.Errorf("short output = %v", err)
	}
	_, err = inst.Process(ProcessFrame{
		Frames:  -1,
		Inputs:  makeChannels(2, 8),
		Outputs: makeChannels(2, 8),
	})
	if err == nil {
		t.Error("negative frame count was accepted")
	}

	result, err := inst.Process(ProcessFrame{
		Frames:  0,
		Inputs:  makeChannels(2, 8),
		Outputs: makeChannels(2, 8),
		Events:  []MIDIEvent{{Frame: 0, Data: []byte{0x90, 60, 1}}},
	})
	if err != nil {
		t.Fatalf("zero frames: %v", err)
	}
	if len(result.Events) != 0 {
		t.Errorf("zero-frame events = %+v", result.Events)
	}

	inst.Deactivate()
	_, err = inst.Process(ProcessFrame{Frames: 8, Inputs: makeChannels(2, 8), Outputs: makeChannels(2, 8)})
	if !errors.Is(err, core.ErrNotActivated) {
		t.Errorf("process after deactivate = %v", err)
	}
}

func TestProcessInPlace(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	inst.QueueParameter(1, -6)
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 64
	buffer := makeChannels(2, frames)
	for channel := range buffer {
		for i := range buffer[channel] {
			buffer[channel][i] = 1
		}
	}
	if _, err := inst.Process(ProcessFrame{
		Frames:  frames,
		Inputs:  buffer,
		Outputs: buffer,
	}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	want := math.Pow(10, -6.0/20.0)
	for channel := range buffer {
		for i, sample := range buffer[channel] {
			if math.Abs(float64(sample)-want) > 1e-5 {
				t.Fatalf("in-place out[%d][%d] = %v, want %v", channel, i, sample, want)
			}
		}
	}
}

func TestProcessQueueParameter(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	inst.QueueParameter(1, -20)
	inst.QueueParameter(2, 1.4)
	inst.QueueParameter(3, 1)   // read-only
	inst.QueueParameter(999, 1) // unknown
	inst.QueueParameter(1, math.NaN())
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inputs := makeChannels(2, 64)
	outputs := makeChannels(2, 64)
	for channel := range inputs {
		for i := range inputs[channel] {
			inputs[channel][i] = 1
		}
	}
	if _, err := inst.Process(ProcessFrame{Frames: 64, Inputs: inputs, Outputs: outputs}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if value, ok := inst.ParameterValue(1); !ok || value != -20 {
		t.Errorf("gain value = %v (%v), want -20", value, ok)
	}
	if value, ok := inst.ParameterValue(2); !ok || value != 1 {
		t.Errorf("mode value = %v (%v), want rounded 1", value, ok)
	}
	if value, ok := inst.ParameterValue(3); !ok || value != 0 {
		t.Errorf("read-only value = %v (%v), want 0", value, ok)
	}
	want := math.Pow(10, -20.0/20.0)
	if math.Abs(float64(outputs[0][0])-want) > 1e-6 {
		t.Errorf("output = %v, want %v", outputs[0][0], want)
	}

	// A value beyond the range is clamped, as the old adapter documented.
	inst.QueueParameter(1, 100)
	if _, err := inst.Process(ProcessFrame{Frames: 64, Inputs: inputs, Outputs: outputs}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if value, ok := inst.ParameterValue(1); !ok || value != 20 {
		t.Errorf("clamped gain = %v (%v), want 20", value, ok)
	}
}

func TestProcessStatusValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		fixture string
		status  int32
		wantErr error
	}{
		{fixture: "gain-process-error", status: 0, wantErr: core.ErrProcessFailed},
		{fixture: "gain-process-notquiet", status: 2},
		{fixture: "gain-process-tail", status: 3},
		{fixture: "gain-process-sleep", status: 4},
	}
	for _, test := range tests {
		t.Run(test.fixture, func(t *testing.T) {
			inst, err := Open(fixtureModule(t, test.fixture), OpenOptions{})
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer inst.Close()
			if err := inst.Activate(48000, 1, 64); err != nil {
				t.Fatalf("Activate: %v", err)
			}
			result, err := inst.Process(ProcessFrame{
				Frames:  16,
				Inputs:  makeChannels(2, 16),
				Outputs: makeChannels(2, 16),
			})
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("error = %v, want %v", err, test.wantErr)
				}
			} else if err != nil {
				t.Fatalf("Process: %v", err)
			}
			if result.Status != test.status {
				t.Errorf("Status = %d, want %d", result.Status, test.status)
			}
		})
	}
}

func TestProcessReset(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	for cycle := 0; cycle < 2; cycle++ {
		if _, err := inst.Process(ProcessFrame{
			Frames:  64,
			Inputs:  makeChannels(2, 64),
			Outputs: makeChannels(2, 64),
		}); err != nil {
			t.Fatalf("Process %d: %v", cycle, err)
		}
	}
	if value, ok := inst.ParameterValue(7); !ok || value != 64 {
		t.Errorf("steady time = %v (%v), want 64", value, ok)
	}
	inst.Reset()
	if _, err := inst.Process(ProcessFrame{
		Frames:  64,
		Inputs:  makeChannels(2, 64),
		Outputs: makeChannels(2, 64),
	}); err != nil {
		t.Fatalf("Process after Reset: %v", err)
	}
	if value, ok := inst.ParameterValue(7); !ok || value != 0 {
		t.Errorf("steady time after Reset = %v (%v), want 0", value, ok)
	}
}

func TestConcurrentProcess(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inputs := makeChannels(2, 64)
			outputs := makeChannels(2, 64)
			for i := 0; i < 32; i++ {
				if _, err := inst.Process(ProcessFrame{
					Frames:  64,
					Inputs:  inputs,
					Outputs: outputs,
				}); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent Process: %v", err)
	}
}

func TestProcessDoubleCopiesAudio(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{SampleRate: 48000, MaxFrames: 64})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if !inst.SupportsDouble() {
		t.Fatal("gain fixture does not report 64-bit audio")
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	// The activated maximum is 64, so this block exercises the split that
	// lib/clap does when a process call is larger than the maximum.
	const frames = 128
	inputs := [][]float64{make([]float64, frames), make([]float64, frames)}
	outputs := [][]float64{make([]float64, frames), make([]float64, frames)}
	for i := 0; i < frames; i++ {
		inputs[0][i] = float64(i) / frames
		inputs[1][i] = -float64(i) / frames
	}
	result, err := inst.ProcessDouble(DoubleFrame{
		Frames:  frames,
		Inputs:  inputs,
		Outputs: outputs,
	})
	if err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	if result.Status != int32(core.ProcessContinue) {
		t.Errorf("Status = %d", result.Status)
	}
	for channel := range inputs {
		for i := range inputs[channel] {
			if outputs[channel][i] != inputs[channel][i] {
				t.Fatalf("output[%d][%d] = %v, want %v", channel, i, outputs[channel][i], inputs[channel][i])
			}
		}
	}
}

func TestProcessDoubleRequiresEveryPort(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-partial64"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.SupportsDouble() {
		t.Fatal("a plugin with one 32-bit-only audio port reports 64-bit support")
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inputs := [][]float64{make([]float64, 16), make([]float64, 16)}
	outputs := [][]float64{make([]float64, 16), make([]float64, 16)}
	if _, err := inst.ProcessDouble(DoubleFrame{Frames: 16, Inputs: inputs, Outputs: outputs}); err == nil {
		t.Fatal("ProcessDouble accepted a plugin with a 32-bit-only port")
	}
}

func TestProcessDoubleUnsupported(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-no64"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if inst.SupportsDouble() {
		t.Fatal("gain-no64 reports 64-bit audio")
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inputs := [][]float64{make([]float64, 16), make([]float64, 16)}
	outputs := [][]float64{make([]float64, 16), make([]float64, 16)}
	if _, err := inst.ProcessDouble(DoubleFrame{Frames: 16, Inputs: inputs, Outputs: outputs}); err == nil {
		t.Fatal("ProcessDouble accepted a plugin without 64-bit audio")
	}
}

func TestProcessSleepStopsSplittingTheBlock(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-process-sleep"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 128
	inputs := makeChannels(2, frames)
	outputs := makeChannels(2, frames)
	for channel := range inputs {
		for i := range inputs[channel] {
			inputs[channel][i] = 1
		}
	}
	result, err := inst.Process(ProcessFrame{Frames: frames, Inputs: inputs, Outputs: outputs})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if result.Status != int32(core.ProcessSleep) {
		t.Errorf("Status = %d, want sleep", result.Status)
	}
	for channel := range outputs {
		for i := 0; i < 64; i++ {
			if outputs[channel][i] != 1 {
				t.Fatalf("processed sample %d = %v, want 1", i, outputs[channel][i])
			}
		}
		for i := 64; i < frames; i++ {
			if outputs[channel][i] != 0 {
				t.Fatalf("sleeping tail sample %d = %v, want silence", i, outputs[channel][i])
			}
		}
	}

	// The skipped frames still advance steady_time: the next call must see
	// the full 128 frames, not only the 64 that were processed.
	if _, err := inst.Process(ProcessFrame{Frames: 64, Inputs: inputs[:2], Outputs: outputs[:2]}); err != nil {
		t.Fatalf("second Process: %v", err)
	}
	steady, ok := inst.ParameterValue(7)
	if !ok || steady != 128 {
		t.Errorf("steady_time after a sleeping block = %v (%v), want 128", steady, ok)
	}
}

func TestProcessTailKeepsSplittingTheBlock(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-process-tail"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	const frames = 128
	inputs := makeChannels(2, frames)
	outputs := makeChannels(2, frames)
	for channel := range inputs {
		for i := range inputs[channel] {
			inputs[channel][i] = 1
		}
	}
	result, err := inst.Process(ProcessFrame{Frames: frames, Inputs: inputs, Outputs: outputs})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if result.Status != int32(core.ProcessTail) {
		t.Errorf("Status = %d, want tail", result.Status)
	}
	for channel := range outputs {
		for i := range outputs[channel] {
			if outputs[channel][i] != 1 {
				t.Fatalf("tail sample %d = %v, want 1", i, outputs[channel][i])
			}
		}
	}
}

func TestProcessRejectsMoreEventsThanTheBlockLimit(t *testing.T) {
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
		events[index] = MIDIEvent{Frame: 0, Data: []byte{0xB0, 7, 64}}
	}
	_, err = inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
		Events:  events,
	})
	if err == nil || !strings.Contains(err.Error(), "event limit") {
		t.Fatalf("Process error = %v, want an event limit error", err)
	}
}

func TestProcessConvertsNotesForCLAPOnlyDialects(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain-clapnotes"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	inputs := makeChannels(2, 16)
	outputs := makeChannels(2, 16)
	result, err := inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  inputs,
		Outputs: outputs,
		Events: []MIDIEvent{
			{Frame: 2, Data: []byte{0x90, 60, 100}},
			{Frame: 4, Data: []byte{0x80, 60, 0}},
			{Frame: 6, Data: []byte{0x90, 62, 0}},
			{Frame: 8, Data: []byte{0xB0, 7, 64}},
			{Frame: 10, Data: []byte{0xF0, 0x7D, 0x01, 0xF7}},
		},
	})
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	want := []MIDIEvent{
		{Frame: 2, Data: []byte{0x90, 60, 100}},
		{Frame: 4, Data: []byte{0x80, 60, 0}},
		{Frame: 6, Data: []byte{0x80, 62, 0}},
	}
	if len(result.Events) != len(want) {
		t.Fatalf("events = %+v, want %+v", result.Events, want)
	}
	for index := range want {
		if result.Events[index].Frame != want[index].Frame ||
			string(result.Events[index].Data) != string(want[index].Data) {
			t.Errorf("event %d = %+v, want %+v", index, result.Events[index], want[index])
		}
	}
}
