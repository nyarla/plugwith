package standalone

import (
	"bytes"
	"strings"
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/host"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestVST2VersionString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		version int32
		want    string
	}{
		{2400, "VST 2.4"},
		{2300, "VST 2.3"},
		{1000, "VST 1.0"},
		{0, "unknown"},
		{-1, "unknown"},
	} {
		if got := vst2VersionString(tc.version); got != tc.want {
			t.Errorf("vst2VersionString(%d) = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestVST2UniqueIDString(t *testing.T) {
	t.Parallel()
	if got := vst2UniqueIDString(&vst2host.Info{HeaderAvailable: false}); got != "unknown" {
		t.Errorf("unavailable header = %q, want unknown", got)
	}
	if got := vst2UniqueIDString(&vst2host.Info{HeaderAvailable: true, UniqueIDValue: 0x74736574}); got != "0x74736574" {
		t.Errorf("empty name = %q", got)
	}
	if got := vst2UniqueIDString(&vst2host.Info{HeaderAvailable: true, UniqueID: "test", UniqueIDValue: 0x74736574}); got != "test (0x74736574)" {
		t.Errorf("named id = %q", got)
	}
}

func TestVST2IOString(t *testing.T) {
	t.Parallel()
	if got := vst2IOString(&vst2host.Info{HeaderAvailable: false, Inputs: 2, Outputs: 2}); got != "unknown" {
		t.Errorf("unavailable header = %q", got)
	}
	if got := vst2IOString(&vst2host.Info{HeaderAvailable: true, Inputs: 2, Outputs: 1}); got != "2 in / 1 out" {
		t.Errorf("I/O = %q", got)
	}
}

func TestVST2PrecisionString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		info *vst2host.Info
		want string
	}{
		{&vst2host.Info{}, "-"},
		{&vst2host.Info{FloatProcessing: true}, "float32"},
		{&vst2host.Info{DoubleProcessing: true}, "float64"},
		{&vst2host.Info{FloatProcessing: true, DoubleProcessing: true}, "float32, float64"},
	} {
		if got := vst2PrecisionString(tc.info); got != tc.want {
			t.Errorf("vst2PrecisionString(%+v) = %q, want %q", tc.info, got, tc.want)
		}
	}
}

func TestVST2ParameterKind(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		param vst2host.Parameter
		want  string
	}{
		{vst2host.Parameter{}, "-"},
		{vst2host.Parameter{Switch: true}, "switch"},
		{vst2host.Parameter{IntegerRange: true, Min: -12, Max: 12}, "int -12..12"},
		{vst2host.Parameter{FloatSteps: true, Step: 0.25, LargeStep: 1}, "step 0.25 (large 1)"},
	} {
		if got := vst2ParameterKind(tc.param); got != tc.want {
			t.Errorf("vst2ParameterKind(%+v) = %q, want %q", tc.param, got, tc.want)
		}
	}
}

func TestVST2AnswerString(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		answer int8
		want   string
	}{
		{1, "yes"},
		{-1, "no"},
		{0, "unknown"},
	} {
		if got := vst2AnswerString(tc.answer); got != tc.want {
			t.Errorf("vst2AnswerString(%d) = %q, want %q", tc.answer, got, tc.want)
		}
	}
}

func TestWriteVST2Info(t *testing.T) {
	t.Parallel()
	latency := uint32(42)
	tail := uint32(321)
	info := &vst2host.Info{
		Path:               "/tmp/gain.so",
		PluginName:         "Gain",
		ProductName:        "Test",
		Vendor:             "nyarla",
		VSTVersion:         2400,
		Category:           vst2.PluginCategoryEffect,
		CategoryName:       "Effect",
		Kind:               host.KindEffect,
		UniqueID:           "test",
		UniqueIDValue:      0x74736574,
		Version:            1,
		VendorVersion:      1234,
		HeaderAvailable:    true,
		Inputs:             2,
		Outputs:            2,
		MIDIInputChannels:  1,
		MIDIOutputChannels: 0,
		NumParams:          2,
		NumPrograms:        2,
		CurrentProgram:     "Init",
		FloatProcessing:    true,
		DoubleProcessing:   true,
		HasEditor:          true,
		FlagNames:          []string{"hasEditor", "floatProcessing"},
		Capabilities:       []vst2host.Capability{{Name: "supportsDouble", Answer: 1}},
		Parameters:         []vst2host.Parameter{{Index: 0, Name: "Gain", Value: 0.5, Display: "+0.50", Unit: "db"}},
		Programs:           []string{"Init", "Loud"},
		LatencySamples:     &latency,
		TailSamples:        &tail,
	}
	var buf bytes.Buffer
	writeVST2Info(&buf, info, false)
	out := buf.String()
	for _, want := range []string{
		"Path:", "/tmp/gain.so",
		"Format:", "VST 2.4",
		"Name:", "Gain",
		"Category:", "Effect",
		"Unique ID:", "test (0x74736574)",
		"Inputs / outputs:", "2 in / 2 out",
		"MIDI inputs / outputs:", "1 / 0",
		"Precision:", "float32, float64",
		"Latency:", "42 samples",
		"Tail:", "321 samples",
		"Capabilities:",
		"Parameters:",
		"Programs:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}

	buf.Reset()
	writeVST2Info(&buf, info, true)
	if strings.Contains(buf.String(), "\nCapabilities:") || strings.Contains(buf.String(), "\nParameters:\n") {
		t.Errorf("short output contains the long sections:\n%s", buf.String())
	}
}

func TestWriteVST2InfoUnknownLatencyTail(t *testing.T) {
	t.Parallel()
	info := &vst2host.Info{
		Path:            "/tmp/gain.so",
		PluginName:      "Gain",
		HeaderAvailable: true,
	}
	var buf bytes.Buffer
	writeVST2Info(&buf, info, false)
	out := buf.String()
	for _, want := range []string{"Latency:", "Tail:", "unknown"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestWriteVST2InfoInfiniteTail(t *testing.T) {
	t.Parallel()
	latency := uint32(0)
	tail := ^uint32(0)
	info := &vst2host.Info{
		Path:            "/tmp/gain.so",
		PluginName:      "Gain",
		HeaderAvailable: true,
		LatencySamples:  &latency,
		TailSamples:     &tail,
	}
	var buf bytes.Buffer
	writeVST2Info(&buf, info, false)
	out := buf.String()
	for _, want := range []string{"Latency:", "none", "Tail:", "infinite"} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestWriteVST2InfoUnavailableHeader(t *testing.T) {
	t.Parallel()
	info := &vst2host.Info{
		Path:            "/tmp/unknown.so",
		PluginName:      "Unknown",
		HeaderAvailable: false,
	}
	var buf bytes.Buffer
	writeVST2Info(&buf, info, false)
	out := buf.String()
	if !strings.Contains(out, "plugin header not readable") {
		t.Errorf("output does not explain the unavailable header:\n%s", out)
	}
	if !strings.Contains(out, "unknown") {
		t.Errorf("output does not mark unknown fields:\n%s", out)
	}
}
