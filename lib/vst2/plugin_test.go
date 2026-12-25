package vst2

import (
	"fmt"
	"sync"
	"testing"
	"unsafe"
)

const (
	testOpOpenCalls = PluginOpcode(0x7000 + iota)
	testOpCloseCalls
	testOpMainCalls
	testOpMainHostVersion
	testOpMainHostSampleRate
	testOpHostVersion
	testOpHostSampleRate
	testOpHostBufferSize
	testOpHostProcessLevel
	testOpEventCount
	testOpEventType
	testOpEventDelta
	testOpEventFlags
	testOpEventData
	testOpEventSysexLength
	testOpEventSysexByte
	testOpChunkLength
	testOpChunkIndex
	testOpChunkByte
	testOpSampleRate
	testOpBufferSize
	testOpActive
	testOpCurrentProgram
	testOpEditorOpenCalls
	testOpBypass
	testOpInputPropsCalls
	testOpOutputPropsCalls
	testOpSpeakerInType
	testOpSpeakerOutType
	testOpSpeakerInChannels
	testOpSpeakerOutChannels
)

func TestPluginLifecycleAndMetadata(t *testing.T) {
	t.Setenv("PW_TEST_OVERRIDE", "")
	_, p := openFixture(t)

	if got := p.NumParams(); got != 2 {
		t.Fatalf("NumParams = %d, want 2", got)
	}
	if got := p.NumPrograms(); got != 2 {
		t.Fatalf("NumPrograms = %d, want 2", got)
	}
	if got := p.NumInputs(); got != 2 {
		t.Fatalf("NumInputs = %d, want 2", got)
	}
	if got := p.NumOutputs(); got != 2 {
		t.Fatalf("NumOutputs = %d, want 2", got)
	}
	if got := p.UniqueID(); got != 0x74736574 {
		t.Fatalf("UniqueID = %#x", got)
	}
	if got := p.Version(); got != 1000 {
		t.Fatalf("Version = %d, want 1000", got)
	}
	if !p.CanProcessFloat32() || !p.CanProcessFloat64() {
		t.Fatalf("processing flags = %v", p.Flags())
	}
	if got := p.PluginName(); got != "Shim Test" {
		t.Errorf("PluginName = %q", got)
	}
	if got := p.VendorString(); got != "plugwith" {
		t.Errorf("VendorString = %q", got)
	}
	if got := p.ProductString(); got != "lib/vst2 fixture" {
		t.Errorf("ProductString = %q", got)
	}
	if got := p.VendorVersion(); got != 1234 {
		t.Errorf("VendorVersion = %d", got)
	}
	if got := p.VSTVersion(); got != 2400 {
		t.Errorf("VSTVersion = %d", got)
	}
	if got := p.Category(); got != PluginCategoryEffect {
		t.Errorf("Category = %v", got)
	}
	if got := p.TailSize(); got != 321 {
		t.Errorf("TailSize = %d", got)
	}
	if got := p.InitialDelay(); got != 42 {
		t.Errorf("InitialDelay = %d, want 42", got)
	}
	if got := p.MIDIInputChannels(); got != 1 {
		t.Errorf("MIDIInputChannels = %d", got)
	}
	if got := p.MIDIOutputChannels(); got != 2 {
		t.Errorf("MIDIOutputChannels = %d", got)
	}
	if got := p.CanDo(PluginCanSendMIDIEvent); got != YesCanDo {
		t.Errorf("CanDo(sendVstMidiEvent) = %d", got)
	}
	if got := p.CanDo(PluginCanBypass); got != NoCanDo {
		t.Errorf("CanDo(bypass) = %d", got)
	}
	if got := p.CanDo("unknown"); got != MaybeCanDo {
		t.Errorf("CanDo(unknown) = %d", got)
	}
	if got := p.Dispatch(testOpMainCalls, 0, 0, nil, 0); got != 1 {
		t.Errorf("main calls = %d, want 1", got)
	}
	if got := p.Dispatch(testOpMainHostVersion, 0, 0, nil, 0); got != 2400 {
		t.Errorf("main host version = %d, want 2400", got)
	}
	if got := p.Dispatch(testOpMainHostSampleRate, 0, 0, nil, 0); got != 0 {
		t.Errorf("main host sample rate = %d, want 0 before registration", got)
	}

	p.Start()
	if got := p.Dispatch(testOpOpenCalls, 0, 0, nil, 0); got != 1 {
		t.Errorf("open calls = %d, want 1", got)
	}
	if got := p.Dispatch(testOpHostVersion, 0, 0, nil, 0); got != 2400 {
		t.Errorf("host version = %d, want 2400", got)
	}
	if got := p.Dispatch(testOpHostSampleRate, 0, 0, nil, 0); got != 48000 {
		t.Errorf("host sample rate = %d, want 48000", got)
	}
	if got := p.Dispatch(testOpHostBufferSize, 0, 0, nil, 0); got != 256 {
		t.Errorf("host buffer size = %d, want 256", got)
	}
	if got := p.Dispatch(testOpHostProcessLevel, 0, 0, nil, 0); int64(got) != int64(ProcessLevelUser) {
		t.Errorf("host process level = %d", got)
	}

	p.SetSampleRate(44100)
	if got := p.Dispatch(testOpSampleRate, 0, 0, nil, 0); got != 44100 {
		t.Errorf("sample rate = %d", got)
	}
	p.SetBufferSize(64)
	if got := p.Dispatch(testOpBufferSize, 0, 0, nil, 0); got != 64 {
		t.Errorf("buffer size = %d", got)
	}
	p.Resume()
	if got := p.Dispatch(testOpActive, 0, 0, nil, 0); got != 1 {
		t.Errorf("active = %d, want 1", got)
	}
	p.Suspend()
	if got := p.Dispatch(testOpActive, 0, 0, nil, 0); got != 0 {
		t.Errorf("active = %d, want 0", got)
	}
	p.SetBypass(true)
	if got := p.Dispatch(testOpBypass, 0, 0, nil, 0); got != 1 {
		t.Errorf("bypass = %d, want 1", got)
	}
	p.SetSpeakerArrangement(
		&SpeakerArrangement{Type: SpeakerArrStereo, NumChannels: 2},
		&SpeakerArrangement{Type: SpeakerArrMono, NumChannels: 1},
	)
	if got := p.Dispatch(testOpSpeakerInType, 0, 0, nil, 0); got != uintptr(SpeakerArrStereo) {
		t.Errorf("input speaker type = %d", got)
	}
	if got := p.Dispatch(testOpSpeakerInChannels, 0, 0, nil, 0); got != 2 {
		t.Errorf("input speaker channels = %d", got)
	}
	if got := p.Dispatch(testOpSpeakerOutType, 0, 0, nil, 0); got != uintptr(SpeakerArrMono) {
		t.Errorf("output speaker type = %d", got)
	}
	if got := p.Dispatch(testOpSpeakerOutChannels, 0, 0, nil, 0); got != 1 {
		t.Errorf("output speaker channels = %d", got)
	}

	if props, ok := p.InputProperties(0); !ok {
		t.Error("InputProperties returned false")
	} else if got := trimNull(string(props.Label[:])); got != "Input 1" {
		t.Errorf("input label = %q", got)
	}
	if props, ok := p.OutputProperties(0); !ok {
		t.Error("OutputProperties returned false")
	} else if got := trimNull(string(props.Label[:])); got != "Output 1" {
		t.Errorf("output label = %q", got)
	}
	if got := p.Dispatch(testOpInputPropsCalls, 0, 0, nil, 0); got != 1 {
		t.Errorf("input property calls = %d", got)
	}
	if got := p.Dispatch(testOpOutputPropsCalls, 0, 0, nil, 0); got != 1 {
		t.Errorf("output property calls = %d", got)
	}

	rect, ok := p.EditorRect()
	if !ok {
		t.Fatal("EditorRect returned false")
	}
	if rect != (EditorRectangle{Top: 0, Left: 0, Bottom: 240, Right: 320}) {
		t.Errorf("EditorRect = %+v", rect)
	}
	p.Dispatch(PlugEditOpen, 0, 0, nil, 0)
	if got := p.Dispatch(testOpEditorOpenCalls, 0, 0, nil, 0); got != 1 {
		t.Errorf("editor open calls = %d", got)
	}
}

