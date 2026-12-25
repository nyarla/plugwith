package vst3

import (
	"bytes"
	"errors"
	"sync"
	"testing"
)

func activatedFloatInstance(t *testing.T, maxFrames int) *Instance {
	t.Helper()
	instance := openFixtureInstance(t)
	if err := instance.Activate(48000, maxFrames, SampleFloat32); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	return instance
}

func activatedDoubleInstance(t *testing.T, maxFrames int) *Instance {
	t.Helper()
	instance := openFixtureInstance(t)
	if err := instance.Activate(48000, maxFrames, SampleFloat64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	return instance
}

func TestProcessFloatGain(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 64)
	if !instance.SetParameterValue(0, 0.25) {
		t.Fatal("SetParameterValue failed")
	}
	inputs := [][]float32{
		{1, 2, 3, 4},
		{-1, -2, -3, -4},
	}
	outputs := [][]float32{
		make([]float32, 4),
		make([]float32, 4),
	}
	events, err := instance.ProcessFloat(4, inputs, outputs, nil)
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("events = %+v", events)
	}
	want := [][]float32{{0.25, 0.5, 0.75, 1}, {-0.25, -0.5, -0.75, -1}}
	for ch := range want {
		for frame := range want[ch] {
			if diff := outputs[ch][frame] - want[ch][frame]; diff > 1e-6 || diff < -1e-6 {
				t.Errorf("outputs[%d][%d] = %v, want %v", ch, frame, outputs[ch][frame], want[ch][frame])
			}
		}
	}

	changes := instance.OutputParameterChanges()
	if len(changes) != 1 {
		t.Fatalf("OutputParameterChanges = %+v", changes)
	}
	if changes[0].ID != 0 || changes[0].SampleOffset != 0 || changes[0].Value != 0.25 {
		t.Errorf("output change = %+v", changes[0])
	}
}

func TestProcessDoubleGain(t *testing.T) {
	t.Parallel()
	instance := activatedDoubleInstance(t, 64)
	if !instance.SetParameterValue(0, 0.75) {
		t.Fatal("SetParameterValue failed")
	}
	inputs := [][]float64{{1, 2}, {3, 4}}
	outputs := [][]float64{make([]float64, 2), make([]float64, 2)}
	if _, err := instance.ProcessDouble(2, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	want := [][]float64{{0.75, 1.5}, {2.25, 3}}
	for ch := range want {
		for frame := range want[ch] {
			if outputs[ch][frame] != want[ch][frame] {
				t.Errorf("outputs[%d][%d] = %v, want %v", ch, frame, outputs[ch][frame], want[ch][frame])
			}
		}
	}
}

func TestProcessInPlace(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 16)
	if !instance.SetParameterValue(0, 0.5) {
		t.Fatal("SetParameterValue failed")
	}
	buffers := [][]float32{{1, 2, 3}, {4, 5, 6}}
	if _, err := instance.ProcessFloat(3, buffers, buffers, nil); err != nil {
		t.Fatalf("ProcessFloat in place: %v", err)
	}
	want := [][]float32{{0.5, 1, 1.5}, {2, 2.5, 3}}
	for ch := range want {
		for frame := range want[ch] {
			if buffers[ch][frame] != want[ch][frame] {
				t.Errorf("buffer[%d][%d] = %v, want %v", ch, frame, buffers[ch][frame], want[ch][frame])
			}
		}
	}
}

