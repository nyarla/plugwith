package jack

import (
	"testing"

	jacklib "github.com/xthexder/go-jack"
)

func TestVST2RealtimeBufferFrames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		buffer int
		want   int
	}{
		{buffer: 0, want: defaultMaxBlock},
		{buffer: 512, want: defaultMaxBlock},
		{buffer: defaultMaxBlock, want: defaultMaxBlock},
		{buffer: defaultMaxBlock * 2, want: defaultMaxBlock * 2},
	} {
		if got := vst2RealtimeBufferFrames(tc.buffer); got != tc.want {
			t.Errorf("vst2RealtimeBufferFrames(%d) = %d, want %d", tc.buffer, got, tc.want)
		}
	}
}

func TestVST2RuntimePreallocatesRealtimeBuffers(t *testing.T) {
	t.Parallel()
	r := &vst2Runtime{
		mode:        processModeFloat,
		inChannels:  1,
		outChannels: 1,
	}
	r.allocateLocked(vst2RealtimeBufferFrames(512))
	if r.capacity != defaultMaxBlock {
		t.Fatalf("capacity = %d, want %d", r.capacity, defaultMaxBlock)
	}
	if len(r.inFloat.Channel(0)) < defaultMaxBlock {
		t.Errorf("input channel length = %d, want at least %d", len(r.inFloat.Channel(0)), defaultMaxBlock)
	}
	// Growing for a larger client buffer keeps the old capacity as a floor.
	r.allocateLocked(defaultMaxBlock * 2)
	if r.capacity != defaultMaxBlock*2 {
		t.Errorf("grown capacity = %d, want %d", r.capacity, defaultMaxBlock*2)
	}
}

func TestCLAPRuntimeReusesChannelViews(t *testing.T) {
	t.Parallel()
	r := &clapRuntime{
		mode:        processModeFloat,
		inChannels:  2,
		outChannels: 2,
	}
	r.ensureBuffersLocked(64)
	inputs := r.clapInputs(32)
	if got := len(inputs); got != 2 {
		t.Fatalf("clapInputs channels = %d, want 2", got)
	}
	if len(inputs[0]) != 32 {
		t.Fatalf("clapInputs frames = %d, want 32", len(inputs[0]))
	}
	first := &inputs[0][0]

	// A second block with the same buffers must reuse the same storage.
	inputs = r.clapInputs(32)
	if got := &inputs[0][0]; got != first {
		t.Error("clapInputs allocated a new channel view for the second block")
	}
}

func TestVST3RuntimeReusesChannelViews(t *testing.T) {
	t.Parallel()
	r := &vst3Runtime{
		mode:        processModeFloat,
		inChannels:  2,
		outChannels: 2,
	}
	r.ensureBuffersLocked(64)
	r.prepareBlockViews(0, 32)
	if got := len(r.inFloatViews); got != 2 {
		t.Fatalf("block input channels = %d, want 2", got)
	}
	if len(r.inFloatViews[0]) != 32 {
		t.Fatalf("block input frames = %d, want 32", len(r.inFloatViews[0]))
	}
	first := &r.inFloatViews[0][0]
	r.prepareBlockViews(0, 32)
	if got := &r.inFloatViews[0][0]; got != first {
		t.Error("the second block allocated a new channel view")
	}
	r.prepareBlockViews(32, 16)
	if got := len(r.inFloatViews[0]); got != 16 {
		t.Errorf("offset block frames = %d, want 16", got)
	}
	if got := &r.inFloatViews[0][0]; got == first {
		t.Error("the offset block reused the wrong start pointer")
	}
}

func TestCLAPRuntimeReusesMIDIScratch(t *testing.T) {
	t.Parallel()
	r := &clapRuntime{}
	events := []*jacklib.MidiData{
		{Time: 1, Buffer: []byte{0x90, 60, 100}},
		{Time: 2, Buffer: []byte{0x80, 60, 0}},
	}
	first := r.clapMIDIEvents(events, 8)
	if len(first) != 2 {
		t.Fatalf("CLAP MIDI events = %d, want 2", len(first))
	}
	pointer := &r.midiEventCache[0]
	second := r.clapMIDIEvents(events, 8)
	if len(second) != 2 {
		t.Fatalf("second CLAP MIDI events = %d, want 2", len(second))
	}
	if got := &r.midiEventCache[0]; got != pointer {
		t.Error("CLAP MIDI conversion allocated a new event slice")
	}
}

func TestVST3RuntimeReusesMIDIScratch(t *testing.T) {
	t.Parallel()
	r := &vst3Runtime{}
	events := []*jacklib.MidiData{
		{Time: 1, Buffer: []byte{0x90, 60, 100}},
	}
	first := r.vst3MIDIEvents(events, 8)
	if len(first) != 1 {
		t.Fatalf("VST3 MIDI events = %d, want 1", len(first))
	}
	pointer := &r.midiEventCache[0]
	second := r.vst3MIDIEvents(events, 8)
	if len(second) != 1 {
		t.Fatalf("second VST3 MIDI events = %d, want 1", len(second))
	}
	if got := &r.midiEventCache[0]; got != pointer {
		t.Error("VST3 MIDI conversion allocated a new event slice")
	}
}