func TestPluginParametersAndPrograms(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)
	p.Start()

	if got := p.ParamValue(0); got != 0.5 {
		t.Fatalf("ParamValue(0) = %v, want 0.5", got)
	}
	p.SetParamValue(0, 0.75)
	if got := p.ParamValue(0); got != 0.75 {
		t.Fatalf("ParamValue(0) after set = %v, want 0.75", got)
	}
	p.SetParamValue(3, 1)
	p.SetParamValue(-1, 1)
	if got := p.ParamValue(3); got != 0 {
		t.Fatalf("out of range ParamValue = %v, want 0", got)
	}

	if got := p.ParamName(0); got != "Gain" {
		t.Errorf("ParamName(0) = %q", got)
	}
	if got := p.ParamName(1); got != "Mode" {
		t.Errorf("ParamName(1) = %q", got)
	}
	if got := p.ParamUnitName(0); got != "dB" {
		t.Errorf("ParamUnitName(0) = %q", got)
	}
	if got := p.ParamValueName(0); got != "0.75" {
		t.Errorf("ParamValueName(0) = %q", got)
	}
	if got := p.ParamName(9); got != "" {
		t.Errorf("out of range ParamName = %q", got)
	}

	props, ok := p.ParamProperties(0)
	if !ok {
		t.Fatal("ParamProperties(0) returned false")
	}
	if props.Flags&ParameterUsesIntegerMinMax == 0 || props.Flags&ParameterUsesFloatStep == 0 {
		t.Errorf("props flags = %#x", props.Flags)
	}
	if props.MinInteger != 0 || props.MaxInteger != 100 || props.StepFloat != 0.01 || props.LargeStepFloat != 0.1 {
		t.Errorf("props = %+v", props)
	}
	props, ok = p.ParamProperties(1)
	if !ok {
		t.Fatal("ParamProperties(1) returned false")
	}
	if props.Flags&ParameterIsSwitch == 0 || trimNull(string(props.ShortLabel[:])) != "Mode" {
		t.Errorf("switch props = %+v", props)
	}
	if _, ok := p.ParamProperties(9); ok {
		t.Error("out of range ParamProperties returned true")
	}

	if got := p.CurrentProgramName(); got != "Init" {
		t.Errorf("CurrentProgramName = %q", got)
	}
	if got := p.ProgramName(0); got != "Init" || p.ProgramName(1) != "Loud" {
		t.Errorf("program names = %q/%q", p.ProgramName(0), p.ProgramName(1))
	}
	if got := p.ProgramName(9); got != "" {
		t.Errorf("out of range ProgramName = %q", got)
	}
	p.SetCurrentProgramName("Renamed")
	if got := p.CurrentProgramName(); got != "Renamed" {
		t.Errorf("CurrentProgramName after set = %q", got)
	}
	p.SetProgram(1)
	if got := p.Program(); got != 1 {
		t.Errorf("Program = %d, want 1", got)
	}
	if got := p.CurrentProgramName(); got != "Loud" {
		t.Errorf("CurrentProgramName after SetProgram = %q", got)
	}
}