func TestProcessValidation(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 8)
	goodIn := [][]float32{make([]float32, 8), make([]float32, 8)}
	goodOut := [][]float32{make([]float32, 8), make([]float32, 8)}

	cases := []struct {
		name    string
		frames  int
		inputs  [][]float32
		outputs [][]float32
		want    string
	}{
		{"zero frames", 0, goodIn, goodOut, "positive"},
		{"negative frames", -1, goodIn, goodOut, "positive"},
		{"too many frames", 9, [][]float32{make([]float32, 9), make([]float32, 9)}, [][]float32{make([]float32, 9), make([]float32, 9)}, "block size"},
		{"too few inputs", 4, goodIn[:1], goodOut, "channel count"},
		{"too many inputs", 4, append(goodIn, make([]float32, 8)), goodOut, "channel count"},
		{"too few outputs", 4, goodIn, goodOut[:1], "channel count"},
		{"short input channel", 4, [][]float32{{1}, {1}}, goodOut, "input channel"},
		{"short output channel", 4, goodIn, [][]float32{{1}, {1}}, "output channel"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := instance.ProcessFloat(tc.frames, tc.inputs, tc.outputs, nil)
			if err == nil {
				t.Fatalf("ProcessFloat returned no error")
			}
			if !contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestProcessValidationDouble(t *testing.T) {
	t.Parallel()
	instance := activatedDoubleInstance(t, 8)
	goodIn := [][]float64{make([]float64, 8), make([]float64, 8)}
	goodOut := [][]float64{make([]float64, 8), make([]float64, 8)}
	if _, err := instance.ProcessDouble(9, [][]float64{make([]float64, 9), make([]float64, 9)},
		[][]float64{make([]float64, 9), make([]float64, 9)}, nil); err == nil {
		t.Error("ProcessDouble accepted a block larger than maxFrames")
	}
	if _, err := instance.ProcessDouble(4, goodIn[:1], goodOut, nil); err == nil {
		t.Error("ProcessDouble accepted the wrong channel count")
	}
	if _, err := instance.ProcessDouble(4, [][]float64{{1}, {1}}, goodOut, nil); err == nil {
		t.Error("ProcessDouble accepted a short input channel")
	}
}

func TestProcessMIDIEvents(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 64)
	inputs := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
	events := []MIDIEvent{
		{Frame: 1, Data: []byte{0x90, 60, 100}},
		{Frame: 2, Data: []byte{0x80, 60, 64}},
		{Frame: 3, Data: []byte{0xA0, 61, 50}},
		{Frame: 0, Data: []byte{0x90, 62, 0}},
		{Frame: 9, Data: []byte{0xB0, 7, 42}}, // no MIDI mapping: dropped
		{Frame: 2, Data: []byte{0xF0, 0x7D, 1, 2, 0xF7}},
	}
	got, err := instance.ProcessFloat(4, inputs, outputs, events)
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	want := []MIDIEvent{
		{Frame: 1, Data: []byte{0x90, 60, 100}},
		{Frame: 2, Data: []byte{0x80, 60, 64}},
		{Frame: 3, Data: []byte{0xA0, 61, 50}},
		{Frame: 0, Data: []byte{0x80, 62, 0}},
		{Frame: 2, Data: []byte{0xF0, 0x7D, 1, 2, 0xF7}},
	}
	if len(got) != len(want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	for index := range want {
		if got[index].Frame != want[index].Frame || !bytes.Equal(got[index].Data, want[index].Data) {
			t.Errorf("event[%d] = %+v, want %+v", index, got[index], want[index])
		}
	}
	// OutputEvents can be read again until the next process call.
	again := instance.OutputEvents()
	if len(again) != len(want) {
		t.Errorf("OutputEvents = %+v", again)
	}
}

func TestProcessMIDIEventFrameClamp(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 64)
	inputs := [][]float32{{0, 0}, {0, 0}}
	outputs := [][]float32{make([]float32, 2), make([]float32, 2)}
	got, err := instance.ProcessFloat(2, inputs, outputs, []MIDIEvent{
		{Frame: 99, Data: []byte{0x90, 64, 64}},
		{Frame: 0x80000000, Data: []byte{0x90, 65, 64}},
		{Frame: 0xFFFFFFFF, Data: []byte{0x90, 66, 64}},
	})
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("events = %+v", got)
	}
	for index := range got {
		if got[index].Frame != 1 {
			t.Errorf("event[%d] frame = %d, want 1", index, got[index].Frame)
		}
	}
}

