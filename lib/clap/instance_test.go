package clap

import (
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"
)

func openFixture(t *testing.T, name string, opts OpenOptions) *Instance {
	t.Helper()
	inst, err := OpenPlugin(fixtureModule(t, name), "", opts)
	if err != nil {
		t.Fatalf("OpenPlugin(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	return inst
}

func activateFixture(t *testing.T, inst *Instance) {
	t.Helper()
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
}

func TestOpenAndProcessSmoke(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	info := inst.Info()
	if info.Format != Format || info.Name != "Gain" {
		t.Fatalf("Info = %+v", info)
	}
	if info.Inputs != 2 || info.Outputs != 2 {
		t.Fatalf("channels = %d/%d, want 2/2", info.Inputs, info.Outputs)
	}
	if !info.DoubleProcessing {
		t.Fatal("fixture should support 64-bit audio")
	}
	if info.LatencySamples != 64 || info.TailSamples != 128 {
		t.Fatalf("latency/tail = %d/%d", info.LatencySamples, info.TailSamples)
	}
	if !info.HasEditor {
		t.Fatal("fixture should expose clap.gui")
	}
	activateFixture(t, inst)
	in := [][]float32{{1, 2, 3, 4}, {5, 6, 7, 8}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	result, err := inst.ProcessFloat(4, in, out, nil)
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if result.Status != ProcessContinue {
		t.Fatalf("status = %d", result.Status)
	}
	for channel := range in {
		for frame := range in[channel] {
			if out[channel][frame] != in[channel][frame] {
				t.Fatalf("out[%d][%d] = %v, want %v", channel, frame, out[channel][frame], in[channel][frame])
			}
		}
	}
	if len(result.Events) < 2 {
		t.Fatalf("output events = %d, want at least the two automation events", len(result.Events))
	}
}

func TestProcessGainAndPendingParameter(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	if !inst.SetParameterValue(1, -6) {
		t.Fatal("SetParameterValue failed")
	}
	if inst.PendingParameterCount() != 1 {
		t.Fatalf("PendingParameterCount = %d", inst.PendingParameterCount())
	}
	value, ok := inst.ParameterValue(1)
	if !ok || value != 0 {
		t.Fatalf("ParameterValue before process = %v, %v", value, ok)
	}
	in := [][]float32{{1, 1, 1, 1}, {1, 1, 1, 1}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	result, err := inst.ProcessFloat(4, in, out, nil)
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if inst.PendingParameterCount() != 0 {
		t.Fatalf("pending parameter was not consumed")
	}
	value, ok = inst.ParameterValue(1)
	if !ok || math.Abs(value-(-6)) > 1e-9 {
		t.Fatalf("ParameterValue after process = %v, %v", value, ok)
	}
	want := math.Pow(10, -6.0/20.0)
	for channel := range out {
		for frame := range out[channel] {
			if math.Abs(float64(out[channel][frame])-want) > 1e-5 {
				t.Fatalf("out[%d][%d] = %v, want %v", channel, frame, out[channel][frame], want)
			}
		}
	}
	found := false
	for _, event := range result.Events {
		if event.Type == EventParamValue && event.ParamID == 1 && math.Abs(event.Value-(-6)) < 1e-9 {
			found = true
		}
	}
	if !found {
		t.Fatal("plugin did not emit the gain parameter automation event")
	}
}

func TestSetParameterValidation(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if inst.SetParameterValue(3, 1) {
		t.Fatal("read-only parameter accepted a value")
	}
	if inst.SetParameterValue(999, 1) {
		t.Fatal("unknown parameter accepted a value")
	}
	if inst.SetParameterValue(1, math.NaN()) || inst.SetParameterValue(1, math.Inf(1)) {
		t.Fatal("non-finite value accepted")
	}
	if !inst.SetParameterValue(1, 100) || !inst.SetParameterValue(2, 1.4) {
		t.Fatal("valid value rejected")
	}
	activateFixture(t, inst)
	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatal(err)
	}
	if value, _ := inst.ParameterValue(1); value != 20 {
		t.Fatalf("clamped gain = %v, want 20", value)
	}
	if value, _ := inst.ParameterValue(2); value != 1 {
		t.Fatalf("stepped mode = %v, want 1", value)
	}
	_ = inst.Close()
	if inst.SetParameterValue(1, 0) {
		t.Fatal("closed instance accepted a parameter")
	}
}

func TestProcessDouble(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if !inst.SupportsDouble() {
		t.Fatal("fixture does not advertise 64-bit audio")
	}
	activateFixture(t, inst)
	in := [][]float64{{1, 2, 3, 4}, {5, 6, 7, 8}}
	out := [][]float64{{0, 0, 0, 0}, {0, 0, 0, 0}}
	result, err := inst.ProcessDouble(4, in, out, nil)
	if err != nil {
		t.Fatalf("ProcessDouble: %v", err)
	}
	if result.Status != ProcessContinue {
		t.Fatalf("status = %d", result.Status)
	}
	for channel := range in {
		for frame := range in[channel] {
			if out[channel][frame] != in[channel][frame] {
				t.Fatalf("out[%d][%d] = %v, want %v", channel, frame, out[channel][frame], in[channel][frame])
			}
		}
	}
}

func TestProcessDoubleUnsupported(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-no64", OpenOptions{})
	if inst.SupportsDouble() {
		t.Fatal("gain-no64 advertised 64-bit audio")
	}
	activateFixture(t, inst)
	in := [][]float64{{0, 0}, {0, 0}}
	out := [][]float64{{0, 0}, {0, 0}}
	if _, err := inst.ProcessDouble(2, in, out, nil); !errors.Is(err, ErrUnsupportedSampleFormat) {
		t.Fatalf("ProcessDouble = %v, want ErrUnsupportedSampleFormat", err)
	}
}

func TestProcessMultiPort(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-multi", OpenOptions{})
	info := inst.Info()
	if info.Inputs != 3 || info.Outputs != 3 {
		t.Fatalf("channels = %d/%d", info.Inputs, info.Outputs)
	}
	if len(info.AudioInputs) != 2 || len(info.AudioOutputs) != 2 {
		t.Fatalf("ports = %d/%d", len(info.AudioInputs), len(info.AudioOutputs))
	}
	if info.AudioInputs[1].PortType != PortMono || info.AudioInputs[1].ChannelCount != 1 {
		t.Fatalf("second input = %+v", info.AudioInputs[1])
	}
	activateFixture(t, inst)
	in := [][]float32{{1, 2, 3, 4}, {5, 6, 7, 8}, {9, 10, 11, 12}}
	out := make([][]float32, 3)
	for channel := range out {
		out[channel] = make([]float32, 4)
	}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatal(err)
	}
	for channel := range in {
		for frame := range in[channel] {
			if out[channel][frame] != in[channel][frame] {
				t.Fatalf("out[%d][%d] = %v, want %v", channel, frame, out[channel][frame], in[channel][frame])
			}
		}
	}
}

func TestProcessNoAudioPorts(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain-noaudio", OpenOptions{})
	info := inst.Info()
	if info.Inputs != 0 || info.Outputs != 0 {
		t.Fatalf("channels = %d/%d", info.Inputs, info.Outputs)
	}
	if len(info.NoteInputs) != 1 || len(info.NoteOutputs) != 1 {
		t.Fatalf("note ports = %d/%d", len(info.NoteInputs), len(info.NoteOutputs))
	}
	activateFixture(t, inst)
	event := NoteEvent(EventNoteOn, 1, 0, 2, 64, 0.75)
	result, err := inst.ProcessFloat(4, nil, nil, []Event{event})
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	found := false
	for _, got := range result.Events {
		if got.Type == EventNoteOn && got.Port == 0 && got.Channel == 2 && got.Key == 64 && got.Velocity == 0.75 {
			found = true
		}
	}
	if !found {
		t.Fatalf("note event was not echoed: %+v", result.Events)
	}
}

func TestProcessBlockSplitAndEventOffset(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst) // max 64 frames
	frames := 200
	in := make([][]float32, 2)
	out := make([][]float32, 2)
	for channel := 0; channel < 2; channel++ {
		in[channel] = make([]float32, frames)
		out[channel] = make([]float32, frames)
		for frame := range in[channel] {
			in[channel][frame] = float32(channel*1000 + frame)
		}
	}
	event := MIDIEvent(150, 0, []byte{0x90, 60, 100})
	result, err := inst.ProcessFloat(frames, in, out, []Event{event})
	if err != nil {
		t.Fatal(err)
	}
	for channel := range in {
		for frame := range in[channel] {
			if out[channel][frame] != in[channel][frame] {
				t.Fatalf("out[%d][%d] = %v, want %v", channel, frame, out[channel][frame], in[channel][frame])
			}
		}
	}
	found := false
	for _, got := range result.Events {
		if got.Type == EventMIDI && got.Time == 150 && len(got.Data) == 3 && got.Data[0] == 0x90 {
			found = true
		}
	}
	if !found {
		t.Fatalf("event at frame 150 was not echoed at the right time: %+v", result.Events)
	}
	last := uint32(0)
	for _, got := range result.Events {
		if got.Time < last {
			t.Fatalf("output events are not sorted: %d after %d", got.Time, last)
		}
		last = got.Time
	}
	if value, _ := inst.ParameterValue(7); value != float64(frames-8) {
		t.Fatalf("steady time = %v, want %d", value, frames-8)
	}
}

func TestProcessEvents(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	events := []Event{
		NoteEvent(EventNoteOn, 0, 0, 1, 60, 0.5),
		{Type: EventNoteExpression, Time: 1, NoteID: -1, Port: 0, Channel: 1, Key: 60, ExpressionID: NoteExpressionVolume, Value: 0.8},
		{Type: EventParamGestureBegin, Time: 1, ParamID: 1},
		ParamValueEvent(1, -3),
		{Type: EventParamMod, Time: 2, ParamID: 1, NoteID: -1, Port: -1, Channel: -1, Key: -1, Value: 0.25},
		{Type: EventParamGestureEnd, Time: 2, ParamID: 1},
		MIDIEvent(3, 0, []byte{0x90, 61, 99}),
		SysExEvent(3, 0, []byte{0xF0, 0x7D, 0x01, 0xF7}),
		{Type: EventMIDI2, Time: 3, Port: 0, MIDI2: [4]uint32{0x40903D00, 0x12345678, 0xAABBCCDD, 0x01020304}},
	}
	events[3].Time = 1
	in := [][]float32{{1, 1, 1, 1}, {1, 1, 1, 1}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	result, err := inst.ProcessFloat(4, in, out, events)
	if err != nil {
		t.Fatal(err)
	}
	checks := map[EventType]bool{}
	for _, event := range result.Events {
		switch event.Type {
		case EventNoteOn:
			if event.Time == 0 && event.Port == 0 && event.Channel == 1 && event.Key == 60 && event.Velocity == 0.5 {
				checks[EventNoteOn] = true
			}
		case EventNoteExpression:
			if event.Time == 1 && event.ExpressionID == NoteExpressionVolume && event.Value == 0.8 {
				checks[EventNoteExpression] = true
			}
		case EventParamGestureBegin:
			if event.Time == 1 && event.ParamID == 1 {
				checks[EventParamGestureBegin] = true
			}
		case EventParamValue:
			if event.Time == 1 && event.ParamID == 1 && event.Value == -3 {
				checks[EventParamValue] = true
			}
		case EventParamMod:
			if event.Time == 2 && event.ParamID == 1 && event.Value == 0.25 {
				checks[EventParamMod] = true
			}
		case EventParamGestureEnd:
			if event.Time == 2 && event.ParamID == 1 {
				checks[EventParamGestureEnd] = true
			}
		case EventMIDI:
			if event.Time == 3 && len(event.Data) == 3 && event.Data[1] == 61 {
				checks[EventMIDI] = true
			}
		case EventMIDISysEx:
			if event.Time == 3 && len(event.Data) == 4 && event.Data[0] == 0xF0 {
				checks[EventMIDISysEx] = true
			}
		case EventMIDI2:
			if event.Time == 3 && event.MIDI2[0] == 0x40903D00 {
				checks[EventMIDI2] = true
			}
		}
	}
	for _, kind := range []EventType{
		EventNoteOn, EventNoteExpression, EventParamGestureBegin, EventParamValue,
		EventParamMod, EventParamGestureEnd, EventMIDI, EventMIDISysEx, EventMIDI2,
	} {
		if !checks[kind] {
			t.Errorf("%s was not echoed correctly; events = %+v", kind, result.Events)
		}
	}
}

func TestProcessValidation(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	if _, err := inst.ProcessFloat(4, in, out, nil); !errors.Is(err, ErrNotActivated) {
		t.Fatalf("before Activate = %v", err)
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatal(err)
	}
	if err := inst.Activate(48000, 1, 64); !errors.Is(err, ErrAlreadyActive) {
		t.Fatalf("second Activate = %v", err)
	}
	if _, err := inst.ProcessFloat(4, in[:1], out, nil); err == nil {
		t.Fatal("wrong input channel count was accepted")
	}
	if _, err := inst.ProcessFloat(4, in, out[:1], nil); err == nil {
		t.Fatal("wrong output channel count was accepted")
	}
	if _, err := inst.ProcessFloat(4, [][]float32{{0}, {0}}, out, nil); err == nil {
		t.Fatal("short input buffer was accepted")
	}
	if _, err := inst.ProcessFloat(4, in, [][]float32{{0}, {0}}, nil); err == nil {
		t.Fatal("short output buffer was accepted")
	}
	if _, err := inst.ProcessFloat(-1, in, out, nil); err == nil {
		t.Fatal("negative frame count was accepted")
	}
	result, err := inst.ProcessFloat(0, nil, nil, nil)
	if err != nil || len(result.Events) != 0 {
		t.Fatalf("zero-length process = %+v, %v", result, err)
	}
	if err := inst.Activate(48000, 1, MaxBlockFrames+1); err == nil {
		t.Fatal("oversized max frames was accepted")
	}
}

func TestActivateDefaultsAndLifecycle(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if err := inst.Activate(0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if inst.SampleRate() != 44100 {
		t.Errorf("SampleRate = %v", inst.SampleRate())
	}
	if inst.MinFrames() != 1 || inst.MaxFrames() != 8192 {
		t.Errorf("frames = %d..%d", inst.MinFrames(), inst.MaxFrames())
	}
	if !inst.IsActive() {
		t.Fatal("IsActive = false")
	}
	if err := inst.StartProcessing(); err != nil {
		t.Fatal(err)
	}
	if !inst.IsProcessing() {
		t.Fatal("IsProcessing = false")
	}
	if err := inst.StartProcessing(); err != nil {
		t.Fatalf("second StartProcessing: %v", err)
	}
	inst.StopProcessing()
	if inst.IsProcessing() {
		t.Fatal("StopProcessing did not clear the state")
	}
	inst.Deactivate()
	if inst.IsActive() || inst.IsProcessing() {
		t.Fatal("Deactivate did not clear the state")
	}
	inst.Deactivate()
	inst.Reset()
}

func TestProcessAfterClose(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	if _, err := inst.ProcessFloat(4, in, out, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("ProcessFloat after Close = %v", err)
	}
	if err := inst.Activate(44100, 1, 64); !errors.Is(err, ErrClosed) {
		t.Fatalf("Activate after Close = %v", err)
	}
	if inst.IsActive() || inst.IsProcessing() {
		t.Fatal("closed instance reports active state")
	}
	if inst.AudioInputs() != nil || inst.NoteInputs() != nil {
		t.Fatal("closed instance returned port slices")
	}
}

func TestProcessContext(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	context := &ProcessContext{
		Flags:              TransportHasTempo | TransportHasBeatsTimeline | TransportIsPlaying,
		SongPosBeats:       1234,
		SongPosSeconds:     5678,
		Tempo:              120,
		TempoInc:           0.5,
		TimeSigNumerator:   3,
		TimeSigDenominator: 4,
	}
	inst.SetProcessContext(context)
	got, ok := inst.ProcessContext()
	if !ok || got.Tempo != 120 || got.TimeSigNumerator != 3 {
		t.Fatalf("ProcessContext = %+v, %v", got, ok)
	}
	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatal(err)
	}
	if value, _ := inst.ParameterValue(7); value != 0 {
		t.Fatalf("steady time = %v", value)
	}
	if value, _ := inst.ParameterValue(8); value != 120 {
		t.Fatalf("tempo = %v", value)
	}
	if value, _ := inst.ParameterValue(9); value != float64(context.Flags) {
		t.Fatalf("transport flags = %v", value)
	}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatal(err)
	}
	if value, _ := inst.ParameterValue(7); value != 4 {
		t.Fatalf("steady time after second block = %v", value)
	}
	inst.ClearProcessContext()
	if _, ok := inst.ProcessContext(); ok {
		t.Fatal("ClearProcessContext did not clear")
	}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatal(err)
	}
	if value, _ := inst.ParameterValue(8); value != 0 {
		t.Fatalf("tempo after clearing = %v", value)
	}
}