func TestPluginChunks(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)
	p.Start()

	p.SetBankData([]byte("BANK-DATA"))
	if got := p.Dispatch(testOpChunkIndex, 0, 0, nil, 0); got != 0 {
		t.Errorf("chunk index after bank set = %d, want 0", got)
	}
	if got := p.GetBankData(); string(got) != "BANK-DATA" {
		t.Errorf("GetBankData = %q", got)
	}

	p.SetProgramData([]byte("PROGRAM-DATA"))
	if got := p.Dispatch(testOpChunkIndex, 0, 0, nil, 0); got != 1 {
		t.Errorf("chunk index after program set = %d, want 1", got)
	}
	if got := p.GetProgramData(); string(got) != "PROGRAM-DATA" {
		t.Errorf("GetProgramData = %q", got)
	}

	p.SetProgramData(nil)
	if got := p.GetProgramData(); got != nil {
		t.Errorf("GetProgramData after empty set = %v, want nil", got)
	}
}

func TestPluginProcessFloatAndDouble(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)
	p.Start()
	p.SetParamValue(0, 2)
	p.Resume()

	in := NewFloatBuffer(2, 16)
	defer in.Free()
	out := NewFloatBuffer(2, 16)
	defer out.Free()
	for ch := 0; ch < 2; ch++ {
		samples := in.Channel(ch)
		for i := range samples {
			samples[i] = float32(ch*100 + i)
		}
	}
	p.ProcessFloat(in, out)
	for ch := 0; ch < 2; ch++ {
		got := out.Channel(ch)
		for i := range got {
			want := float32((ch*100 + i) * 2)
			if got[i] != want {
				t.Fatalf("float output[%d][%d] = %v, want %v", ch, i, got[i], want)
			}
		}
	}

	inPlace := NewFloatBuffer(2, 8)
	defer inPlace.Free()
	for ch := 0; ch < 2; ch++ {
		samples := inPlace.Channel(ch)
		for i := range samples {
			samples[i] = float32(ch + i)
		}
	}
	p.ProcessFloat(inPlace, inPlace)
	for ch := 0; ch < 2; ch++ {
		got := inPlace.Channel(ch)
		for i := range got {
			want := float32((ch + i) * 2)
			if got[i] != want {
				t.Fatalf("in-place output[%d][%d] = %v, want %v", ch, i, got[i], want)
			}
		}
	}

	p.SetParamValue(0, 3)
	din := NewDoubleBuffer(2, 8)
	defer din.Free()
	dout := NewDoubleBuffer(2, 8)
	defer dout.Free()
	for ch := 0; ch < 2; ch++ {
		samples := din.Channel(ch)
		for i := range samples {
			samples[i] = float64(ch*10 + i)
		}
	}
	p.ProcessDouble(din, dout)
	for ch := 0; ch < 2; ch++ {
		got := dout.Channel(ch)
		for i := range got {
			want := float64((ch*10 + i) * 3)
			if got[i] != want {
				t.Fatalf("double output[%d][%d] = %v, want %v", ch, i, got[i], want)
			}
		}
	}

	// Double processing must support in-place buffers as well as float does.
	dInPlace := NewDoubleBuffer(2, 8)
	defer dInPlace.Free()
	for ch := 0; ch < 2; ch++ {
		samples := dInPlace.Channel(ch)
		for i := range samples {
			samples[i] = float64(ch + i)
		}
	}
	p.ProcessDouble(dInPlace, dInPlace)
	for ch := 0; ch < 2; ch++ {
		got := dInPlace.Channel(ch)
		for i := range got {
			want := float64((ch + i) * 3)
			if got[i] != want {
				t.Fatalf("double in-place output[%d][%d] = %v, want %v", ch, i, got[i], want)
			}
		}
	}

	// A zero-frame block is a no-op and must not touch the buffers.
	zero := NewFloatBuffer(2, 0)
	defer zero.Free()
	p.ProcessFloat(zero, zero)
}

