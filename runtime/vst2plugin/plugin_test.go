package vst2plugin

import (
	"io"
	"log"
	"strconv"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func TestFillParameterProperties(t *testing.T) {
	t.Parallel()
	if got := unsafe.Sizeof(vst2.ParameterProperties{}); got != 152 {
		t.Fatalf("ParameterProperties size = %d, want 152", got)
	}

	info := ParamInfo{
		Unit:         "dB",
		Short:        "gain",
		Switch:       true,
		IntegerRange: true,
		MinInteger:   -12,
		MaxInteger:   12,
		FloatSteps:   true,
		Step:         0.1,
		LargeStep:    0.5,
	}
	var props vst2.ParameterProperties
	fillParameterProperties(info, unsafe.Pointer(&props))

	wantFlags := vst2.ParameterIsSwitch | vst2.ParameterUsesIntegerMinMax | vst2.ParameterUsesFloatStep
	if props.Flags != wantFlags {
		t.Errorf("flags = %v, want %v", props.Flags, wantFlags)
	}
	if props.MinInteger != -12 || props.MaxInteger != 12 {
		t.Errorf("integer range = %d..%d", props.MinInteger, props.MaxInteger)
	}
	if props.StepInteger != 1 || props.LargeStepInteger != 1 {
		t.Errorf("integer steps = %d/%d", props.StepInteger, props.LargeStepInteger)
	}
	if got := readCString(unsafe.Pointer(&props.Label), len(props.Label)); got != "dB" {
		t.Errorf("label = %q", got)
	}
	if got := readCString(unsafe.Pointer(&props.ShortLabel), len(props.ShortLabel)); got != "gain" {
		t.Errorf("short label = %q", got)
	}
}

func TestPinProperties(t *testing.T) {
	t.Parallel()
	plugin := &Plugin{inputs: 2, outputs: 2}
	var props vst2.PinProperties
	if got := plugin.pinProperties(unsafe.Pointer(&props), 0, true); got != 1 {
		t.Fatalf("pinProperties = %d, want 1", got)
	}
	if props.Flags != vst2.PinIsActive|vst2.PinIsStereo {
		t.Errorf("flags = %v", props.Flags)
	}
	if got := readCString(unsafe.Pointer(&props.Label), len(props.Label)); got != "Input 1" {
		t.Errorf("label = %q", got)
	}
}

func TestPluginDispatchAndState(t *testing.T) {
	path := buildVST2Fixture(t)
	t.Setenv("PLUGWITH_VST2_PLUGIN", path)
	t.Setenv("PLUGWITH_VST2_PLUGIN_ID", "")
	t.Setenv("PLUGWITH_VST2_CONFIG", "")
	t.Setenv("PLUGWITH_VST2_NAME", "")
	t.Setenv("PLUGWITH_VST2_VENDOR", "")
	t.Setenv("PLUGWITH_VST2_PRODUCT", "")

	pointer := createPlugin(0)
	if pointer == nil {
		t.Fatal("createPlugin returned nil")
	}
	value, ok := pluginMap.Load(uintptr(pointer))
	if !ok {
		t.Fatal("createPlugin did not register the plugin")
	}
	plugin := value.(*Plugin)
	closed := false
	t.Cleanup(func() {
		if !closed {
			plugin.dispatch(opClose, 0, 0, nil, 0)
		}
	})

	if plugin.effect.numParams != 2 || plugin.effect.numInputs != 2 || plugin.effect.numOutputs != 2 {
		t.Fatalf("effect = params %d, in %d, out %d",
			plugin.effect.numParams, plugin.effect.numInputs, plugin.effect.numOutputs)
	}
	if plugin.effect.initialDelay != 42 {
		t.Errorf("initialDelay = %d, want the inner latency 42", plugin.effect.initialDelay)
	}

	name := make([]byte, 64)
	if got := plugin.dispatch(opGetEffectName, 0, 0, unsafe.Pointer(&name[0]), 0); got != 1 {
		t.Fatalf("effGetEffectName = %d", got)
	}
	if got := readCString(unsafe.Pointer(&name[0]), len(name)); got != "Gain" {
		t.Errorf("effect name = %q", got)
	}

	if got := plugin.getParam(0); got != 0.5 {
		t.Errorf("initial parameter = %v, want 0.5", got)
	}
	plugin.setParam(0, 0.25)
	if got := plugin.getParam(0); got != 0.25 {
		t.Errorf("parameter after set = %v, want 0.25", got)
	}

	plugin.dispatch(opMainsChanged, 0, 1, nil, 0)
	in := make([]float32, 64)
	out := make([]float32, 64)
	for i := range in {
		in[i] = float32(i)
	}
	inPtrs := []*float32{&in[0], &in[0]}
	outPtrs := []*float32{&out[0], &out[0]}
	plugin.processFloatRaw(unsafe.Pointer(&inPtrs[0]), unsafe.Pointer(&outPtrs[0]), 64)
	if out[63] != 63 {
		t.Errorf("processed output = %v, want 63", out[63])
	}
	plugin.dispatch(opMainsChanged, 0, 0, nil, 0)

	var chunk unsafe.Pointer
	length := plugin.dispatch(opGetChunk, 0, 0, unsafe.Pointer(&chunk), 0)
	if length <= 0 || chunk == nil {
		t.Fatalf("effGetChunk = %d (%v)", length, chunk)
	}
	data := make([]byte, int(length))
	copy(data, unsafe.Slice((*byte)(chunk), int(length)))
	freeCPointer(chunk)
	state, err := decodeWrapperState(data)
	if err != nil {
		t.Fatalf("decodeWrapperState: %v", err)
	}
	if state.Config.Plugin != path {
		t.Errorf("state plugin = %q, want %q", state.Config.Plugin, path)
	}
	if len(state.Params) != 2 || state.Params[0].Value != 0.25 {
		t.Errorf("state params = %+v", state.Params)
	}

	plugin.setParam(0, 0.75)
	plugin.setChunk(false, data)
	if got := plugin.getParam(0); got != 0.25 {
		t.Errorf("parameter after state restore = %v, want 0.25", got)
	}

	plugin.dispatch(opClose, 0, 0, nil, 0)
	closed = true
}

func TestParseEvents(t *testing.T) {
	t.Parallel()
	events := vst2.Events(&vst2.MIDIEvent{
		DeltaFrames: 3,
		Data:        [3]byte{0x90, 60, 100},
	})
	defer events.Free()

	got := parseEvents(unsafe.Pointer(events))
	if len(got) != 1 {
		t.Fatalf("parseEvents returned %d events, want 1", len(got))
	}
	if got[0].Frame != 3 || len(got[0].Data) != 3 || got[0].Data[1] != 60 {
		t.Errorf("event = %+v", got[0])
	}
}

type tailHosted struct {
	pluginhost.Hosted
	samples int
	ok      bool
}

func (h *tailHosted) Tail() (int, bool) { return h.samples, h.ok }

func TestGetTailSizeUsesInnerTail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		samples int
		ok      bool
		want    int64
	}{
		{"finite tail", 321, true, 321},
		{"no tail", 0, true, 0},
		{"negative tail", -1, true, 1},
		{"infinite tail", pluginhost.InfiniteTail, true, 1},
		{"unknown tail", 0, false, 1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plugin := &Plugin{
				host:   &tailHosted{samples: test.samples, ok: test.ok},
				logger: log.New(io.Discard, "", 0),
			}
			if got := plugin.dispatch(opGetTailSize, 0, 0, nil, 0); got != test.want {
				t.Errorf("effGetTailSize = %d, want %d", got, test.want)
			}
		})
	}
}