func TestEnterAudioThread(t *testing.T) {
	t.Parallel()
	// EnterAudioThread and ProcessFloat must run on the same OS thread so the
	// plugin's CLAP thread-check observes the audio-thread TLS flag.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	leave := inst.EnterAudioThread()
	defer leave()
	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	if _, err := inst.ProcessFloat(4, in, out, nil); err != nil {
		t.Fatal(err)
	}
	if value, _ := inst.ParameterValue(6); uint32(value)&(1<<2) == 0 {
		t.Fatalf("plugin did not observe the audio thread: flags = %#x", uint32(value))
	}
}

func TestOnMainThread(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	if value, _ := inst.ParameterValue(10); value != 0 {
		t.Fatalf("initial main-thread calls = %v", value)
	}
	inst.OnMainThread()
	inst.OnMainThread()
	if value, _ := inst.ParameterValue(10); value != 2 {
		t.Fatalf("main-thread calls = %v", value)
	}
}

func TestTakeRequests(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	requests := inst.TakeRequests()
	if !requests.Restart || !requests.Process || !requests.Callback {
		t.Fatalf("request flags = %+v", requests)
	}
	if requests.ParameterRescan == 0 {
		t.Fatalf("ParameterRescan = 0")
	}
	if len(requests.ParameterClear) != 1 || requests.ParameterClear[0].ID != 2 {
		t.Fatalf("ParameterClear = %+v", requests.ParameterClear)
	}
	if !requests.StateDirty || !requests.LatencyChanged || !requests.ParameterFlush {
		t.Fatalf("state/latency/param-flush requests = %+v", requests)
	}
	if requests.TailChanged {
		t.Fatalf("unexpected tail request before processing: %+v", requests)
	}
	in := [][]float32{{0, 0}, {0, 0}}
	out := [][]float32{{0, 0}, {0, 0}}
	if _, err := inst.ProcessFloat(2, in, out, nil); err != nil {
		t.Fatal(err)
	}
	if requests := inst.TakeRequests(); !requests.TailChanged {
		t.Fatalf("tail request missing after processing: %+v", requests)
	}
	if requests.AudioPortsRescan == 0 || requests.NotePortsRescan == 0 {
		t.Fatalf("port rescan requests = %+v", requests)
	}
	if again := inst.TakeRequests(); again.Restart || again.Process || again.Callback ||
		len(again.ParameterClear) != 0 {
		t.Fatalf("requests were not cleared: %+v", again)
	}
}