func TestPluginProcessClampsFramesToSmallerBuffer(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)
	p.Start()
	p.SetParamValue(0, 2)
	p.Resume()

	in := NewFloatBuffer(2, 64)
	defer in.Free()
	out := NewFloatBuffer(2, 4)
	defer out.Free()
	for ch := 0; ch < 2; ch++ {
		samples := in.Channel(ch)
		for i := range samples {
			samples[i] = float32(ch*100 + i)
		}
		for i := range out.Channel(ch) {
			out.Channel(ch)[i] = -1
		}
	}
	p.ProcessFloat(in, out)
	for ch := 0; ch < 2; ch++ {
		for i, got := range out.Channel(ch) {
			want := float32((ch*100 + i) * 2)
			if got != want {
				t.Fatalf("float out[%d][%d] = %v, want %v", ch, i, got, want)
			}
		}
	}

	// The output may also be larger than the input.
	p.SetParamValue(0, 3)
	din := NewDoubleBuffer(2, 4)
	defer din.Free()
	dout := NewDoubleBuffer(2, 64)
	defer dout.Free()
	for ch := 0; ch < 2; ch++ {
		samples := din.Channel(ch)
		for i := range samples {
			samples[i] = float64(ch*10 + i)
		}
		for i := range dout.Channel(ch) {
			dout.Channel(ch)[i] = -1
		}
	}
	p.ProcessDouble(din, dout)
	for ch := 0; ch < 2; ch++ {
		got := dout.Channel(ch)
		for i := 0; i < din.Frames; i++ {
			want := float64((ch*10 + i) * 3)
			if got[i] != want {
				t.Fatalf("double out[%d][%d] = %v, want %v", ch, i, got[i], want)
			}
		}
		for i := din.Frames; i < len(got); i++ {
			if got[i] != -1 {
				t.Fatalf("double out[%d][%d] = %v, want untouched -1", ch, i, got[i])
			}
		}
	}

	// Negative block sizes must be ignored instead of reaching the plugin.
	negative := FloatBuffer{Frames: -1}
	p.ProcessFloat(negative, negative)
	p.ProcessDouble(DoubleBuffer{Frames: -1}, DoubleBuffer{Frames: -1})
}