func TestProcessEmptyAndOversizedMIDIEvent(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 64)
	inputs := [][]float32{{0}, {0}}
	outputs := [][]float32{make([]float32, 1), make([]float32, 1)}
	// An empty event is ignored. An oversized one is truncated to the bridge
	// capacity; the fixture echoes it and the host sees exactly that size.
	oversized := make([]byte, maxMIDIEventSize+10)
	oversized[0] = 0xF0
	for index := 1; index < len(oversized)-1; index++ {
		oversized[index] = byte(index)
	}
	oversized[len(oversized)-1] = 0xF7
	got, err := instance.ProcessFloat(1, inputs, outputs, []MIDIEvent{
		{Frame: 0, Data: nil},
		{Frame: 0, Data: oversized},
	})
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("events = %d, want 1", len(got))
	}
	if len(got[0].Data) != maxMIDIEventSize {
		t.Errorf("event size = %d, want %d", len(got[0].Data), maxMIDIEventSize)
	}
}

func TestProcessContext(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 64)
	ctx := ProcessContext{
		State:                 ProcessPlaying | ProcessTempoValid | ProcessTimeSigValid,
		ProjectTimeSamples:    1000,
		ContinuousTimeSamples: 900,
		Tempo:                 90,
		TimeSigNumerator:      3,
		TimeSigDenominator:    4,
		ProjectTimeMusic:      4,
		BarPositionMusic:      2,
	}
	instance.SetProcessContext(ctx)
	inputs := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	outputs := [][]float32{make([]float32, 4), make([]float32, 4)}
	if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	state, err := instance.ComponentState()
	if err != nil {
		t.Fatalf("ComponentState: %v", err)
	}
	parsed := parseComponentState(t, state)
	if parsed.ProjectTime != 1000 || parsed.Tempo != 90 || parsed.State != ctx.State {
		t.Errorf("process context in state = %+v", parsed)
	}
	used := instance.ProcessContext()
	if used.ProjectTimeSamples != 1000 || used.Tempo != 90 || used.TimeSigNumerator != 3 {
		t.Errorf("ProcessContext = %+v", used)
	}

	// The library advances project and continuous time after each block.
	if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
		t.Fatalf("second ProcessFloat: %v", err)
	}
	state, err = instance.ComponentState()
	if err != nil {
		t.Fatal(err)
	}
	parsed = parseComponentState(t, state)
	if parsed.ProjectTime != 1004 {
		t.Errorf("second project time = %d, want 1004", parsed.ProjectTime)
	}
}

func TestDeactivateStopsProcessing(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 8)
	instance.Deactivate()
	if instance.IsActive() {
		t.Fatal("Deactivate left the instance active")
	}
	_, err := instance.ProcessFloat(1, [][]float32{{0}, {0}}, [][]float32{{0}, {0}}, nil)
	if !errors.Is(err, ErrNotActivated) {
		t.Errorf("Process after Deactivate = %v, want ErrNotActivated", err)
	}
}

func contains(value, substring string) bool {
	return bytes.Contains([]byte(value), []byte(substring))
}