func TestClampInitialDelay(t *testing.T) {
	t.Parallel()
	type testCase struct {
		name    string
		samples int
		ok      bool
		want    int32
	}
	tests := []testCase{
		{"finite", 42, true, 42},
		{"no latency", 0, true, 0},
		{"unknown", 0, false, 0},
		{"negative", -1, true, 0},
		{"max int32", 1<<31 - 1, true, 1<<31 - 1},
	}
	if strconv.IntSize == 64 {
		aboveMax64 := int64(1) << 31
		aboveMax := int(aboveMax64)
		tests = append(tests, testCase{"above max int32", aboveMax, true, 1<<31 - 1})
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := int32(clampInitialDelay(test.samples, test.ok)); got != test.want {
				t.Errorf("clampInitialDelay(%d, %v) = %d, want %d", test.samples, test.ok, got, test.want)
			}
		})
	}
}

func TestDecodeMIDIEvent(t *testing.T) {
	t.Parallel()
	validSize := int32(unsafe.Sizeof(vst2.MIDIEvent{}))
	tests := []struct {
		name     string
		byteSize int32
		delta    int32
		data     []byte
		ok       bool
		length   int
	}{
		{"note on", validSize, 3, []byte{0x90, 60, 100}, true, 3},
		{"program change", validSize, 1, []byte{0xC0, 5, 99}, true, 2},
		{"clock", validSize, 2, []byte{0xF8, 0, 0}, true, 1},
		{"short header", validSize - 1, 0, []byte{0x90, 60, 100}, false, 0},
		{"empty data", validSize, 0, nil, false, 0},
		{"data byte", validSize, 0, []byte{0x00, 1, 2}, false, 0},
		{"sysex start", validSize, 0, []byte{0xF0, 1, 2}, false, 0},
		{"undefined status", validSize, 0, []byte{0xF4, 0, 0}, false, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event, ok := decodeMIDIEvent(test.byteSize, test.delta, test.data)
			if ok != test.ok {
				t.Fatalf("decodeMIDIEvent ok = %v, want %v", ok, test.ok)
			}
			if !ok {
				return
			}
			if event.Frame != test.delta || len(event.Data) != test.length {
				t.Fatalf("event = %+v, want delta=%d length=%d", event, test.delta, test.length)
			}
		})
	}
}

func FuzzDecodeMIDIEvent(f *testing.F) {
	validSize := int32(unsafe.Sizeof(vst2.MIDIEvent{}))
	f.Add(validSize, int32(0), uint8(0x90), uint8(60), uint8(100))
	f.Add(validSize, int32(3), uint8(0xC0), uint8(1), uint8(2))
	f.Add(validSize-1, int32(0), uint8(0x80), uint8(0), uint8(0))
	f.Add(int32(0), int32(-1), uint8(0xF0), uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, byteSize, delta int32, status, data1, data2 uint8) {
		event, ok := decodeMIDIEvent(byteSize, delta, []byte{status, data1, data2})
		if !ok {
			return
		}
		if event.Frame != delta {
			t.Fatalf("Frame = %d, want %d", event.Frame, delta)
		}
		if len(event.Data) < 1 || len(event.Data) > 3 {
			t.Fatalf("decoded MIDI length = %d, want 1..3", len(event.Data))
		}
		if event.Data[0] != status {
			t.Fatalf("status = %#x, want %#x", event.Data[0], status)
		}
		if byteSize < validSize {
			t.Fatalf("accepted byteSize %d below the event header size %d", byteSize, validSize)
		}
	})
}
