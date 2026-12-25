package vst2

import (
	"strings"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/lib/vst2"
)

func TestWriteASCII(t *testing.T) {
	t.Parallel()
	buf := make([]byte, 8)
	for i := range buf {
		buf[i] = 'x'
	}
	writeASCII(unsafe.Pointer(&buf[0]), len(buf), "ab\xffc")
	want := "abc\x00xxxx"
	if got := string(buf); got != want {
		t.Fatalf("writeASCII = %q, want %q", got, want)
	}
}

func TestAsciiString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"Gain", "Gain"},
		{"Gain\x00garbage", "Gain"},
		{"  padded  \x00", "  padded"},
		{"\x00", ""},
	} {
		if got := asciiString([]byte(tc.in)); got != tc.want {
			t.Errorf("asciiString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUniqueIDString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		id   int32
		want string
	}{
		{0x6475646b, "dudk"},
		{0x74736574, "tset"},
		{0x00000001, "????"},
	} {
		if got := uniqueIDString(tc.id); got != tc.want {
			t.Errorf("uniqueIDString(%#x) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

func TestFlagNames(t *testing.T) {
	t.Parallel()
	got := FlagNames(vst2.PluginHasEditor | vst2.PluginDoubleProcessing)
	want := []string{"hasEditor", "doubleProcessing"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("FlagNames = %v, want %v", got, want)
	}
	if got := FlagNames(0); len(got) != 0 {
		t.Fatalf("FlagNames(0) = %v, want empty", got)
	}
}

func TestCategoryName(t *testing.T) {
	t.Parallel()
	if got := CategoryName(vst2.PluginCategorySynth); got != "Instrument" {
		t.Errorf("CategoryName(Synth) = %q", got)
	}
	if got := CategoryName(vst2.PluginCategory(999)); !strings.HasPrefix(got, "Unknown") {
		t.Errorf("CategoryName(999) = %q", got)
	}
}

func TestHostCallbackDefaults(t *testing.T) {
	t.Parallel()
	h := &Host{}
	cb := h.Callback()

	if got := cb(vst2.HostGetSampleRate, 0, 0, nil, 0); got != int64(DefaultSampleRate) {
		t.Errorf("sample rate = %d", got)
	}
	if got := cb(vst2.HostGetBufferSize, 0, 0, nil, 0); got != int64(DefaultBufferSize) {
		t.Errorf("buffer size = %d", got)
	}
	if got := cb(vst2.HostGetInputLatency, 0, 0, nil, 0); got != 0 {
		t.Errorf("input latency = %d, want 0", got)
	}
	if got := cb(vst2.HostGetOutputLatency, 0, 0, nil, 0); got != 0 {
		t.Errorf("output latency = %d, want 0", got)
	}
	if got := cb(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != 0 {
		t.Errorf("process level = %d", got)
	}
	if got := cb(vst2.HostGetVendorVersion, 0, 0, nil, 0); got != Version {
		t.Errorf("vendor version = %d", got)
	}
	if got := cb(vst2.HostCanDo, 0, 0, nil, 0); got != 0 {
		t.Errorf("can do = %d", got)
	}
	if got := cb(vst2.HostGetTime, 0, 0, nil, 0); got != 0 {
		t.Errorf("time info = %d", got)
	}

	var vendor [64]byte
	if got := cb(vst2.HostGetVendorString, 0, 0, unsafe.Pointer(&vendor[0]), 0); got != 1 {
		t.Fatalf("vendor string result = %d", got)
	}
	if got := asciiString(vendor[:]); got != Vendor {
		t.Errorf("vendor string = %q", got)
	}

	h.SampleRate = 48000
	h.BufferSize = 1024
	h.ProcessLevel = vst2.ProcessLevelUser
	h.InputLatency = 128
	h.OutputLatency = 256
	if got := cb(vst2.HostGetSampleRate, 0, 0, nil, 0); got != 48000 {
		t.Errorf("sample rate = %d", got)
	}
	if got := cb(vst2.HostGetBufferSize, 0, 0, nil, 0); got != 1024 {
		t.Errorf("buffer size = %d", got)
	}
	if got := cb(vst2.HostGetInputLatency, 0, 0, nil, 0); got != 128 {
		t.Errorf("input latency = %d, want 128", got)
	}
	if got := cb(vst2.HostGetOutputLatency, 0, 0, nil, 0); got != 256 {
		t.Errorf("output latency = %d, want 256", got)
	}
	h.InputLatency = -1
	h.OutputLatency = -1
	if got := cb(vst2.HostGetInputLatency, 0, 0, nil, 0); got != 0 {
		t.Errorf("negative input latency = %d, want 0", got)
	}
	if got := cb(vst2.HostGetOutputLatency, 0, 0, nil, 0); got != 0 {
		t.Errorf("negative output latency = %d, want 0", got)
	}
	if got := cb(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != int64(vst2.ProcessLevelUser) {
		t.Errorf("process level = %d", got)
	}

	var calls int
	h.Debug = func(vst2.HostOpcode, int32, int64, float32) { calls++ }
	cb(vst2.HostGetSampleRate, 0, 0, nil, 0)
	if calls != 1 {
		t.Errorf("debug calls = %d, want 1", calls)
	}
}

func TestHostCanDo(t *testing.T) {
	t.Parallel()
	h := &Host{}
	cb := h.Callback()
	canDo := func(name string) int64 {
		buf := append([]byte(name), 0)
		return cb(vst2.HostCanDo, 0, 0, unsafe.Pointer(&buf[0]), 0)
	}

	for _, name := range []string{"sendVstEvents", "sendVstMidiEvent", "receiveVstEvents", "receiveVstMidiEvent"} {
		if got := canDo(name); got != 0 {
			t.Errorf("%s = %d, want 0", name, got)
		}
	}
	if got := canDo("startStopProcess"); got != 1 {
		t.Errorf("startStopProcess = %d, want 1", got)
	}
	if got := canDo("sendVstTimeInfo"); got != 0 {
		t.Errorf("sendVstTimeInfo = %d, want 0", got)
	}
	if got := canDo("sizeWindow"); got != 0 {
		t.Errorf("sizeWindow = %d, want 0", got)
	}

	var width, height int
	h.SizeWindow = func(w, hgt int) {
		width, height = w, hgt
	}
	if got := canDo("sizeWindow"); got != 1 {
		t.Errorf("sizeWindow = %d, want 1", got)
	}
	if got := cb(vst2.HostSizeWindow, 640, 480, nil, 0); got != 1 {
		t.Errorf("HostSizeWindow = %d, want 1", got)
	}
	if width != 640 || height != 480 {
		t.Errorf("SizeWindow received %dx%d, want 640x480", width, height)
	}

	h.SendEvents = true
	h.ReceiveEvents = true
	h.TimeInfo = &vst2.TimeInfo{}
	for _, name := range []string{"sendVstEvents", "sendVstMidiEvent", "sendVstMidiEventFlagIsRealtime", "receiveVstEvents", "receiveVstMidiEvent", "sendVstTimeInfo"} {
		if got := canDo(name); got != 1 {
			t.Errorf("%s = %d, want 1", name, got)
		}
	}
	if got := canDo("acceptIOChanges"); got != 0 {
		t.Errorf("acceptIOChanges = %d, want 0", got)
	}
}

func TestHostProcessEvents(t *testing.T) {
	t.Parallel()
	h := &Host{}
	events := vst2.Events()
	defer events.Free()

	if got := h.Callback()(vst2.HostProcessEvents, 0, 0, unsafe.Pointer(events), 0); got != 0 {
		t.Errorf("HostProcessEvents without handler = %d, want 0", got)
	}

	var received *vst2.EventsPtr
	h.ProcessEvents = func(e *vst2.EventsPtr) { received = e }
	if got := h.Callback()(vst2.HostProcessEvents, 0, 0, unsafe.Pointer(events), 0); got != 1 {
		t.Errorf("HostProcessEvents with handler = %d, want 1", got)
	}
	if received != events {
		t.Errorf("handler received %p, want %p", received, events)
	}
}

func TestCString(t *testing.T) {
	t.Parallel()
	buf := append([]byte("sendVstMidiEvent"), 0, 'x')
	if got := cString(unsafe.Pointer(&buf[0])); got != "sendVstMidiEvent" {
		t.Errorf("cString = %q", got)
	}
	if got := cString(nil); got != "" {
		t.Errorf("cString(nil) = %q", got)
	}
}

func TestHostForwardAndHooks(t *testing.T) {
	t.Parallel()
	h := &Host{}
	cb := h.Callback()

	h.Forward = func(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) (int64, bool) {
		if op == vst2.HostGetSampleRate {
			return 12345, true
		}
		return 0, false
	}
	if got := cb(vst2.HostGetSampleRate, 0, 0, nil, 0); got != 12345 {
		t.Errorf("forwarded sample rate = %d, want 12345", got)
	}
	if got := cb(vst2.HostGetBufferSize, 0, 0, nil, 0); got != DefaultBufferSize {
		t.Errorf("buffer size = %d, want %d", got, DefaultBufferSize)
	}

	var automated int32
	var automatedValue float32
	h.Automate = func(index int32, value float32) {
		automated = index
		automatedValue = value
	}
	cb(vst2.HostAutomate, 3, 0, nil, 0.75)
	if automated != 3 || automatedValue != 0.75 {
		t.Errorf("automate = %d/%v", automated, automatedValue)
	}

	var began, ended int32
	h.BeginEdit = func(index int32) { began = index }
	h.EndEdit = func(index int32) { ended = index }
	cb(vst2.HostBeginEdit, 2, 0, nil, 0)
	cb(vst2.HostEndEdit, 4, 0, nil, 0)
	if began != 2 || ended != 4 {
		t.Errorf("edits = %d/%d", began, ended)
	}

	var updated, idled, needed bool
	h.UpdateDisplay = func() { updated = true }
	h.Idle = func() { idled = true }
	h.NeedIdle = func() { needed = true }
	cb(vst2.HostUpdateDisplay, 0, 0, nil, 0)
	cb(vst2.HostIdle, 0, 0, nil, 0)
	cb(hostNeedIdle, 0, 0, nil, 0)
	if !updated || !idled || !needed {
		t.Errorf("hooks = update:%v idle:%v needIdle:%v", updated, idled, needed)
	}
}

func TestHostTimeInfoFunc(t *testing.T) {
	t.Parallel()
	h := &Host{}
	info := &vst2.TimeInfo{Tempo: 123}
	h.TimeInfoFunc = func(flags vst2.TimeInfoFlag) *vst2.TimeInfo { return info }
	got := h.Callback()(vst2.HostGetTime, 0, int64(vst2.TempoValid), nil, 0)
	if got != int64(uintptr(unsafe.Pointer(info))) {
		t.Errorf("time info = %d, want %d", got, uintptr(unsafe.Pointer(info)))
	}
	if got := h.Callback()(vst2.HostCanDo, 0, 0, unsafe.Pointer(&[]byte("sendVstTimeInfo\x00")[0]), 0); got != 1 {
		t.Errorf("sendVstTimeInfo = %d, want 1", got)
	}
}

func TestHostProcessLevelFuncTakesPrecedence(t *testing.T) {
	t.Parallel()
	h := &Host{ProcessLevel: vst2.ProcessLevelUser}
	level := vst2.ProcessLevelRealtime
	h.ProcessLevelFunc = func() vst2.ProcessLevel { return level }
	cb := h.Callback()
	if got := cb(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != int64(vst2.ProcessLevelRealtime) {
		t.Fatalf("process level = %d, want realtime from the func", got)
	}
	level = vst2.ProcessLevelUser
	if got := cb(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != int64(vst2.ProcessLevelUser) {
		t.Fatalf("process level after update = %d, want user", got)
	}
}