func TestPluginProcessIgnoresBuffersWithoutAllChannels(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)
	p.Start()
	p.SetParamValue(0, 2)
	p.Resume()

	in := NewFloatBuffer(1, 8)
	defer in.Free()
	out := NewFloatBuffer(2, 8)
	defer out.Free()
	for ch := 0; ch < 2; ch++ {
		for i := range out.Channel(ch) {
			out.Channel(ch)[i] = -1
		}
	}
	// The plugin declares two inputs, so a mono buffer cannot feed it.
	p.ProcessFloat(in, out)
	for ch := 0; ch < 2; ch++ {
		for i, got := range out.Channel(ch) {
			if got != -1 {
				t.Fatalf("float out[%d][%d] = %v, want untouched -1", ch, i, got)
			}
		}
	}

	din := NewDoubleBuffer(1, 8)
	defer din.Free()
	dout := NewDoubleBuffer(2, 8)
	defer dout.Free()
	for ch := 0; ch < 2; ch++ {
		for i := range dout.Channel(ch) {
			dout.Channel(ch)[i] = -1
		}
	}
	p.ProcessDouble(din, dout)
	for ch := 0; ch < 2; ch++ {
		for i, got := range dout.Channel(ch) {
			if got != -1 {
				t.Fatalf("double out[%d][%d] = %v, want untouched -1", ch, i, got)
			}
		}
	}

	// A buffer without any channel must not panic either.
	noChannels := NewFloatBuffer(0, 8)
	defer noChannels.Free()
	p.ProcessFloat(noChannels, noChannels)
	noChannelsDouble := NewDoubleBuffer(0, 8)
	defer noChannelsDouble.Free()
	p.ProcessDouble(noChannelsDouble, noChannelsDouble)
}

func TestPluginEvents(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)

	midi1 := &MIDIEvent{DeltaFrames: 3, Flags: MIDIEventRealtime, Data: [3]byte{0x90, 60, 100}}
	midi2 := &MIDIEvent{DeltaFrames: 7, Data: [3]byte{0x80, 60, 0}}
	events := Events(midi1, midi2)
	defer events.Free()

	p.Dispatch(PlugProcessEvents, 0, 0, unsafe.Pointer(events), 0)
	if got := p.Dispatch(testOpEventCount, 0, 0, nil, 0); got != 2 {
		t.Fatalf("event count = %d, want 2", got)
	}
	if got := p.Dispatch(testOpEventType, 0, 0, nil, 0); got != 1 {
		t.Errorf("event 0 type = %d", got)
	}
	if got := p.Dispatch(testOpEventDelta, 0, 0, nil, 0); got != 3 {
		t.Errorf("event 0 delta = %d", got)
	}
	if got := p.Dispatch(testOpEventFlags, 0, 0, nil, 0); int64(got) != int64(MIDIEventRealtime) {
		t.Errorf("event 0 flags = %d", got)
	}
	if got := p.Dispatch(testOpEventData, 0, 0, nil, 0); got != 0x643c90 {
		t.Errorf("event 0 data = %#x", got)
	}
	if got := p.Dispatch(testOpEventDelta, 1, 0, nil, 0); got != 7 {
		t.Errorf("event 1 delta = %d", got)
	}
	if got := p.Dispatch(testOpEventData, 1, 0, nil, 0); got != 0x003c80 {
		t.Errorf("event 1 data = %#x", got)
	}

	sysex := SysExData([]byte{0xf0, 0x7d, 0x01, 0xf7})
	defer sysex.Free()
	sysexEvent := &SysExMIDIEvent{DeltaFrames: 11, SysExDump: sysex}
	events2 := Events(sysexEvent)
	defer events2.Free()
	p.Dispatch(PlugProcessEvents, 0, 0, unsafe.Pointer(events2), 0)
	if got := p.Dispatch(testOpEventCount, 0, 0, nil, 0); got != 1 {
		t.Fatalf("sysex event count = %d", got)
	}
	if got := p.Dispatch(testOpEventType, 0, 0, nil, 0); got != 6 {
		t.Errorf("sysex event type = %d", got)
	}
	if got := p.Dispatch(testOpEventDelta, 0, 0, nil, 0); got != 11 {
		t.Errorf("sysex delta = %d", got)
	}
	if got := p.Dispatch(testOpEventSysexLength, 0, 0, nil, 0); got != 4 {
		t.Errorf("sysex length = %d", got)
	}
	wantSysex := []byte{0xf0, 0x7d, 0x01, 0xf7}
	for i, want := range wantSysex {
		got := p.Dispatch(testOpEventSysexByte, 0, int64(i), nil, 0)
		if int64(got) != int64(want) {
			t.Errorf("sysex byte %d = %#x, want %#x", i, got, want)
		}
	}
}