func TestProcessFrameBoundaries(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	if err := instance.Activate(48000, 1, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	if _, err := instance.ProcessFloat(1, [][]float32{{1}, {2}}, [][]float32{{0}, {0}}, nil); err != nil {
		t.Errorf("ProcessFloat at maxFrames: %v", err)
	}
	if _, err := instance.ProcessFloat(2, [][]float32{{1, 2}, {2, 3}}, [][]float32{{0, 0}, {0, 0}}, nil); err == nil {
		t.Error("ProcessFloat above maxFrames succeeded")
	}

	instance2 := openFixtureInstance(t)
	if err := instance2.Activate(48000, 4, SampleFloat32); err != nil {
		t.Fatal(err)
	}
	if _, err := instance2.ProcessFloat(4, [][]float32{{1, 1, 1, 1}, {1, 1, 1, 1}}, [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}, nil); err != nil {
		t.Errorf("ProcessFloat with frames == maxFrames: %v", err)
	}
}

func TestConcurrentProcess(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 16)
	if !instance.SetParameterValue(0, 0.5) {
		t.Fatal("SetParameterValue failed")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			inputs := [][]float32{make([]float32, 16), make([]float32, 16)}
			outputs := [][]float32{make([]float32, 16), make([]float32, 16)}
			for iteration := 0; iteration < 50; iteration++ {
				if _, err := instance.ProcessFloat(16, inputs, outputs, nil); err != nil {
					errs <- err
					return
				}
			}
		}(worker)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for iteration := 0; iteration < 50; iteration++ {
			instance.SetParameterValue(0, float64(iteration%100)/100)
			instance.TakeParameterChanges()
			instance.TakeRestartFlags()
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent ProcessFloat: %v", err)
	}
}

func TestOutputEventsAfterDeactivateAndClose(t *testing.T) {
	t.Parallel()
	instance := activatedFloatInstance(t, 8)
	inputs := [][]float32{{0}, {0}}
	outputs := [][]float32{{0}, {0}}
	events, err := instance.ProcessFloat(1, inputs, outputs, []MIDIEvent{
		{Frame: 0, Data: []byte{0x90, 60, 100}},
	})
	if err != nil || len(events) != 1 {
		t.Fatalf("ProcessFloat events = %+v, %v", events, err)
	}
	changes := instance.OutputParameterChanges()
	if len(changes) != 1 {
		t.Errorf("OutputParameterChanges = %+v", changes)
	}
	instance.Deactivate()
	// Output data is documented as valid until the next process call, so
	// Deactivate itself does not clear it.
	if events := instance.OutputEvents(); len(events) != 1 {
		t.Errorf("OutputEvents after Deactivate = %+v", events)
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	if events := instance.OutputEvents(); events != nil {
		t.Errorf("OutputEvents after Close = %+v", events)
	}
	if changes := instance.OutputParameterChanges(); changes != nil {
		t.Errorf("OutputParameterChanges after Close = %+v", changes)
	}
}

// TestProcessReusesChannelPointerBuffers pins the X-06 behavior: the channel
// pointer arrays are allocated at Activate and reused by every process call
// instead of being malloc'd per block.
func TestProcessReusesChannelPointerBuffers(t *testing.T) {
	t.Parallel()
	instance := openFixtureInstance(t)
	info := instance.Info()
	if info.Inputs <= 0 || info.Outputs <= 0 {
		t.Skipf("fixture has %d inputs and %d outputs", info.Inputs, info.Outputs)
	}
	if err := instance.Activate(48000, 64, SampleFloat32); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	inPtrs := instance.inPtrs
	outPtrs := instance.outPtrs
	if inPtrs == nil || outPtrs == nil {
		t.Fatalf("channel pointers after Activate = %v/%v, want both allocated", inPtrs, outPtrs)
	}

	inputs := make([][]float32, info.Inputs)
	outputs := make([][]float32, info.Outputs)
	for ch := range inputs {
		inputs[ch] = make([]float32, 4)
	}
	for ch := range outputs {
		outputs[ch] = make([]float32, 4)
	}
	for i := 0; i < 4; i++ {
		if _, err := instance.ProcessFloat(4, inputs, outputs, nil); err != nil {
			t.Fatalf("ProcessFloat: %v", err)
		}
		if instance.inPtrs != inPtrs || instance.outPtrs != outPtrs {
			t.Fatalf("process call %d replaced the channel pointer arrays", i)
		}
	}

	instance.Deactivate()
	if instance.inPtrs != nil || instance.outPtrs != nil {
		t.Error("Deactivate kept the channel pointer arrays")
	}
}