func TestRefreshInfo(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	before := inst.Info()
	after := inst.RefreshInfo()
	if after.Inputs != before.Inputs || after.LatencySamples != before.LatencySamples {
		t.Fatalf("RefreshInfo changed capabilities: %+v -> %+v", before, after)
	}
	if err := inst.Activate(44100, 1, 64); err != nil {
		t.Fatal(err)
	}
	active := inst.RefreshInfo()
	if active.Inputs != before.Inputs {
		t.Fatalf("active RefreshInfo = %+v", active)
	}
}

func TestConcurrentProcess(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	const workers = 4
	const iterations = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			in := make([][]float32, 2)
			out := make([][]float32, 2)
			for channel := 0; channel < 2; channel++ {
				in[channel] = make([]float32, 32)
				out[channel] = make([]float32, 32)
				for frame := range in[channel] {
					in[channel][frame] = float32(worker*100 + channel*10 + frame)
				}
			}
			for iteration := 0; iteration < iterations; iteration++ {
				if _, err := inst.ProcessFloat(32, in, out, nil); err != nil {
					errs <- err
					return
				}
				for channel := range in {
					for frame := range in[channel] {
						if out[channel][frame] != in[channel][frame] {
							errs <- errors.New("concurrent process corrupted audio")
							return
						}
					}
				}
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestNilInstanceMethods(t *testing.T) {
	t.Parallel()
	var inst *Instance
	if inst.Info().Name != "" || inst.Describe().Name != "" || inst.RefreshInfo().Name != "" {
		t.Fatal("nil Info returned data")
	}
	if inst.SupportsFloat() || inst.SupportsDouble() || inst.IsActive() || inst.IsProcessing() {
		t.Fatal("nil instance reports capability")
	}
	if inst.Path() != "" || inst.ModulePath() != "" || inst.PluginID() != "" ||
		inst.PluginName() != "" || inst.SampleRate() != 0 || inst.MaxFrames() != 0 ||
		inst.MinFrames() != 0 {
		t.Fatal("nil instance returned metadata")
	}
	if _, ok := inst.ProcessContext(); ok {
		t.Fatal("nil ProcessContext returned data")
	}
	if inst.ParameterCount() != 0 || inst.Parameters() != nil {
		t.Fatal("nil parameter methods returned data")
	}
	if _, ok := inst.Parameter(0); ok {
		t.Fatal("nil Parameter returned data")
	}
	if _, ok := inst.ParameterByID(1); ok {
		t.Fatal("nil ParameterByID returned data")
	}
	if _, ok := inst.ParameterValue(1); ok {
		t.Fatal("nil ParameterValue returned data")
	}
	if inst.ParameterText(1, 0) != "" {
		t.Fatal("nil ParameterText returned data")
	}
	if _, ok := inst.ParameterFromText(1, "0"); ok {
		t.Fatal("nil ParameterFromText returned data")
	}
	if inst.SetParameterValue(1, 0) || inst.QueueParameter(1, 0) {
		t.Fatal("nil SetParameterValue succeeded")
	}
	if inst.PendingParameterCount() != 0 {
		t.Fatal("nil pending parameter count")
	}
	if inst.HasState() || inst.HasGUI() || inst.HasEditor() || inst.GUIIsCreated() {
		t.Fatal("nil capability methods returned true")
	}
	if inst.GUISupported(GUIApiX11, false) || inst.CanResizeGUI() {
		t.Fatal("nil GUI methods returned true")
	}
	if _, _, ok := inst.GUISize(); ok {
		t.Fatal("nil GUISize returned data")
	}
	if _, _, ok := inst.GUIPreferredAPI(); ok {
		t.Fatal("nil GUIPreferredAPI returned data")
	}
	if _, _, ok := inst.AdjustGUISize(100, 100); ok {
		t.Fatal("nil AdjustGUISize returned data")
	}
	if _, err := inst.GUIGetResizeHints(); err == nil {
		t.Fatal("nil GUIGetResizeHints succeeded")
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	inst.Deactivate()
	inst.StopProcessing()
	inst.Reset()
	inst.OnMainThread()
	inst.FireTimers()
	inst.DestroyGUI()
	inst.SuggestGUITitle("x")
	inst.SetProcessContext(nil)
	inst.ClearProcessContext()
	inst.SetTransport(nil)
	_ = inst.TakeRequests()
	_ = inst.TakeGUIRequests()
	leave := inst.EnterAudioThread()
	leave()
}

func TestHostExtensions(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	value, ok := inst.ParameterValue(6)
	if !ok {
		t.Fatal("host flags parameter is missing")
	}
	flags := uint32(value)
	for _, test := range []struct {
		name string
		bit  uint32
	}{
		{"thread-check", 1 << 0},
		{"timer-support", 1 << 3},
		{"params/state/latency/tail", 1 << 4},
		{"gui", 1 << 5},
		{"audio-ports/note-ports", 1 << 6},
	} {
		if flags&test.bit == 0 {
			t.Errorf("host extension %s is missing: flags = %#x", test.name, flags)
		}
	}
}

func TestProcessInPlace(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	buffer := [][]float32{{1, 2, 3, 4}, {5, 6, 7, 8}}
	want := [][]float32{{1, 2, 3, 4}, {5, 6, 7, 8}}
	if _, err := inst.ProcessFloat(4, buffer, buffer, nil); err != nil {
		t.Fatal(err)
	}
	for channel := range want {
		for frame := range want[channel] {
			if buffer[channel][frame] != want[channel][frame] {
				t.Fatalf("in-place out[%d][%d] = %v, want %v", channel, frame, buffer[channel][frame], want[channel][frame])
			}
		}
	}
}

func TestProcessEventOverflowKeepsPending(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	if !inst.SetParameterValue(1, -6) {
		t.Fatal("SetParameterValue failed")
	}
	events := make([]Event, MaxEventsPerBlock+1)
	for index := range events {
		events[index] = MIDIEvent(0, 0, []byte{0x90, 60, 1})
	}
	in := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	if _, err := inst.ProcessFloat(4, in, out, events); err == nil {
		t.Fatal("ProcessFloat accepted too many events")
	}
	if inst.PendingParameterCount() != 1 {
		t.Fatalf("pending parameter was lost: %d", inst.PendingParameterCount())
	}
	if value, _ := inst.ParameterValue(1); value != 0 {
		t.Fatalf("plugin was called despite the event list error: %v", value)
	}
}

func TestProcessStatuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		fixture string
		status  ProcessStatus
		wantErr bool
	}{
		{"gain", ProcessContinue, false},
		{"gain-process-notquiet", ProcessContinueIfNotQuiet, false},
		{"gain-process-tail", ProcessTail, false},
		{"gain-process-sleep", ProcessSleep, false},
		{"gain-process-error", ProcessError, true},
	}
	for _, test := range tests {
		t.Run(test.fixture, func(t *testing.T) {
			inst := openFixture(t, test.fixture, OpenOptions{})
			activateFixture(t, inst)
			in := [][]float32{{0, 0}, {0, 0}}
			out := [][]float32{{0, 0}, {0, 0}}
			result, err := inst.ProcessFloat(2, in, out, nil)
			if result.Status != test.status {
				t.Fatalf("status = %d, want %d", result.Status, test.status)
			}
			if test.wantErr && !errors.Is(err, ErrProcessFailed) {
				t.Fatalf("error = %v, want ErrProcessFailed", err)
			}
			if !test.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRefreshLatencyTail(t *testing.T) {
	inst := openFixture(t, "gain", OpenOptions{})
	if latency, tail := inst.RefreshLatencyTail(); latency != 64 || tail != 128 {
		t.Fatalf("default RefreshLatencyTail = %d/%d, want 64/128", latency, tail)
	}
	activateFixture(t, inst)
	// The fixture reads both values from the environment on every call, so
	// the active plugin can change its answer between two host requests.
	t.Setenv("PWCLAP_LATENCY", "256")
	t.Setenv("PWCLAP_TAIL", "512")
	latency, tail := inst.RefreshLatencyTail()
	if latency != 256 || tail != 512 {
		t.Fatalf("RefreshLatencyTail = %d/%d, want 256/512", latency, tail)
	}
	info := inst.Info()
	if info.LatencySamples != 256 || info.TailSamples != 512 {
		t.Errorf("Info latency/tail = %d/%d, want 256/512", info.LatencySamples, info.TailSamples)
	}
}

func TestActivateUsesOpenOptionsDefaults(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{SampleRate: 48000, MinFrames: 64, MaxFrames: 128})
	defer inst.Close()
	if err := inst.Activate(0, 0, 0); err != nil {
		t.Fatal(err)
	}
	if inst.SampleRate() != 48000 {
		t.Errorf("SampleRate = %v, want the OpenOptions value 48000", inst.SampleRate())
	}
	if inst.MinFrames() != 64 || inst.MaxFrames() != 128 {
		t.Errorf("frames = %d..%d, want the OpenOptions values 64..128", inst.MinFrames(), inst.MaxFrames())
	}
}

func TestActivateArgumentsOverrideOpenOptions(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{SampleRate: 48000, MinFrames: 64, MaxFrames: 128})
	defer inst.Close()
	if err := inst.Activate(44100, 32, 256); err != nil {
		t.Fatal(err)
	}
	if inst.SampleRate() != 44100 || inst.MinFrames() != 32 || inst.MaxFrames() != 256 {
		t.Errorf("active values = %v, %d..%d, want the Activate arguments",
			inst.SampleRate(), inst.MinFrames(), inst.MaxFrames())
	}
}

// TestProcessReusesEventScratch pins the X-06 behavior: the event envelope
// and result slices are reused between process calls instead of being
// allocated per block.
func TestProcessReusesEventScratch(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	in := [][]float32{{1, 1, 1, 1}, {1, 1, 1, 1}}
	out := [][]float32{{0, 0, 0, 0}, {0, 0, 0, 0}}
	events := []Event{MIDIEvent(0, 0, []byte{0x90, 60, 100})}

	result, err := inst.ProcessFloat(4, in, out, events)
	if err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	if len(result.Events) == 0 {
		t.Fatal("ProcessFloat returned no output events")
	}
	if cap(inst.queuedEvents) == 0 || cap(inst.resultEvents) == 0 {
		t.Fatalf("scratch capacities = %d/%d, want both allocated", cap(inst.queuedEvents), cap(inst.resultEvents))
	}
	queuedPtr := &inst.queuedEvents[:1][0]
	resultPtr := &inst.resultEvents[0]

	if _, err := inst.ProcessFloat(4, in, out, events); err != nil {
		t.Fatalf("second ProcessFloat: %v", err)
	}
	if got := &inst.queuedEvents[:1][0]; got != queuedPtr {
		t.Error("the event queue scratch was reallocated")
	}
	if got := &inst.resultEvents[0]; got != resultPtr {
		t.Error("the result event scratch was reallocated")
	}
}

// TestQueueParameterValueDeliversNextProcess covers the audio-thread queue
// path: it bypasses clap.params validation and is delivered as a
// CLAP_EVENT_PARAM_VALUE by the next process call.
func TestQueueParameterValueDeliversNextProcess(t *testing.T) {
	t.Parallel()
	inst := openFixture(t, "gain", OpenOptions{})
	activateFixture(t, inst)
	parameter, ok := inst.Parameter(0)
	if !ok {
		t.Fatal("Parameter(0) is missing")
	}
	// The gain fixture maps normalized 0.25 to -10 dB.
	inst.QueueParameterValue(parameter.ID, -10)
	in := [][]float32{{1, 1}, {1, 1}}
	out := [][]float32{{0, 0}, {0, 0}}
	if _, err := inst.ProcessFloat(2, in, out, nil); err != nil {
		t.Fatalf("ProcessFloat: %v", err)
	}
	const gain = float32(0.31622776601683794)
	if diff := out[0][0] - gain; diff < -1e-4 || diff > 1e-4 {
		t.Errorf("output after QueueParameterValue = %v, want %v", out[0][0], gain)
	}
}
