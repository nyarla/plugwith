package vst3

import (
	"slices"
	"strings"
	"testing"
)

func TestClassInfoSubCategories(t *testing.T) {
	t.Parallel()
	class := ClassInfo{SubCategory: "Fx|Analyzer||"}
	got := class.SubCategories()
	want := []string{"Fx", "Analyzer"}
	if !slices.Equal(got, want) {
		t.Errorf("SubCategories = %v, want %v", got, want)
	}
	if !class.HasSubCategory("Fx") || !class.HasSubCategory("Analyzer") {
		t.Error("HasSubCategory did not find a listed keyword")
	}
	if class.HasSubCategory("Instrument") {
		t.Error("HasSubCategory found an absent keyword")
	}
	if empty := (ClassInfo{}).SubCategories(); empty != nil {
		t.Errorf("empty SubCategories = %v, want nil", empty)
	}
}

func TestClassInfoKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		sub  string
		want Kind
	}{
		{"Instrument|Synth", KindInstrument},
		{"Fx|Analyzer", KindAnalysis},
		{"Fx|Mastering", KindMastering},
		{"Fx|Surround", KindSurroundFx},
		{"Fx|Spatial", KindSpatializer},
		{"Fx|Restoration", KindRestoration},
		{"OnlyOfflineProcess", KindOfflineProcess},
		{"Generator", KindGenerator},
		{"Fx", KindEffect},
		{"", KindUnknown},
		{"Something", KindUnknown},
	}
	for _, tc := range cases {
		class := ClassInfo{SubCategory: tc.sub}
		if got := class.Kind(); got != tc.want {
			t.Errorf("Kind(%q) = %q, want %q", tc.sub, got, tc.want)
		}
	}
}

func TestClassInfoFlags(t *testing.T) {
	t.Parallel()
	class := ClassInfo{ClassFlags: ClassFlagDistributable | ClassFlagSimpleMode}
	got := class.ClassFlagNames()
	want := []string{"distributable", "simpleModeSupported"}
	if !slices.Equal(got, want) {
		t.Errorf("ClassFlagNames = %v, want %v", got, want)
	}
	if (ClassInfo{}).ClassFlagNames() != nil {
		t.Error("empty ClassFlagNames is not nil")
	}
	if !(ClassInfo{Category: CategoryAudioModuleClass}).IsAudioModule() {
		t.Error("IsAudioModule rejected the audio module class")
	}
	if (ClassInfo{Category: CategoryComponentControllerClass}).IsAudioModule() {
		t.Error("IsAudioModule accepted a controller class")
	}
}

func TestClassInfoInstrument(t *testing.T) {
	t.Parallel()
	if !(ClassInfo{SubCategory: "Instrument|Synth"}).IsInstrument() {
		t.Error("IsInstrument = false")
	}
	if (ClassInfo{SubCategory: "Fx"}).IsInstrument() {
		t.Error("IsInstrument = true for an effect")
	}
}

func TestInfoKindAndFileName(t *testing.T) {
	t.Parallel()
	info := Info{
		Path:     "/plugins/Test.vst3/Contents/x86_64-linux/Test.so",
		FileName: "Test.vst3",
		Class:    ClassInfo{SubCategory: "Fx|Analyzer"},
	}
	if info.Kind() != KindAnalysis {
		t.Errorf("Info.Kind = %q", info.Kind())
	}
	if FileNameOf(info.Path) != "Test.so" {
		t.Errorf("FileNameOf = %q", FileNameOf(info.Path))
	}
	if got := strings.ToLower(FileNameOf(info.Path)); got != "test.so" {
		t.Errorf("FileName = %q", got)
	}
}

func TestMediaTypeAndDirectionStrings(t *testing.T) {
	t.Parallel()
	cases := []struct {
		value interface{ String() string }
		want  string
	}{
		{MediaAudio, "audio"},
		{MediaEvent, "event"},
		{MediaType(9), "unknown"},
		{BusInput, "input"},
		{BusOutput, "output"},
		{BusDirection(9), "unknown"},
		{BusMain, "main"},
		{BusAux, "aux"},
		{BusType(9), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.value.String(); got != tc.want {
			t.Errorf("%T(%v).String() = %q, want %q", tc.value, tc.value, got, tc.want)
		}
	}
	if got := (Bus{MediaType: MediaAudio, Direction: BusInput, Name: "Stereo"}).String(); got != "audio input Stereo" {
		t.Errorf("Bus.String() = %q", got)
	}
	if got := (Bus{MediaType: MediaEvent, Direction: BusOutput}).String(); got != "event output -" {
		t.Errorf("empty Bus.String() = %q", got)
	}
	if got := (Bus{MediaType: MediaAudio, Direction: BusInput, Type: BusAux, Name: "Mono Side"}).String(); got != "audio input aux Mono Side" {
		t.Errorf("aux Bus.String() = %q", got)
	}
}

func TestIsUnsupported(t *testing.T) {
	t.Parallel()
	if !IsUnsupported(&Error{Message: "no", Kind: ErrUnsupported}) {
		t.Error("IsUnsupported did not find ErrUnsupported")
	}
	if IsUnsupported(ErrNotVST3) {
		t.Error("IsUnsupported matched ErrNotVST3")
	}
	if IsUnsupported(nil) {
		t.Error("IsUnsupported(nil) = true")
	}
}
