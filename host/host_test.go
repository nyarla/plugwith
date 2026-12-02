package host

import (
	"strings"
	"testing"
	"unsafe"

	"pipelined.dev/audio/vst2"
)

func TestWriteASCII(t *testing.T) {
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
	if got := CategoryName(vst2.PluginCategorySynth); got != "Instrument" {
		t.Errorf("CategoryName(Synth) = %q", got)
	}
	if got := CategoryName(vst2.PluginCategory(999)); !strings.HasPrefix(got, "Unknown") {
		t.Errorf("CategoryName(999) = %q", got)
	}
}

func TestHostCallbackDefaults(t *testing.T) {
	h := &Host{}
	cb := h.Callback()

	if got := cb(vst2.HostGetSampleRate, 0, 0, nil, 0); got != int64(DefaultSampleRate) {
		t.Errorf("sample rate = %d", got)
	}
	if got := cb(vst2.HostGetBufferSize, 0, 0, nil, 0); got != int64(DefaultBufferSize) {
		t.Errorf("buffer size = %d", got)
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
	if got := cb(vst2.HostGetSampleRate, 0, 0, nil, 0); got != 48000 {
		t.Errorf("sample rate = %d", got)
	}
	if got := cb(vst2.HostGetBufferSize, 0, 0, nil, 0); got != 1024 {
		t.Errorf("buffer size = %d", got)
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