func TestPluginCallbackPanicIsRecovered(t *testing.T) {
	t.Parallel()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	p := v.Plugin(func(op HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) int64 {
		if op == HostGetSampleRate {
			panic("callback failure")
		}
		return 0
	})
	if p == nil {
		t.Fatal("Plugin returned nil")
	}
	defer p.Close()
	p.Start()
	if got := p.Dispatch(testOpHostSampleRate, 0, 0, nil, 0); got != 0 {
		t.Fatalf("host sample rate after panic = %d, want 0", got)
	}
	if got := p.Dispatch(testOpOpenCalls, 0, 0, nil, 0); got != 1 {
		t.Fatalf("plugin did not survive callback panic")
	}
}

func TestPluginCloseRemovesCallbackAndIgnoresLaterCalls(t *testing.T) {
	before := callbackCount()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 })
	if p == nil {
		t.Fatal("Plugin returned nil")
	}
	if got := callbackCount(); got != before+1 {
		t.Fatalf("callback count = %d, want %d", got, before+1)
	}
	p.Start()
	p.Close()
	p.Close()
	if got := callbackCount(); got != before {
		t.Fatalf("callback count after Close = %d, want %d", got, before)
	}
	if got := p.Dispatch(testOpOpenCalls, 0, 0, nil, 0); got != 0 {
		t.Errorf("Dispatch after Close = %d, want 0", got)
	}
	if got := p.NumParams(); got != 0 {
		t.Errorf("NumParams after Close = %d", got)
	}
	if got := p.ParamName(0); got != "" {
		t.Errorf("ParamName after Close = %q", got)
	}
	if got := p.CurrentProgramName(); got != "" {
		t.Errorf("CurrentProgramName after Close = %q", got)
	}
	if _, ok := p.EditorRect(); ok {
		t.Error("EditorRect after Close returned true")
	}
	if p.Effect() != nil {
		t.Error("Effect after Close returned non-nil")
	}
	if _, ok := p.EffectHeader(); ok {
		t.Error("EffectHeader after Close returned true")
	}
}

func TestPluginDispatchCloseFinishesInstance(t *testing.T) {
	before := callbackCount()
	v, err := Open(fixture(t, testFixtures.plugin))
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	p := v.Plugin(func(HostOpcode, int32, int64, unsafe.Pointer, float32) int64 { return 0 })
	if p == nil {
		t.Fatal("Plugin returned nil")
	}
	p.Start()
	p.Dispatch(PlugClose, 0, 0, nil, 0)
	if got := callbackCount(); got != before {
		t.Fatalf("callback count after dispatch close = %d, want %d", got, before)
	}
	p.Close()
}

func TestPluginConcurrentDispatch(t *testing.T) {
	t.Parallel()
	_, p := openFixture(t)
	p.Start()
	const goroutines = 8
	const iterations = 100
	var wg sync.WaitGroup
	errs := make(chan error, goroutines)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				got := p.Dispatch(testOpCurrentProgram, 0, 0, nil, 0)
				if got != 0 {
					errs <- fmt.Errorf("goroutine %d: current program = %d", g, got)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestSanitizeMIDIChannels(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   int64
		want int
	}{
		{-1, 0},
		{0, 0},
		{1, 1},
		{16, 16},
		{17, 0},
	} {
		if got := sanitizeMIDIChannels(tc.in); got != tc.want {
			t.Errorf("sanitizeMIDIChannels(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
