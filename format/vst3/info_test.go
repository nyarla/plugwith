package vst3

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/vst3"
)

func TestFormatMatchesCore(t *testing.T) {
	t.Parallel()
	if Format != core.Format {
		t.Fatalf("Format = %q, want %q", Format, core.Format)
	}
	if Format != "VST3" {
		t.Fatalf("Format = %q, want VST3", Format)
	}
}

func TestInfoFromCore(t *testing.T) {
	t.Parallel()
	info := infoFromCore(core.Info{
		Path:               "/plugins/Gain.vst3",
		FileName:           "Gain.vst3",
		ModulePath:         "/plugins/Gain.vst3/Contents/x86_64-linux/Gain.so",
		Inputs:             2,
		Outputs:            4,
		MIDIInputChannels:  1,
		MIDIOutputChannels: 2,
		Buses: []core.Bus{
			{MediaType: core.MediaAudio, Direction: core.BusInput, Type: core.BusMain, Index: 0, Channels: 2, Name: "Stereo"},
			{MediaType: core.MediaAudio, Direction: core.BusOutput, Type: core.BusMain, Index: 0, Channels: 2, Name: "Stereo"},
			{MediaType: core.MediaEvent, Direction: core.BusInput, Type: core.BusMain, Index: 0, Channels: 1, Name: "MIDI"},
		},
		FloatProcessing:  true,
		DoubleProcessing: false,
		LatencySamples:   7,
		TailSamples:      11,
		HasEditor:        true,
		Class: core.ClassInfo{
			UniqueID:    "11111111222233334444555566667777",
			Name:        "Gain",
			Vendor:      "nyarla",
			Version:     "1.2.3",
			SDKVersion:  "VST 3.7.4",
			Category:    core.CategoryAudioModuleClass,
			SubCategory: "Fx|Analyzer",
			ClassFlags:  core.ClassFlagDistributable,
			Cardinality: 1,
		},
	})

	if info.Path != "/plugins/Gain.vst3" || info.FileName != "Gain.vst3" {
		t.Errorf("path fields = %q, %q", info.Path, info.FileName)
	}
	if info.Format != Format {
		t.Errorf("Format = %q", info.Format)
	}
	if info.PluginName != "Gain" || info.Vendor != "nyarla" || info.Version != "1.2.3" {
		t.Errorf("class fields = %+v", info)
	}
	if info.UniqueID != "11111111222233334444555566667777" {
		t.Errorf("UniqueID = %q", info.UniqueID)
	}
	if info.Kind != host.KindAnalysis {
		t.Errorf("Kind = %q, want %q", info.Kind, host.KindAnalysis)
	}
	if info.Inputs != 2 || info.Outputs != 4 {
		t.Errorf("I/O = %d/%d", info.Inputs, info.Outputs)
	}
	if info.MIDIInputChannels != 1 || info.MIDIOutputChannels != 2 {
		t.Errorf("MIDI = %d/%d", info.MIDIInputChannels, info.MIDIOutputChannels)
	}
	wantBuses := []Bus{
		{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: BusMediaAudio, Direction: BusDirectionOutput, BusType: BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
		{MediaType: BusMediaEvent, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 1, Name: "MIDI"},
	}
	if !reflect.DeepEqual(info.Buses, wantBuses) {
		t.Errorf("Buses = %+v, want %+v", info.Buses, wantBuses)
	}
	if !info.FloatProcessing || info.DoubleProcessing {
		t.Errorf("precision = %v/%v", info.FloatProcessing, info.DoubleProcessing)
	}
	if info.LatencySamples == nil || *info.LatencySamples != 7 {
		t.Errorf("LatencySamples = %v", info.LatencySamples)
	}
	if info.TailSamples == nil || *info.TailSamples != 11 {
		t.Errorf("TailSamples = %v", info.TailSamples)
	}
	if !info.HasEditor {
		t.Error("HasEditor = false")
	}
	if info.NumParams != nil || info.NumPrograms != nil {
		t.Errorf("counts = %v/%v, want nil", info.NumParams, info.NumPrograms)
	}
	if info.Parameters != nil || info.ProgramLists != nil || info.Programs != nil {
		t.Errorf("Open-style Info carries parameters/programs: %+v", info)
	}
	if info.Details.SDKVersion != "VST 3.7.4" {
		t.Errorf("Details.SDKVersion = %q", info.Details.SDKVersion)
	}
	if info.Details.Category != core.CategoryAudioModuleClass {
		t.Errorf("Details.Category = %q", info.Details.Category)
	}
	if got := len(info.Details.SubCategories); got != 2 ||
		info.Details.SubCategories[0] != "Fx" || info.Details.SubCategories[1] != "Analyzer" {
		t.Errorf("Details.SubCategories = %v", info.Details.SubCategories)
	}
	if info.Details.ClassFlags != core.ClassFlagDistributable {
		t.Errorf("Details.ClassFlags = %d", info.Details.ClassFlags)
	}
	if got := len(info.Details.ClassFlagNames); got != 1 ||
		info.Details.ClassFlagNames[0] != "distributable" {
		t.Errorf("Details.ClassFlagNames = %v", info.Details.ClassFlagNames)
	}
	if info.Details.ModulePath != "/plugins/Gain.vst3/Contents/x86_64-linux/Gain.so" {
		t.Errorf("Details.ModulePath = %q", info.Details.ModulePath)
	}
}

func TestInfoFromCoreZeroTailPointer(t *testing.T) {
	t.Parallel()
	info := infoFromCore(core.Info{})
	if info.LatencySamples == nil || *info.LatencySamples != 0 {
		t.Errorf("LatencySamples = %v, want pointer to 0", info.LatencySamples)
	}
	if info.TailSamples == nil || *info.TailSamples != 0 {
		t.Errorf("TailSamples = %v, want pointer to 0", info.TailSamples)
	}
	// Each conversion must own its pointer; changing one Info must not
	// change another.
	other := infoFromCore(core.Info{TailSamples: 5})
	if *info.TailSamples != 0 || *other.TailSamples != 5 {
		t.Errorf("tail pointers alias: %d/%d", *info.TailSamples, *other.TailSamples)
	}
}

func TestProbeInfoFromCore(t *testing.T) {
	t.Parallel()
	params := []Parameter{
		{Index: 0, ID: 0, Name: "Gain", Value: 0.5, Plain: 50, Display: "+50.00"},
		{Index: 1, ID: 1, Name: "Mode", Value: 1, Plain: 1, Display: "B"},
	}
	lists := []ProgramList{{ID: 0, Name: "Programs", Count: 2, Programs: []string{"Init", "Loud"}}}
	programs := []string{"Init", "Loud"}

	info := probeInfoFromCore(core.Info{
		Class:     core.ClassInfo{Name: "Gain"},
		HasEditor: true,
	}, params, lists, programs)

	if info.HasEditor {
		t.Error("probe Info reported HasEditor")
	}
	if info.NumParams == nil || *info.NumParams != 2 {
		t.Errorf("NumParams = %v", info.NumParams)
	}
	if info.NumPrograms == nil || *info.NumPrograms != 2 {
		t.Errorf("NumPrograms = %v", info.NumPrograms)
	}
	if len(info.Parameters) != 2 || info.Parameters[0].Plain != 50 {
		t.Errorf("Parameters = %+v", info.Parameters)
	}
	if info.ProgramLists[0].Count != 2 {
		t.Errorf("ProgramList.Count = %d", info.ProgramLists[0].Count)
	}
	if got := len(info.Programs); got != 2 {
		t.Errorf("Programs = %v", info.Programs)
	}
}

func TestProbeInfoWithoutController(t *testing.T) {
	t.Parallel()
	info := probeInfoFromCore(core.Info{
		Class:     core.ClassInfo{Name: "Gain"},
		HasEditor: false,
	}, nil, nil, nil)

	if info.HasEditor {
		t.Error("HasEditor = true")
	}
	if info.NumParams != nil {
		t.Errorf("NumParams = %v, want nil without a controller", info.NumParams)
	}
	if info.NumPrograms != nil {
		t.Errorf("NumPrograms = %v, want nil without a program list", info.NumPrograms)
	}
	if info.Parameters != nil || info.ProgramLists != nil || info.Programs != nil {
		t.Errorf("empty probe carries lists: %+v", info)
	}
}

func TestProbeInfoWithEmptyController(t *testing.T) {
	t.Parallel()
	// A controller that exposes zero parameters still makes the count known.
	info := probeInfoFromCore(core.Info{HasEditor: true}, nil, nil, nil)
	if info.NumParams == nil || *info.NumParams != 0 {
		t.Errorf("NumParams = %v, want pointer to 0", info.NumParams)
	}
	if info.NumPrograms != nil {
		t.Errorf("NumPrograms = %v, want nil", info.NumPrograms)
	}
}

func TestProgramListsFromCore(t *testing.T) {
	t.Parallel()
	if lists, programs := programListsFromCore(nil); lists != nil || programs != nil {
		t.Errorf("empty conversion = %v/%v", lists, programs)
	}

	input := []core.ProgramList{
		{ID: 1, Name: "A", ProgramCount: 2, Programs: []string{"one", "two"}},
		{ID: 2, Name: "B", ProgramCount: 1, Programs: []string{"three"}},
	}
	lists, programs := programListsFromCore(input)
	if len(lists) != 2 {
		t.Fatalf("lists = %+v", lists)
	}
	if lists[0].ID != 1 || lists[0].Count != 2 || lists[0].Name != "A" {
		t.Errorf("lists[0] = %+v", lists[0])
	}
	if lists[1].ID != 2 || lists[1].Count != 1 || lists[1].Name != "B" {
		t.Errorf("lists[1] = %+v", lists[1])
	}
	if got := len(programs); got != 3 {
		t.Fatalf("programs = %v", programs)
	}
	if programs[0] != "one" || programs[1] != "two" || programs[2] != "three" {
		t.Errorf("programs = %v", programs)
	}

	// The conversion copies the program names and does not expose the
	// lib/vst3 slice.
	input[0].Programs[0] = "mutated"
	if lists[0].Programs[0] != "one" {
		t.Errorf("Programs alias the input: %v", lists[0].Programs)
	}
}

func TestKindFromCore(t *testing.T) {
	t.Parallel()
	table := []struct {
		kind core.Kind
		want host.Kind
	}{
		{core.KindInstrument, host.KindInstrument},
		{core.KindEffect, host.KindEffect},
		{core.KindAnalysis, host.KindAnalysis},
		{core.KindMastering, host.KindMastering},
		{core.KindSurroundFx, host.KindSurroundFx},
		{core.KindSpatializer, host.KindSpacializer},
		{core.KindRestoration, host.KindRestoration},
		{core.KindOfflineProcess, host.KindOfflineProcess},
		{core.KindGenerator, host.KindGenerator},
		{core.KindUnknown, host.KindUnknown},
		{core.Kind("other"), host.KindUnknown},
		{core.Kind(""), host.KindUnknown},
	}
	for _, tc := range table {
		if got := kindFromCore(tc.kind); got != tc.want {
			t.Errorf("kindFromCore(%q) = %q, want %q", tc.kind, got, tc.want)
		}
	}
}

func TestInfoJSONRoundTrip(t *testing.T) {
	t.Parallel()
	params := 2
	programs := 2
	latency := uint32(7)
	tail := uint32(0)
	original := Info{
		Path:               "/plugins/Gain.vst3",
		FileName:           "Gain.vst3",
		Format:             Format,
		PluginName:         "Gain",
		Vendor:             "nyarla",
		Version:            "1.2.3",
		Kind:               host.KindAnalysis,
		UniqueID:           "11111111222233334444555566667777",
		Inputs:             2,
		Outputs:            2,
		MIDIInputChannels:  1,
		MIDIOutputChannels: 1,
		Buses: []Bus{
			{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 2, Name: "Stereo"},
			{MediaType: BusMediaAudio, Direction: BusDirectionInput, BusType: BusTypeAux, Index: 1, Channels: 1, Name: "Sidechain"},
			{MediaType: BusMediaEvent, Direction: BusDirectionInput, BusType: BusTypeMain, Index: 0, Channels: 1, Name: "MIDI"},
		},
		NumParams:        &params,
		NumPrograms:      &programs,
		FloatProcessing:  true,
		DoubleProcessing: true,
		LatencySamples:   &latency,
		TailSamples:      &tail,
		HasEditor:        false,
		Parameters: []Parameter{{
			Index:     0,
			ID:        0,
			Name:      "Gain",
			ShortName: "G",
			Unit:      "dB",
			Value:     0.5,
			Plain:     50,
			Display:   "+50.00",
			FlagNames: []string{"canAutomate"},
		}},
		Programs: []string{"Init", "Loud"},
		ProgramLists: []ProgramList{{
			ID:       0,
			Name:     "Programs",
			Count:    2,
			Programs: []string{"Init", "Loud"},
		}},
		Details: Details{
			SDKVersion:     "VST 3.7.4",
			Category:       "Audio Module Class",
			SubCategories:  []string{"Fx", "Analyzer"},
			ClassFlags:     1,
			ClassFlagNames: []string{"distributable"},
			ModulePath:     "/plugins/Gain.vst3/Contents/x86_64-linux/Gain.so",
		},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded Info
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(original, decoded) {
		t.Errorf("JSON round trip differs\noriginal: %+v\ndecoded:  %+v", original, decoded)
	}
}
